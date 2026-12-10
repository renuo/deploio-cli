package tui

import (
	"fmt"
	"sort"
	"strings"

	"github.com/renuo/deploio-cli/internal/deploio"
	"github.com/renuo/deploio-cli/internal/resolve"
)

// item is one row of the grouped list: an app, or a service like a bucket or
// a database when service is set. A nested service is listed below the one
// app that uses it.
type item struct {
	app     deploio.AppSummary
	service deploio.Obj
	nested  bool
}

func (i item) namespace() string {
	if i.service != nil {
		return deploio.Str(i.service, "metadata", "namespace")
	}
	return i.app.Namespace
}

func (i item) name() string {
	if i.service != nil {
		return serviceTitle(i.service)
	}
	return i.app.Name
}

func (i item) key() string {
	if i.service != nil {
		return serviceKey(i.service)
	}
	return appKey(i.app)
}

// serviceTitle is the name shown for a service. A Cloud VM is known by its
// hostname: Nine may give it a name like "cloudvm-wno3hbfo".
func serviceTitle(service deploio.Obj) string {
	return deploio.First(deploio.Str(service, "spec", "forProvider", "hostname"), deploio.Str(service, "metadata", "name"))
}

func serviceKey(service deploio.Obj) string {
	return deploio.Str(service, "_type") + "/" + deploio.Str(service, "metadata", "namespace") + "/" +
		deploio.Str(service, "metadata", "name")
}

// setServices keeps the buckets that Nine creates for the backups of a
// database on a shared server apart: they belong to their database and are
// not rows of their own.
func (m *Model) setServices(services []deploio.Obj) {
	m.services, m.backups = nil, nil
	for _, service := range services {
		if deploio.Str(service, "metadata", "labels", "nine.ch/controllerKind") == "DatabaseBackupSchedule" {
			m.backups = append(m.backups, service)
		} else {
			m.services = append(m.services, service)
		}
	}
}

// backupBucket finds the backup bucket of a database. The database holds no
// reference to it, so it is matched by name, like "postgresdatabase-main-4da6727".
func (m Model) backupBucket(service deploio.Obj) deploio.Obj {
	prefix := strings.ToLower(deploio.Str(service, "kind")) + "-" + deploio.Str(service, "metadata", "name") + "-"
	for _, bucket := range m.backups {
		name := deploio.Str(bucket, "metadata", "name")
		if deploio.Str(bucket, "metadata", "namespace") == deploio.Str(service, "metadata", "namespace") &&
			strings.HasPrefix(name, prefix) && !strings.Contains(strings.TrimPrefix(name, prefix), "-") {
			return bucket
		}
	}
	return nil
}

// arrange orders the rows by project. In a project each app is followed by
// the services only it uses. The other services come after the apps, by kind:
// servers, databases, key-value stores, search, buckets.
// This is the order of the grouped list.
func (m *Model) arrange() {
	m.sortApps()
	project := func(namespace string) string { return resolve.ProjectFromNamespace(m.org, namespace) }
	known := map[string]bool{}
	for _, app := range m.apps {
		known[appKey(app)] = true
	}

	services := append([]deploio.Obj(nil), m.services...)
	sort.SliceStable(services, func(i, j int) bool {
		_, rankA := serviceKind(deploio.Str(services[i], "_type"))
		_, rankB := serviceKind(deploio.Str(services[j], "_type"))
		if rankA != rankB {
			return rankA < rankB
		}
		return deploio.Str(services[i], "metadata", "name") < deploio.Str(services[j], "metadata", "name")
	})
	nested, loose := map[string][]item{}, map[string][]item{}
	for _, service := range services {
		namespace := deploio.Str(service, "metadata", "namespace")
		if apps := m.connections[serviceKey(service)]; len(apps) == 1 && known[namespace+"/"+apps[0]] {
			key := namespace + "/" + apps[0]
			nested[key] = append(nested[key], item{service: service, nested: true})
			continue
		}
		loose[project(namespace)] = append(loose[project(namespace)], item{service: service})
	}

	rows := map[string][]item{}
	for _, app := range m.apps {
		name := project(app.Namespace)
		rows[name] = append(append(rows[name], item{app: app}), nested[appKey(app)]...)
	}
	names := make([]string, 0, len(rows)+len(loose))
	for name := range rows {
		names = append(names, name)
	}
	for name := range loose {
		if _, ok := rows[name]; !ok {
			names = append(names, name)
		}
	}
	sort.Strings(names)

	m.items = make([]item, 0, len(m.apps)+len(m.services))
	for _, name := range names {
		m.items = append(append(m.items, rows[name]...), loose[name]...)
	}
}

// serviceKind is the word shown in front of a service in the grouped list and
// the place of that kind below the apps of a project.
func serviceKind(kind string) (word string, rank int) {
	switch kind {
	case "cloudvm":
		return "server", 0
	case "postgres", "postgresdatabases", "mysql", "mysqldatabases":
		return "database", 1
	case "keyvaluestore":
		return "key-value", 2
	case "opensearch":
		return "search", 3
	case "bucket":
		return "bucket", 4
	}
	return kind, 5
}

