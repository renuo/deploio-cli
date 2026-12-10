package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/renuo/deploio-cli/internal/deploio"
	"github.com/renuo/deploio-cli/internal/resolve"
)

// listLine is one line of the grouped list: a project header or an item.
type listLine struct {
	header string
	index  int
}

// visibleItems are the apps and services that match the filter.
func (m Model) visibleItems() []item {
	query := strings.ToLower(strings.TrimSpace(m.filter.Value()))
	if query == "" {
		return m.items
	}
	var out []item
	for _, it := range m.items {
		found := false
		if service := it.service; service != nil {
			found = matches(query, m.serviceName(service), serviceLabel(deploio.Str(service, "_type")), serviceState(service))
		} else {
			found = matches(query, m.appName(it.app), it.app.GitURL, strings.Join(it.app.Hosts, " "), appState(it.app))
		}
		if found {
			out = append(out, it)
		}
	}
	return out
}

// matches reports whether every word of query is found in the fields.
func matches(query string, fields ...string) bool {
	text := strings.ToLower(strings.Join(fields, " "))
	for _, word := range strings.Fields(query) {
		if !strings.Contains(text, word) {
			return false
		}
	}
	return true
}

func (m Model) listLines(items []item) []listLine {
	var lines []listLine
	last := "\x00"
	for i, it := range items {
		if project := resolve.ProjectFromNamespace(m.org, it.namespace()); project != last {
			lines = append(lines, listLine{header: project, index: -1})
			last = project
		}
		lines = append(lines, listLine{index: i})
	}
	return lines
}

func (m Model) count() int {
	if m.tab == tabApps {
		return len(m.visibleItems())
	}
	lines, _ := m.billLines()
	return len(lines)
}

// selected is the app or service under the cursor of the grouped list.
func (m Model) selected() (item, bool) {
	items := m.visibleItems()
	if i := m.cursor[tabApps]; i >= 0 && i < len(items) {
		return items[i], true
	}
	return item{}, false
}

func (m Model) selectedApp() (deploio.AppSummary, bool) {
	it, ok := m.selected()
	return it.app, ok && it.service == nil
}

func (m Model) selectedKey() string {
	if it, ok := m.selected(); ok {
		return it.key()
	}
	return ""
}

// restore puts the cursor back on the row it was on before a reload.
func (m *Model) restore(key string) {
	for i, it := range m.visibleItems() {
		if it.key() == key {
			m.cursor[tabApps] = i
			return
		}
	}
}

func (m Model) bodyHeight() int { return max(3, m.height-3) }

// clamp keeps cursor and scroll position inside the list.
func (m *Model) clamp() {
	t := m.tab
	m.cursor[t] = max(0, min(m.cursor[t], m.count()-1))
	page := m.bodyHeight() - 2
	if t != tabApps {
		m.offset[t] = scrollTo(m.cursor[t], m.offset[t], page, m.count())
		return
	}
	lines := m.listLines(m.visibleItems())
	at := 0
	for i, line := range lines {
		if line.index == m.cursor[t] {
			at = i
		}
	}
	// Keep the project header in view when the first app of a group is selected.
	if at > 0 && lines[at-1].index < 0 && at-1 < m.offset[t] {
		m.offset[t] = at - 1
	}
	m.offset[t] = scrollTo(at, m.offset[t], page, len(lines))
}

