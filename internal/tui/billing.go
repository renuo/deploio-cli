package tui

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/renuo/deploio-cli/internal/deploio"
	"github.com/renuo/deploio-cli/internal/resolve"
)

// billing is how the Billing tab groups the apps and services: by the value
// of a project label, by project, or by both.
type billing struct {
	byProject  bool
	label      string
	totalsOnly bool
}

// billLine is one line of the Billing tab: a group with its total, or one
// app or service.
type billLine struct {
	group  bool
	level  int
	title  string
	count  int
	amount float64
	item   item
}

func (m Model) itemCost(it item) float64 {
	if it.service != nil {
		price, _ := m.prices.ForService(deploio.Str(it.service, "_type"), it.service)
		return price
	}
	price, _ := m.appCost(it.app)
	return price
}

func (m Model) itemName(it item) string {
	if it.service != nil {
		return m.serviceName(it.service)
	}
	return m.appName(it.app)
}

func itemKind(it item) string {
	if it.service == nil {
		return "app"
	}
	kind, _ := serviceKind(deploio.Str(it.service, "_type"))
	return kind
}

// billDetail is the size of an app or a service, the part that sets its price.
func billDetail(it item) string {
	if it.service == nil {
		if it.app.Paused {
			return "paused"
		}
		return fmt.Sprintf("%s ×%d", it.app.Size, it.app.Replicas)
	}
	switch kind := deploio.Str(it.service, "_type"); kind {
	case "postgres", "mysql":
		return strings.TrimSpace(serviceLabel(kind) + " " + serviceSize(it.service))
	case "postgresdatabases", "mysqldatabases":
		return serviceLabel(kind)
	case "bucket":
		return deploio.Str(it.service, "spec", "forProvider", "location")
	}
	return serviceSize(it.service)
}

// labelKeys are the labels that projects carry, without the ones Nine sets.
func (m Model) labelKeys() []string {
	var keys []string
	for _, project := range m.projects {
		for key := range deploio.Map(project, "metadata", "labels") {
			if !strings.HasPrefix(key, "nine.ch/") && !slices.Contains(keys, key) {
				keys = append(keys, key)
			}
		}
	}
	sort.Strings(keys)
	return keys
}

// labelGroup is the group of a project when grouping by a label, like
// "team=web", or "no team" for a project without that label.
func (m Model) labelGroup(namespace string) string {
	value, ok := deploio.Map(m.projects[namespace], "metadata", "labels")[m.bill.label]
	switch {
	case !ok:
		return "no " + m.bill.label
	case value == "":
		return m.bill.label
	}
	return fmt.Sprintf("%s=%v", m.bill.label, value)
}

// billed are the apps and services of the Apps tab and, after them in each
// project, the buckets with the backups of shared databases.
func (m Model) billed() []item {
	items := append([]item(nil), m.items...)
	for _, bucket := range m.backups {
		items = append(items, item{service: bucket})
	}
	project := func(it item) string { return resolve.ProjectFromNamespace(m.org, it.namespace()) }
	sort.SliceStable(items, func(i, j int) bool { return project(items[i]) < project(items[j]) })
	return items
}

// billLines are the lines of the Billing tab and the total of all of them.
// Label groups are ordered by what they cost. Without project groups the
// apps and services are ordered by what they cost as well.
func (m Model) billLines() ([]billLine, float64) {
	type entry struct {
		item           item
		label, project string
		amount         float64
	}
	type sum struct {
		amount float64
		count  int
	}
	query := strings.ToLower(strings.TrimSpace(m.filter.Value()))
	sums := map[string]sum{}
	var entries []entry
	for _, it := range m.billed() {
		namespace := it.namespace()
		tags := strings.Join(deploio.ProjectTags(m.projects[namespace]), " ")
		if query != "" && !matches(query, m.itemName(it), itemKind(it), tags) {
			continue
		}
		e := entry{item: it, project: resolve.ProjectFromNamespace(m.org, namespace), amount: m.itemCost(it)}
		if m.bill.label != "" {
			e.label = m.labelGroup(namespace)
		}
		for _, key := range []string{e.label, e.label + "\x00" + e.project} {
			sums[key] = sum{sums[key].amount + e.amount, sums[key].count + 1}
		}
		entries = append(entries, e)
	}
	sort.SliceStable(entries, func(i, j int) bool {
		a, b := entries[i], entries[j]
		switch {
		case a.label != b.label && sums[a.label].amount != sums[b.label].amount:
			return sums[a.label].amount > sums[b.label].amount
		case a.label != b.label:
			return a.label < b.label
		case m.bill.byProject:
			return false
		}
		return a.amount > b.amount
	})

	var lines []billLine
	var total float64
	lastLabel, lastProject := "\x00", "\x00"
	for _, e := range entries {
		total += e.amount
		level := 0
		if m.bill.label != "" {
			if e.label != lastLabel {
				s := sums[e.label]
				lines = append(lines, billLine{group: true, title: e.label, count: s.count, amount: s.amount})
				lastLabel, lastProject = e.label, "\x00"
			}
			level++
		}
		if m.bill.byProject {
			if e.project != lastProject {
				s := sums[e.label+"\x00"+e.project]
				title := strings.ToUpper(e.project)
				lines = append(lines, billLine{group: true, level: level, title: title, count: s.count, amount: s.amount})
				lastProject = e.project
			}
			level++
		}
		if level == 0 || !m.bill.totalsOnly {
			lines = append(lines, billLine{level: level, amount: e.amount, item: e.item})
		}
	}
	return lines, total
}

