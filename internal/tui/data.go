package tui

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/renuo/deploio-cli/internal/deploio"
	"github.com/renuo/deploio-cli/internal/prices"
	"github.com/renuo/deploio-cli/internal/resolve"
)

type (
	orgsMsg struct {
		orgs []deploio.Org
		err  error
	}
	appsMsg struct {
		apps   []deploio.AppSummary
		cached bool
		err    error
	}
	pricesMsg struct{ list *prices.List }
	listMsg   struct {
		tab     homeTab
		columns []column
		rows    [][]string
		objs    []deploio.Obj
		err     error
	}
	usageTickMsg struct{ key string }
	pageTickMsg  struct{ key string }
	usageMsg     struct {
		key      string
		replicas []replica
		err      error
	}
	detailMsg struct {
		key string
		app deploio.Obj
		err error
	}
	buildsMsg struct {
		key    string
		builds []deploio.Obj
		err    error
	}
	releasesMsg struct {
		key      string
		releases []deploio.Obj
		err      error
	}
	// actionMsg reports the end of something the user started.
	actionMsg struct {
		key  string
		text string
		err  error
	}
	refreshMsg      struct{}
	orgSwitchedMsg  struct{ err error }
	toastExpiredMsg struct{ id int }
)

type replica = deploio.Replica

// usage is the latest reading for an app plus the readings taken since the
// dashboard was opened.
type usage struct {
	replicas []replica
	cpu      map[string][]float64
	memory   map[string][]float64
	fetched  time.Time
	loading  bool
	err      error
}

const maxSamples = 240

func (u *usage) record(replicas []replica) {
	u.replicas = replicas
	if u.cpu == nil {
		u.cpu, u.memory = map[string][]float64{}, map[string][]float64{}
	}
	for _, r := range replicas {
		u.cpu[r.Name] = tail(append(u.cpu[r.Name], r.CPUPercent), maxSamples)
		u.memory[r.Name] = tail(append(u.memory[r.Name], r.MemoryPercent), maxSamples)
	}
}

func tail(values []float64, n int) []float64 {
	if len(values) > n {
		return values[len(values)-n:]
	}
	return values
}

func loadOrgs(client *deploio.Client) tea.Cmd {
	return func() tea.Msg {
		orgs, err := client.GetOrgs()
		return orgsMsg{orgs, err}
	}
}

// loadApps reads the app list. With allowCache the list saved by an earlier
// run is returned at once, so the screen is not empty while the API answers.
func loadApps(client *deploio.Client, allowCache bool) tea.Cmd {
	return func() tea.Msg {
		if allowCache {
			apps, cached, err := client.AppSummaries(7 * 24 * time.Hour)
			return appsMsg{apps, cached, err}
		}
		raw, err := client.RefreshApps()
		return appsMsg{deploio.Summaries(raw), false, err}
	}
}

func loadPrices(client *deploio.Client) tea.Cmd {
	return func() tea.Msg { return pricesMsg{prices.Fetch(client.Cache)} }
}

func switchOrg(client *deploio.Client, name string) tea.Cmd {
	return func() tea.Msg { return orgSwitchedMsg{client.SetOrg(name)} }
}

func loadUsage(client *deploio.Client, app deploio.AppSummary) tea.Cmd {
	return func() tea.Msg {
		replicas, err := client.AppStats(app.Namespace, app.Name)
		return usageMsg{appKey(app), replicas, err}
	}
}

func loadDetail(client *deploio.Client, app deploio.AppSummary) tea.Cmd {
	return func() tea.Msg {
		detail, err := client.GetApp(app.Namespace, app.Name)
		return detailMsg{appKey(app), detail, err}
	}
}

func loadAppBuilds(client *deploio.Client, app deploio.AppSummary) tea.Cmd {
	return func() tea.Msg {
		builds, err := client.GetBuilds(app.Namespace, app.Name)
		return buildsMsg{appKey(app), builds, err}
	}
}

func loadReleases(client *deploio.Client, app deploio.AppSummary) tea.Cmd {
	return func() tea.Msg {
		releases, err := client.GetReleases(app.Namespace, app.Name)
		return releasesMsg{appKey(app), releases, err}
	}
}

// updateApp changes an app and reports back with done as the text.
func updateApp(client *deploio.Client, app deploio.AppSummary, done string, change deploio.AppChange) tea.Cmd {
	return func() tea.Msg {
		return actionMsg{key: appKey(app), text: done, err: client.UpdateApp(app.Namespace, app.Name, change)}
	}
}

func muted(string) lipgloss.Style { return sMuted }