func (m *Model) homeKey(msg tea.KeyMsg) tea.Cmd {
	if m.filtering {
		switch msg.String() {
		case "esc":
			m.filtering = false
			m.filter.SetValue("")
			m.filter.Blur()
		case "enter", "down", "up":
			m.filtering = false
			m.filter.Blur()
		default:
			var cmd tea.Cmd
			m.filter, cmd = m.filter.Update(msg)
			m.cursor[m.tab], m.offset[m.tab] = 0, 0
			m.clamp()
			return tea.Batch(cmd, m.usageSoon())
		}
		m.clamp()
		return m.usageSoon()
	}

	page := max(1, m.bodyHeight()-4)
	move := func(to int) tea.Cmd {
		m.cursor[m.tab] = to
		m.clamp()
		return m.usageSoon()
	}

	switch key := msg.String(); key {
	case "q":
		return tea.Quit
	case "?":
		m.dialog = dialogHelp
	case "o":
		m.openOrgs()
	case "r":
		return m.reload(true)
	case "/":
		m.filtering = true
		return m.filter.Focus()
	case "esc":
		m.filter.SetValue("")
		m.clamp()
	case "tab", "right":
		return m.showTab((m.tab + 1) % tabCount)
	case "shift+tab", "left":
		return m.showTab((m.tab + tabCount - 1) % tabCount)
	case "1", "2":
		return m.showTab(homeTab(key[0] - '1'))
	case "down", "j":
		return move(m.cursor[m.tab] + 1)
	case "up", "k":
		return move(m.cursor[m.tab] - 1)
	case "pgdown", "ctrl+d", " ":
		return move(m.cursor[m.tab] + page)
	case "pgup", "ctrl+u":
		return move(m.cursor[m.tab] - page)
	case "home", "g":
		return move(0)
	case "end", "G":
		return move(m.count() - 1)
	case "enter":
		return m.openSelected()
	default:
		if m.tab == tabApps {
			return m.actionKey(key)
		}
		return m.billingKey(key)
	}
	return nil
}

func (m *Model) showTab(t homeTab) tea.Cmd {
	m.tab = t
	m.clamp()
	return m.usageSoon()
}

// openSelected acts on enter for the row under the cursor.
func (m *Model) openSelected() tea.Cmd {
	it, ok := m.selected()
	if m.tab == tabBilling {
		it, ok = m.billedItem()
	}
	switch {
	case !ok:
	case it.service != nil:
		m.openService(it.service)
	default:
		return m.openPage(it.app, pageOverview)
	}
	return nil
}

// Views

func (m Model) View() string {
	if m.width == 0 {
		return ""
	}
	var body string
	if m.page != nil {
		body = m.pageView()
	} else {
		body = m.homeView()
	}
	if box := m.dialogView(); box != "" {
		body = overlay(body, box, m.width, m.height)
	}
	return body
}

func (m Model) homeView() string {
	lines := []string{m.titleBar(m.org), m.tabBar()}
	lines = append(lines, m.homeBody(m.bodyHeight()))
	lines = append(lines, m.footer(m.homeHints()))
	return strings.Join(lines, "\n")
}

func (m Model) titleBar(crumbs ...string) string {
	left := sBrand.Render("deploio")
	for _, crumb := range crumbs {
		if crumb != "" {
			left += sFaint.Render(" › ") + sBold.Render(crumb)
		}
	}

	ready, down, paused := 0, 0, 0
	for _, app := range m.apps {
		switch appState(app) {
		case "available":
			ready++
		case "paused":
			paused++
		default:
			down++
		}
	}
	parts := []string{sMuted.Render(plural(len(m.apps), "app")), sGood.Render(fmt.Sprintf("● %d", ready))}
	if down > 0 {
		parts = append(parts, sBad.Render(fmt.Sprintf("● %d", down)))
	}
	if paused > 0 {
		parts = append(parts, sMuted.Render(fmt.Sprintf("◌ %d", paused)))
	}
	if len(m.services) > 0 {
		parts = append(parts, sMuted.Render(plural(len(m.services), "service")))
	}
	switch {
	case m.appsLoading:
		parts = append(parts, m.spinner.View()+sMuted.Render(" loading"))
	case m.appsErr != nil:
		parts = append(parts, sBad.Render("could not refresh"))
	case !m.appsLoaded.IsZero():
		parts = append(parts, sMuted.Render("updated "+since(m.appsLoaded)+" ago"))
	}
	return spread(left, strings.Join(parts, sFaint.Render("  ·  "))+" ", m.width)
}

func (m Model) tabBar() string {
	var b strings.Builder
	b.WriteString(" ")
	for i, name := range tabNames {
		label := fmt.Sprintf("%d %s", i+1, name)
		if homeTab(i) == m.tab {
			b.WriteString(sTabOn.Render(label))
		} else {
			b.WriteString(sTabOff.Render(label))
		}
		b.WriteString(" ")
	}
	right := ""
	if m.filtering {
		right = m.filter.View()
	} else if m.filter.Value() != "" {
		right = sAccent.Render("/"+m.filter.Value()) + sMuted.Render("  esc clears")
	}
	return spread(b.String(), right+" ", m.width)
}

