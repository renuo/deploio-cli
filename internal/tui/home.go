package tui

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/renuo/deploio-cli/internal/deploio"
)

// appLine is one line of the grouped app list: a project header or an app.
type appLine struct {
	header string
	index  int
}

// visibleApps are the apps that match the filter.
func (m Model) visibleApps() []deploio.AppSummary {
	query := strings.ToLower(strings.TrimSpace(m.filter.Value()))
	if query == "" {
		return m.apps
	}
	var out []deploio.AppSummary
	for _, app := range m.apps {
		if matches(query, m.appName(app), app.GitURL, strings.Join(app.Hosts, " "), appState(app)) {
			out = append(out, app)
		}
	}
	return out
}

// visibleRows are the rows of a table tab that match the filter, with the
// position each one has in the unfiltered list.
func (m Model) visibleRows(t homeTab) (rows [][]string, positions []int) {
	query := strings.ToLower(strings.TrimSpace(m.filter.Value()))
	for i, row := range m.lists[t].rows {
		if query == "" || matches(query, row...) {
			rows = append(rows, row)
			positions = append(positions, i)
		}
	}
	return rows, positions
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

func (m Model) appLines(apps []deploio.AppSummary) []appLine {
	var lines []appLine
	last := "\x00"
	for i, app := range apps {
		if project := m.project(app); project != last {
			lines = append(lines, appLine{header: project, index: -1})
			last = project
		}
		lines = append(lines, appLine{index: i})
	}
	return lines
}

func (m Model) count() int {
	if m.tab == tabApps {
		return len(m.visibleApps())
	}
	rows, _ := m.visibleRows(m.tab)
	return len(rows)
}

func (m Model) selectedApp() (deploio.AppSummary, bool) {
	apps := m.visibleApps()
	if i := m.cursor[tabApps]; i >= 0 && i < len(apps) {
		return apps[i], true
	}
	return deploio.AppSummary{}, false
}

func (m Model) selectedAppKey() string {
	if app, ok := m.selectedApp(); ok {
		return appKey(app)
	}
	return ""
}

// restoreApp puts the cursor back on the app it was on before a reload.
func (m *Model) restoreApp(key string) {
	for i, app := range m.visibleApps() {
		if appKey(app) == key {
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
		m.offset[t] = scrollTo(m.cursor[t], m.offset[t], page-1, m.count())
		return
	}
	lines := m.appLines(m.visibleApps())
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
	case "1", "2", "3", "4":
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
	}
	return nil
}

func (m *Model) showTab(t homeTab) tea.Cmd {
	m.tab = t
	m.clamp()
	if t == tabApps {
		return m.usageSoon()
	}
	if list := m.lists[t]; !list.loading && time.Since(list.loaded) > refreshEvery {
		return m.loadTab(t)
	}
	return nil
}

// openSelected acts on enter for the row under the cursor.
func (m *Model) openSelected() tea.Cmd {
	if m.tab == tabApps {
		if app, ok := m.selectedApp(); ok {
			return m.openPage(app, pageOverview)
		}
		return nil
	}
	rows, positions := m.visibleRows(m.tab)
	i := m.cursor[m.tab]
	if i < 0 || i >= len(rows) {
		return nil
	}
	obj := m.lists[m.tab].objs[positions[i]]
	switch m.tab {
	case tabProjects:
		m.filter.SetValue(rows[i][0] + "-")
		m.tab = tabApps
		m.cursor[tabApps], m.offset[tabApps] = 0, 0
		m.clamp()
		return m.usageSoon()
	case tabBuilds:
		name := deploio.Str(obj, "metadata", "labels", "application.apps.nine.ch/name")
		app, ok := m.findApp(deploio.Str(obj, "metadata", "namespace"), name)
		if !ok {
			return m.notify("The app of this build is gone", true)
		}
		cmd := m.openPage(app, pageActivity)
		m.eventLogs(event{build: true, name: deploio.Str(obj, "metadata", "name"), at: created(obj),
			status: deploio.Str(obj, "status", "atProvider", "buildStatus")})
		return tea.Batch(cmd, m.page.eventLogs.start())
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
	if m.tab == tabApps {
		keys = append(keys, [2]string{"l", "logs"}, [2]string{"u", "open url"}, [2]string{"B", "retry build"})
	}
	return append(keys, [2]string{":", "commands"}, [2]string{"o", "org"}, [2]string{"?", "help"}, [2]string{"q", "quit"})
}

func (m Model) homeBody(height int) string {
	if m.tab != tabApps {
		return m.listPanel(height)
	}
	if m.width < 96 {
		return m.appsPanel(m.width, height)
	}
	left := m.width * 54 / 100
	return lipgloss.JoinHorizontal(lipgloss.Top, m.appsPanel(left, height), m.previewPanel(m.width-left, height))
}

func (m Model) listPanel(height int) string {
	list := m.lists[m.tab]
	rows, _ := m.visibleRows(m.tab)
	title := fmt.Sprintf("%s (%d)", tabNames[m.tab], len(rows))
	inner := m.width - 2

	var body []string
	switch {
	case list.err != nil && len(list.rows) == 0:
		body = []string{"", sBad.Render(" " + firstLine(list.err.Error()))}
	case list.loading && len(list.rows) == 0:
		body = []string{"", " " + m.spinner.View() + sMuted.Render(" Loading "+strings.ToLower(tabNames[m.tab])+"…")}
	default:
		body = grid(list.columns, rows, m.cursor[m.tab], m.offset[m.tab], inner, height-2, "Nothing here.")
	}
	return panel(title, strings.Join(body, "\n"), m.width, height, true)
}

func (m Model) appsPanel(width, height int) string {
	apps := m.visibleApps()
	inner := width - 2
	title := fmt.Sprintf("Apps (%d)", len(apps))

	if len(apps) == 0 {
		text := "No apps match the filter."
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

	nameWidth := 0
	for _, app := range apps {
		nameWidth = max(nameWidth, lipgloss.Width(app.Name))
	}
	nameWidth = min(nameWidth, max(12, inner-42))

	lines := m.appLines(apps)
	var body []string
	for i := m.offset[tabApps]; i < len(lines) && len(body) < height-2; i++ {
		line := lines[i]
		if line.index < 0 {
			body = append(body, " "+sMuted.Render(fit(strings.ToUpper(line.header), inner-2)))
			continue
		}
		app := apps[line.index]
		word := appState(app)
		size := fmt.Sprintf("%s ×%d", app.Size, app.Replicas)
		cost := ""
		if price, ok := m.appCost(app); ok {
			cost = money(price)
		}
		if line.index == m.cursor[tabApps] {
			text := fmt.Sprintf("   ● %s  %s  %s  %s", fit(app.Name, nameWidth), fit(word, 9), fit(size, 14), cost)
			if word == "paused" {
				text = strings.Replace(text, "●", "◌", 1)
			}
			body = append(body, sSelected.Render(fit(text, inner)))
			continue
		}
		body = append(body, fit(fmt.Sprintf("   %s %s  %s  %s  %s", dot(word), fit(app.Name, nameWidth),
			stateStyle(word).Render(fit(word, 9)), sMuted.Render(fit(size, 14)), sMuted.Render(cost)), inner))
	}
	return panel(title, strings.Join(body, "\n"), width, height, true)
}

func (m Model) previewPanel(width, height int) string {
	app, ok := m.selectedApp()
	if !ok {
		return panel("", "", width, height, false)
	}
	inner := width - 2
	lines := []string{""}
	lines = append(lines, kv(m.summaryRows(app), 9)...)
	lines = append(lines, "", " "+sTitle.Render("Replicas"))
	lines = append(lines, m.usageLines(app, inner, false)...)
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

// usageLines shows CPU and memory per replica. With history it adds the
// readings taken while the dashboard was open.
func (m Model) usageLines(app deploio.AppSummary, width int, history bool) []string {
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
		if history {
			graph := max(10, min(60, width-12))
			lines = append(lines,
				"   "+sMuted.Render("cpu ")+sInfo.Render(sparkline(entry.cpu[r.Name], graph, 100)),
				"   "+sMuted.Render("mem ")+sAccent.Render(sparkline(entry.memory[r.Name], graph, 100)), "")
		}
	}
	return lines
}