func loadProjects(client *deploio.Client, org string) tea.Cmd {
	return func() tea.Msg {
		projects, err := client.GetProjects("")
		apps, _ := client.GetAllApps()
		list := prices.Fetch(client.Cache)

		count, cost := map[string]int{}, map[string]float64{}
		for _, app := range apps {
			namespace := deploio.Str(app, "metadata", "namespace")
			count[namespace]++
			price, _ := list.ForApp(app)
			cost[namespace] += price
		}

		sort.SliceStable(projects, func(i, j int) bool {
			return deploio.Str(projects[i], "metadata", "name") < deploio.Str(projects[j], "metadata", "name")
		})
		rows := make([][]string, len(projects))
		for i, project := range projects {
			name := deploio.Str(project, "metadata", "name")
			rows[i] = []string{
				resolve.ProjectFromNamespace(org, name),
				deploio.Str(project, "spec", "displayName"),
				strconv.Itoa(count[name]),
				money(cost[name]),
				strings.Join(deploio.ProjectTags(project), ", "),
			}
		}
		return listMsg{tab: tabProjects, rows: rows, objs: projects, err: err, columns: []column{
			{title: "PROJECT", max: 40}, {title: "DISPLAY NAME", max: 36}, {title: "APPS"},
			{title: "APPS / MONTH", style: muted}, {title: "TAGS", style: muted},
		}}
	}
}

func loadServices(client *deploio.Client, org string) tea.Cmd {
	return func() tea.Msg {
		services := client.GetAllServices("")
		list := prices.Fetch(client.Cache)
		name := func(o deploio.Obj) string {
			return deploio.Str(o, "metadata", "namespace") + "/" + deploio.Str(o, "metadata", "name")
		}
		sort.SliceStable(services, func(i, j int) bool { return name(services[i]) < name(services[j]) })

		rows := make([][]string, len(services))
		for i, service := range services {
			kind := deploio.Str(service, "_type")
			forProvider := deploio.Map(service, "spec", "forProvider")
			size := deploio.First(deploio.Str(forProvider, "machineType"), deploio.Str(forProvider, "singleDBMachineType"),
				deploio.Str(forProvider, "memorySize"), "-")
			price, known := list.ForService(kind, service)
			cost := "-"
			if known && price > 0 {
				cost = money(price)
			}
			rows[i] = []string{
				deploio.Str(service, "metadata", "name"),
				resolve.ProjectFromNamespace(org, deploio.Str(service, "metadata", "namespace")),
				serviceLabel(kind),
				deploio.First(deploio.Str(forProvider, "version"), "-"),
				size,
				readyWord(deploio.Condition(service, "Ready")),
				cost,
			}
		}
		return listMsg{tab: tabServices, rows: rows, objs: services, columns: []column{
			{title: "SERVICE", max: 44}, {title: "PROJECT", max: 32}, {title: "TYPE", style: muted},
			{title: "VERSION", style: muted}, {title: "SIZE", style: muted}, {title: "STATUS", style: stateStyle},
			{title: "PER MONTH", style: muted},
		}}
	}
}

func loadBuilds(client *deploio.Client, org string) tea.Cmd {
	return func() tea.Msg {
		builds, err := client.GetAllBuilds()
		rows := make([][]string, len(builds))
		for i, build := range builds {
			app := deploio.Str(build, "metadata", "labels", "application.apps.nine.ch/name")
			rows[i] = []string{
				resolve.ShortName(org, deploio.Str(build, "metadata", "namespace"), app),
				deploio.Str(build, "metadata", "name"),
				deploio.Str(build, "status", "atProvider", "buildStatus"),
				shortRevision(deploio.Str(build, "spec", "forProvider", "sourceConfig", "git", "revision")),
				ago(deploio.Str(build, "metadata", "creationTimestamp")),
			}
		}
		return listMsg{tab: tabBuilds, rows: rows, objs: builds, err: err, columns: []column{
			{title: "APP", max: 48}, {title: "BUILD", max: 40}, {title: "STATUS", style: stateStyle},
			{title: "REVISION", max: 28, style: muted}, {title: "CREATED", style: muted},
		}}
	}
}

func serviceLabel(kind string) string {
	switch kind {
	case "keyvaluestore":
		return "key-value store"
	case "postgres":
		return "postgres"
	case "postgresdatabases":
		return "postgres (shared)"
	case "mysql":
		return "mysql"
	case "mysqldatabases":
		return "mysql (shared)"
	}
	return kind
}

func readyWord(status string) string {
	switch status {
	case "True":
		return "ready"
	case "False":
		return "not ready"
	}
	return "-"
}

// appState is the word shown for an app, like in the web cockpit.
func appState(app deploio.AppSummary) string {
	switch {
	case app.Paused:
		return "paused"
	case app.Ready:
		return "available"
	}
	return "not ready"
}

func money(amount float64) string {
	if amount <= 0 {
		return "-"
	}
	return "CHF " + prices.Number(amount)
}

func shortRevision(revision string) string {
	if len(revision) == 40 && !strings.ContainsAny(revision, "/-_.") {
		return revision[:8]
	}
	return revision
}

func ago(timestamp string) string {
	t, err := time.Parse(time.RFC3339, timestamp)
	if err != nil {
		return timestamp
	}
	return since(t) + " ago"
}

func since(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", max(0, int(d.Seconds())))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}

func repoName(url string) string {
	url = strings.TrimSuffix(url, ".git")
	if i := strings.LastIndex(url, ":"); i >= 0 && !strings.Contains(url, "://") {
		return url[i+1:]
	}
	if parts := strings.Split(url, "/"); len(parts) >= 2 {
		return strings.Join(parts[len(parts)-2:], "/")
	}
	return url
}