// billedItem is the app or service under the cursor of the Billing tab.
func (m Model) billedItem() (item, bool) {
	lines, _ := m.billLines()
	if i := m.cursor[tabBilling]; i >= 0 && i < len(lines) && !lines[i].group {
		return lines[i].item, true
	}
	return item{}, false
}

func (m *Model) billingKey(key string) tea.Cmd {
	switch key {
	case "p":
		m.bill.byProject = !m.bill.byProject
	case "l":
		keys := m.labelKeys()
		if len(keys) == 0 {
			return m.notify("No project has a label", true)
		}
		next := slices.Index(keys, m.bill.label) + 1
		m.bill.label = ""
		if next < len(keys) {
			m.bill.label = keys[next]
		}
	case "d":
		m.bill.totalsOnly = !m.bill.totalsOnly
	default:
		return nil
	}
	m.cursor[tabBilling], m.offset[tabBilling] = 0, 0
	return nil
}

func (m Model) billingTitle(total float64) string {
	title := "Billing"
	if total > 0 {
		title += " · " + money(total) + " / month"
	}
	var by []string
	if m.bill.label != "" {
		by = append(by, "label "+m.bill.label)
	}
	if m.bill.byProject {
		by = append(by, "project")
	}
	if len(by) > 0 {
		title += " · by " + strings.Join(by, " and ")
	}
	return title
}

func (m Model) billingPanel(height int) string {
	lines, total := m.billLines()
	inner := m.width - 2
	title := m.billingTitle(total)

	if len(lines) == 0 {
		text := "Nothing matches the filter."
		switch {
		case m.appsLoading:
			text = "Loading apps…"
		case m.appsErr != nil:
			text = firstLine(m.appsErr.Error())
		case m.filter.Value() == "":
			text = "No apps or services in this organization."
		}
		return panel(title, "\n "+sMuted.Render(text), m.width, height, true)
	}

	nameWidth := 0
	for _, line := range lines {
		if !line.group {
			nameWidth = max(nameWidth, lipgloss.Width(m.billName(line.item)))
		}
	}
	nameWidth = min(nameWidth, max(12, inner-60))

	var body []string
	for i := m.offset[tabBilling]; i < len(lines) && len(body) < height-2; i++ {
		body = append(body, m.billRow(lines[i], i == m.cursor[tabBilling], nameWidth, inner))
	}
	return panel(title, strings.Join(body, "\n"), m.width, height, true)
}

// billName leaves the project out of the name below a project group.
func (m Model) billName(it item) string {
	if m.bill.byProject {
		return it.name()
	}
	return m.itemName(it)
}

func (m Model) billRow(line billLine, selected bool, nameWidth, width int) string {
	indent := " " + strings.Repeat("  ", line.level)
	amount := "  " + priceCell(line.amount) + " "

	if line.group {
		count := plural(line.count, "item")
		if selected {
			return sSelected.Render(spread(indent+line.title, count+amount, width))
		}
		style := sBold
		if line.level == 0 && m.bill.label != "" {
			style = sTitle
		}
		return spread(indent+style.Render(line.title), sMuted.Render(count)+sBold.Render(amount), width)
	}

	it := line.item
	name, kind, detail := fit(m.billName(it), nameWidth), fit(itemKind(it), 9), billDetail(it)
	if selected {
		mark := "●"
		if it.service != nil {
			mark = "▪"
		}
		return sSelected.Render(spread(fmt.Sprintf("%s%s %s  %s  %s", indent, mark, name, kind, detail), amount, width))
	}
	mark := dot(appState(it.app))
	if it.service != nil {
		mark = stateStyle(serviceState(it.service)).Render("▪")
	}
	text := fmt.Sprintf("%s%s %s  %s  %s", indent, mark, name, sInfo.Render(kind), sMuted.Render(detail))
	return spread(text, amount, width)
}