func (m Model) footer(keys [][2]string) string {
	if m.toast != "" {
		style := sGood
		mark := "✓ "
		if m.toastBad {
			style, mark = sBad, "✗ "
		}
		return " " + style.Render(fit(mark+m.toast, m.width-2))
	}
	return hints(keys, m.width)
}

func (m Model) homeHints() [][2]string {
	if m.filtering {
		return [][2]string{{"enter", "keep filter"}, {"esc", "clear"}}
	}
	keys := [][2]string{{"↑↓", "move"}, {"enter", "open"}, {"/", "filter"}, {"tab", "next tab"}}
	if m.tab == tabBilling {
		keys = append(keys, [2]string{"p", "by project"}, [2]string{"l", "by label"}, [2]string{"d", "details"})
	}
	if _, ok := m.selectedApp(); ok && m.tab == tabApps {
		keys = append(keys, [2]string{"l", "logs"}, [2]string{"u", "open url"}, [2]string{"B", "retry build"})
	}
	return append(keys, [2]string{":", "commands"}, [2]string{"o", "org"}, [2]string{"?", "help"}, [2]string{"q", "quit"})
}

func (m Model) homeBody(height int) string {
	if m.tab == tabBilling {
		return m.billingPanel(height)
	}
	if m.width < 96 {
		return m.appsPanel(m.width, height)
	}
	left := m.width * 54 / 100
	return lipgloss.JoinHorizontal(lipgloss.Top, m.appsPanel(left, height), m.previewPanel(m.width-left, height))
}

func (m Model) appsPanel(width, height int) string {
	items := m.visibleItems()
	inner := width - 2
	title := fmt.Sprintf("Apps (%d)", len(items))
	if services := len(m.services); services > 0 {
		shown := 0
		for _, it := range items {
			if it.service != nil {
				shown++
			}
		}
		title = fmt.Sprintf("Apps (%d) · Services (%d)", len(items)-shown, shown)
	}

	if len(items) == 0 {
		text := "Nothing matches the filter."
		switch {
		case m.appsLoading:
			text = "Loading apps…"
		case m.appsErr != nil:
			text = firstLine(m.appsErr.Error())
		case m.filter.Value() == "":
			text = "No apps in this organization."
		}
		return panel(title, "\n "+sMuted.Render(text), width, height, true)
	}

	// A service row has its kind where an app row has its state, so the sizes
	// and prices of both line up. A nested row gives two cells to its indent.
	nameWidth := 0
	for _, it := range items {
		width := lipgloss.Width(it.name())
		if it.nested {
			width += 2
		}
		nameWidth = max(nameWidth, width)
	}
	nameWidth = min(nameWidth, max(12, inner-48))

	lines := m.listLines(items)
	var body []string
	for i := m.offset[tabApps]; i < len(lines) && len(body) < height-2; i++ {
		line := lines[i]
		if line.index < 0 {
			body = append(body, " "+sMuted.Render(fit(strings.ToUpper(line.header), inner-2)))
			continue
		}
		it := items[line.index]
		selected := line.index == m.cursor[tabApps]

		if service := it.service; service != nil {
			word := serviceState(service)
			kind, _ := serviceKind(deploio.Str(service, "_type"))
			indent, room := "   ", nameWidth
			if it.nested {
				indent, room = "     ", nameWidth-2
			}
			name, detail, cost := fit(it.name(), room), fit(serviceDetail(service), 17), "  "+priceCell(m.itemCost(it))+" "
			if selected {
				text := fmt.Sprintf("%s▪ %s  %s  %s", indent, fit(kind, 9), name, detail)
				body = append(body, sSelected.Render(spread(text, cost, inner)))
				continue
			}
			body = append(body, spread(fmt.Sprintf("%s%s %s  %s  %s", indent, stateStyle(word).Render("▪"),
				sInfo.Render(fit(kind, 9)), sMuted.Render(name), sMuted.Render(detail)), sMuted.Render(cost), inner))
			continue
		}

		word, detail := appState(it.app), fmt.Sprintf("%s ×%d", it.app.Size, it.app.Replicas)
		cost := "  " + priceCell(m.itemCost(it)) + " "
		if selected {
			mark := "●"
			if word == "paused" {
				mark = "◌"
			}
			text := fmt.Sprintf("   %s %s  %s  %s", mark, fit(it.name(), nameWidth), fit(word, 9), fit(detail, 17))
			body = append(body, sSelected.Render(spread(text, cost, inner)))
			continue
		}
		body = append(body, spread(fmt.Sprintf("   %s %s  %s  %s", dot(word), sBold.Render(fit(it.name(), nameWidth)),
			stateStyle(word).Render(fit(word, 9)), sMuted.Render(fit(detail, 17))), sMuted.Render(cost), inner))
	}
	return panel(title, strings.Join(body, "\n"), width, height, true)
}