// serviceDetail tells services of the same kind apart: the engine of a
// database, the size of a store, the location of a bucket.
func serviceDetail(service deploio.Obj) string {
	if state := serviceState(service); state == "not ready" {
		return state
	}
	switch kind := deploio.Str(service, "_type"); kind {
	case "keyvaluestore", "opensearch", "cloudvm":
		return serviceSize(service)
	case "bucket":
		return deploio.Str(service, "spec", "forProvider", "location")
	default:
		return serviceLabel(kind)
	}
}

func (m Model) serviceName(service deploio.Obj) string {
	return resolve.ShortName(m.org, deploio.Str(service, "metadata", "namespace"), serviceTitle(service))
}

func serviceState(service deploio.Obj) string {
	return readyWord(deploio.Condition(service, "Ready"))
}

func serviceSize(service deploio.Obj) string {
	forProvider := deploio.Map(service, "spec", "forProvider")
	return deploio.First(deploio.Str(forProvider, "machineType"), deploio.Str(forProvider, "singleDBMachineType"),
		deploio.Str(forProvider, "memorySize"))
}

// serviceCost is the monthly price of a service, or "" when it is unknown.
func (m Model) serviceCost(service deploio.Obj) string {
	price, known := m.prices.ForService(deploio.Str(service, "_type"), service)
	if !known || price <= 0 {
		return ""
	}
	return money(price)
}

// serviceRows is what the list call tells about a service. Passwords and
// connection strings are not part of it.
func (m Model) serviceRows(service deploio.Obj) [][2]string {
	forProvider := deploio.Map(service, "spec", "forProvider")
	atProvider := deploio.Map(service, "status", "atProvider")
	cost := m.serviceCost(service)
	if cost != "" {
		cost += sMuted.Render(" / month")
	}

	rows := [][2]string{
		{"Status", state(serviceState(service))},
		{"Type", serviceLabel(deploio.Str(service, "_type"))},
		{"Project", resolve.ProjectFromNamespace(m.org, deploio.Str(service, "metadata", "namespace"))},
		{"Cost", cost},
		{"Used by", strings.Join(m.connections[serviceKey(service)], ", ")},
	}
	add := func(label, value string) {
		if value != "" {
			rows = append(rows, [2]string{label, value})
		}
	}
	add("Version", deploio.First(deploio.Str(forProvider, "version"), deploio.Str(forProvider, "backendVersion")))
	add("Size", serviceSize(service))
	add("Disk", deploio.First(deploio.Str(atProvider, "size"), deploio.Str(atProvider, "diskSize")))
	add("Location", deploio.Str(forProvider, "location"))
	add("Host", deploio.Str(atProvider, "fqdn"))

	if deploio.Str(service, "_type") == "cloudvm" {
		add("Name", deploio.Str(service, "metadata", "name"))
		add("IP", deploio.Str(atProvider, "ipAddress"))
		add("OS", deploio.Str(forProvider, "os"))
		if power := deploio.Str(atProvider, "powerState"); power != "" {
			add("Power", state(power))
		}
		var disks []string
		if boot := deploio.Str(forProvider, "bootDisk", "size"); boot != "" {
			disks = append(disks, "boot "+boot)
		}
		for _, disk := range deploio.List(forProvider, "disks") {
			disks = append(disks, deploio.Str(disk, "name")+" "+deploio.Str(disk, "size"))
		}
		add("Disks", strings.Join(disks, ", "))
	}
	if deploio.Str(service, "_type") == "bucket" {
		add("Endpoint", deploio.Str(atProvider, "endpoint"))
		add("Tier", deploio.Str(forProvider, "storageTier"))
		if used, ok := deploio.Int(atProvider, "bytesUsed"); ok {
			objects, _ := deploio.Int(atProvider, "objectCount")
			add("Used", byteSize(used)+sMuted.Render(" in "+plural(objects, "object")))
		}
		add("Public", state(onOff(forProvider["publicRead"] == true)))
		add("Versions", state(onOff(forProvider["versioning"] == true)))
		add("Hosts", strings.Join(deploio.Strings(forProvider, "customHostnames"), ", "))
	}
	if bucket := m.backupBucket(service); bucket != nil {
		text := deploio.Str(bucket, "metadata", "name")
		if used, ok := deploio.Int(bucket, "status", "atProvider", "bytesUsed"); ok {
			text += sMuted.Render("  " + byteSize(used))
		}
		add("Backups", text)
	}
	add("Created", ago(deploio.Str(service, "metadata", "creationTimestamp")))
	return rows
}

func byteSize(bytes int) string {
	units := []string{"B", "KiB", "MiB", "GiB", "TiB"}
	size, unit := float64(bytes), 0
	for size >= 1024 && unit < len(units)-1 {
		size /= 1024
		unit++
	}
	if unit == 0 {
		return fmt.Sprintf("%d B", bytes)
	}
	return fmt.Sprintf("%.1f %s", size, units[unit])
}

// openService shows the details of a service in a dialog.
func (m *Model) openService(service deploio.Obj) {
	m.service = service
	m.dialog = dialogService
}

func (m Model) serviceView() string {
	lines := kv(m.serviceRows(m.service), 9)
	lines = append(lines, "", " "+sKey.Render("esc")+sMuted.Render(" close"))
	return dialog(m.serviceName(m.service), lines, 56)
}