func (m Model) previewPanel(width, height int) string {
	it, ok := m.selected()
	if !ok {
		return panel("", "", width, height, false)
	}
	if it.service != nil {
		lines := append([]string{""}, kv(m.serviceRows(it.service), 9)...)
		return panel(m.serviceName(it.service), strings.Join(lines, "\n"), width, height, false)
	}
	app := it.app
	inner := width - 2
	lines := []string{""}
	lines = append(lines, kv(m.summaryRows(app), 9)...)
	lines = append(lines, "", " "+sTitle.Render("Replicas"))
	lines = append(lines, m.usageLines(app, inner)...)
	lines = append(lines, "", " "+sMuted.Render("enter opens the app · l shows its logs"))
	return panel(m.appName(app), strings.Join(lines, "\n"), width, height, false)
}

// summaryRows is what is known about an app from the list alone.
func (m Model) summaryRows(app deploio.AppSummary) [][2]string {
	cost := ""
	if price, ok := m.appCost(app); ok {
		cost = money(price) + sMuted.Render(" / month")
	}
	jobs := ""
	if app.WorkerJobs+app.ScheduledJobs > 0 {
		jobs = fmt.Sprintf("%s, %s", plural(app.WorkerJobs, "worker"), plural(app.ScheduledJobs, "scheduled job"))
	}
	rows := [][2]string{
		{"Status", state(appState(app))},
		{"Size", fmt.Sprintf("%s ×%d", app.Size, app.Replicas)},
		{"Cost", cost},
		{"URL", sInfo.Render(app.URL)},
	}
	for i, host := range app.Hosts {
		label := ""
		if i == 0 {
			label = "Hosts"
		}
		rows = append(rows, [2]string{label, host})
	}
	return append(rows,
		[2]string{"Git", repoName(app.GitURL) + sMuted.Render(" @ "+shortRevision(app.Revision))},
		[2]string{"Build", app.LatestBuild},
		[2]string{"Release", app.LatestRelease},
		[2]string{"Jobs", jobs},
	)
}

// usageLines shows the CPU and memory each replica uses right now.
func (m Model) usageLines(app deploio.AppSummary, width int) []string {
	entry, ok := m.usage[appKey(app)]
	switch {
	case app.Paused:
		return []string{" " + sMuted.Render("The app is paused.")}
	case !ok || (entry.fetched.IsZero() && entry.err == nil):
		return []string{" " + m.spinner.View() + sMuted.Render(" Reading usage…")}
	case entry.err != nil && len(entry.replicas) == 0:
		return []string{" " + sBad.Render(fit(firstLine(entry.err.Error()), width-2))}
	case len(entry.replicas) == 0:
		return []string{" " + sMuted.Render("No replicas running.")}
	}

	bar := max(8, min(24, width-44))
	var lines []string
	for _, r := range entry.replicas {
		restarts := sMuted.Render(r.Restarts + " restarts")
		if r.Restarts != "0" && r.Restarts != "" {
			restarts = sWarn.Render(r.Restarts + " restarts")
		}
		lines = append(lines, " "+dot(strings.ToLower(r.Status))+" "+sBold.Render(r.Name)+"  "+
			stateStyle(strings.ToLower(r.Status)).Render(r.Status)+"  "+restarts)
		lines = append(lines,
			fmt.Sprintf("   %s %s %5.1f%%  %s", sMuted.Render("cpu"), meter(r.CPUPercent, bar), r.CPUPercent, sMuted.Render(r.CPU)),
			fmt.Sprintf("   %s %s %5.1f%%  %s", sMuted.Render("mem"), meter(r.MemoryPercent, bar), r.MemoryPercent,
				sMuted.Render(r.Memory)))
	}
	return lines
}
