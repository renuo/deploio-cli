package tui

import (
	"fmt"
	"sort"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/renuo/deploio-cli/internal/deploio"
)

type pageTab int

const (
	pageOverview pageTab = iota
	pageActivity
	pageLogs
	pageMetrics
	pageVariables
	pageTabCount
)

var pageTabNames = [pageTabCount]string{"Overview", "Activity", "Logs", "Metrics", "Variables"}

const headerHeight = 6

// appPage is the screen for one app.
type appPage struct {
	app deploio.AppSummary
	tab pageTab

	detail    deploio.Obj
	detailErr error
	builds    []deploio.Obj
	buildsErr error
	releases  []deploio.Obj
	relErr    error
	loading   int
	activity  []event

	// eventLogs shows the logs of the build or release picked in Activity.
	eventLogs *logView

	cursor [pageTabCount]int
	offset [pageTabCount]int
	reveal bool

	logs logView
}

func (p *appPage) load(client *deploio.Client) tea.Cmd {
	p.loading = 3
	return tea.Batch(loadDetail(client, p.app), loadAppBuilds(client, p.app), loadReleases(client, p.app))
}

func (p *appPage) receive(msg tea.Msg) {
	key := appKey(p.app)
	switch msg := msg.(type) {
	case detailMsg:
		if msg.key != key {
			return
		}
		p.detailErr = msg.err
		if msg.err == nil {
			p.detail = msg.app
		}
	case buildsMsg:
		if msg.key != key {
			return
		}
		p.buildsErr = msg.err
		if msg.err == nil {
			p.builds = byNewest(msg.builds)
		}
	case releasesMsg:
		if msg.key != key {
			return
		}
		p.relErr = msg.err
		if msg.err == nil {
			p.releases = byNewest(msg.releases)
		}
	}
	p.activity = activity(p.builds, p.releases)
	p.loading = max(0, p.loading-1)
}

func byNewest(objs []deploio.Obj) []deploio.Obj {
	sort.SliceStable(objs, func(i, j int) bool {
		return deploio.Str(objs[i], "metadata", "creationTimestamp") > deploio.Str(objs[j], "metadata", "creationTimestamp")
	})
	return objs
}

func (p *appPage) refreshSummary(apps []deploio.AppSummary) {
	for _, app := range apps {
		if appKey(app) == appKey(p.app) {
			p.app, p.logs.app = app, app
		}
	}
}

func (m Model) pageBodyHeight() int { return max(3, m.height-headerHeight-3) }

func (m Model) logSize() (int, int) { return m.width - 2, m.pageBodyHeight() - 2 }

func (m *Model) openPage(app deploio.AppSummary, tab pageTab) tea.Cmd {
	m.closePage()
	m.filtering = false
	m.filter.Blur()
	page := &appPage{app: app, logs: newLogView(m.client, app)}
	page.logs.resize(m.logSize())
	m.page = page
	key := appKey(app)
	return tea.Batch(
		page.load(m.client),
		m.fetchUsage(app, 0),
		tea.Tick(pageUsageTick, func(time.Time) tea.Msg { return pageTickMsg{key} }),
		m.showPageTab(tab),
	)
}

func (m *Model) closePage() {
	if m.page != nil {
		m.page.stop()
		m.page = nil
	}
}

func (p *appPage) stop() {
	p.logs.stop()
	if p.eventLogs != nil {
		p.eventLogs.stop()
	}
}

func (m *Model) showPageTab(tab pageTab) tea.Cmd {
	m.page.tab = tab
	if tab == pageLogs && !m.page.logs.started {
		return m.page.logs.start()
	}
	return nil
}

func (m *Model) pageKey(msg tea.KeyMsg) tea.Cmd {
	p := m.page
	if p.tab == pageLogs && p.logs.searching {
		return p.logs.key(msg)
	}
	if events := p.eventLogs; p.tab == pageActivity && events != nil {
		if events.searching {
			return events.key(msg)
		}
		switch msg.String() {
		case "esc", "backspace", "q":
			events.stop()
			p.eventLogs = nil
			return nil
		}
	}

	switch key := msg.String(); key {
	case "esc", "backspace", "q":
		m.closePage()
		m.clamp()
		return m.usageSoon()
	case "?":
		m.dialog = dialogHelp
		return nil
	case "r":
		return m.reload(true)
	case "tab", "right":
		return m.showPageTab((p.tab + 1) % pageTabCount)
	case "shift+tab", "left":
		return m.showPageTab((p.tab + pageTabCount - 1) % pageTabCount)
	case "1", "2", "3", "4", "5":
		return m.showPageTab(pageTab(key[0] - '1'))
	}

	switch p.tab {
	case pageLogs:
		switch msg.String() {
		case "B", "R", "P", "S", "Z", "u", "w", "y", "c":
			return m.actionKey(msg.String())
		}
		return p.logs.key(msg)
	case pageActivity:
		if p.eventLogs != nil {
			switch msg.String() {
			case "B", "R", "P", "S", "Z", "u", "w", "y", "c":
				return m.actionKey(msg.String())
			}
			return p.eventLogs.key(msg)
		}
		if m.moveInPage(msg.String(), len(p.activity)) {
			return nil
		}
		if msg.String() == "enter" && p.cursor[pageActivity] < len(p.activity) {
			m.eventLogs(p.activity[p.cursor[pageActivity]])
			return p.eventLogs.start()
		}
	case pageVariables:
		if msg.String() == "v" {
			p.reveal = !p.reveal
			return nil
		}
		if m.scrollPage(msg.String()) {
			return nil
		}
	default:
		if m.scrollPage(msg.String()) {
			return nil
		}
	}
	return m.actionKey(msg.String())
}

// moveInPage moves the cursor of a list tab; false when key is not a move.
func (m *Model) moveInPage(key string, total int) bool {
	p := m.page
	page := max(1, m.pageBodyHeight()-3)
	at := p.cursor[p.tab]
	switch key {
	case "down", "j":
		at++
	case "up", "k":
		at--
	case "pgdown", "ctrl+d", " ":
		at += page
	case "pgup", "ctrl+u":
		at -= page
	case "home", "g":
		at = 0
	case "end", "G":
		at = total - 1
	default:
		return false
	}
	p.cursor[p.tab] = max(0, min(at, total-1))
	p.offset[p.tab] = scrollTo(p.cursor[p.tab], p.offset[p.tab], page, total)
	return true
}

// scrollPage scrolls a text tab; false when key is not a scroll key.
func (m *Model) scrollPage(key string) bool {
	p := m.page
	page := max(1, m.pageBodyHeight()-2)
	total := len(m.pageText())
	at := p.offset[p.tab]
	switch key {
	case "down", "j":
		at++
	case "up", "k":
		at--
	case "pgdown", "ctrl+d", " ":
		at += page
	case "pgup", "ctrl+u":
		at -= page
	case "home", "g":
		at = 0
	case "end", "G":
		at = total
	default:
		return false
	}
	p.offset[p.tab] = max(0, min(at, total-page))
	return true
}

// Views

func (m Model) pageView() string {
	p := m.page
	lines := []string{
		m.titleBar(m.org, m.project(p.app), p.app.Name),
		m.pageHeader(),
		m.pageTabBar(),
		m.pageBody(m.pageBodyHeight()),
		m.footer(m.pageHints()),
	}
	return strings.Join(lines, "\n")
}

func (m Model) pageHeader() string {
	p := m.page
	app := p.app
	half := (m.width - 2) / 2

	cost := ""
	if price, ok := m.appCost(app); ok {
		cost = money(price) + sMuted.Render(" / month")
	}
	left := kv([][2]string{
		{"Status", state(appState(app))},
		{"Build", latest(app.LatestBuild, p.builds, "buildStatus")},
		{"Release", latest(app.LatestRelease, p.releases, "releaseStatus")},
		{"URL", sInfo.Render(app.URL)},
	}, 8)
	right := kv([][2]string{
		{"Size", fmt.Sprintf("%s ×%d", app.Size, app.Replicas)},
		{"Basic auth", state(onOff(deploio.Dig(p.detail, "spec", "forProvider", "config", "enableBasicAuth")))},
		{"Est. cost", cost},
		{"Git", repoName(app.GitURL) + sMuted.Render(" @ "+shortRevision(app.Revision))},
	}, 10)

	rows := make([]string, len(left))
	for i := range left {
		rows[i] = fit(left[i], half) + fit(right[i], m.width-2-half)
	}
	title := m.appName(app)
	if p.loading > 0 {
		title += "  " + m.spinner.View()
	}
	return panel(title, strings.Join(rows, "\n"), m.width, headerHeight, false)
}

// latest shows the newest build or release with its status and age.
func latest(name string, objs []deploio.Obj, statusField string) string {
	if name == "" {
		return ""
	}
	for _, obj := range objs {
		if deploio.Str(obj, "metadata", "name") == name {
			return state(deploio.Str(obj, "status", "atProvider", statusField)) +
				sMuted.Render("  "+name+" · "+ago(deploio.Str(obj, "metadata", "creationTimestamp")))
		}
	}
	return name
}

func onOff(value any) string {
	switch value {
	case true, "true":
		return "on"
	case false, "false":
		return "off"
	}
	return "-"
}

func (m Model) pageTabBar() string {
	var b strings.Builder
	b.WriteString(" ")
	for i, name := range pageTabNames {
		label := fmt.Sprintf("%d %s", i+1, name)
		if pageTab(i) == m.page.tab {
			b.WriteString(sTabOn.Render(label))
		} else {
			b.WriteString(sTabOff.Render(label))
		}
		b.WriteString(" ")
	}
	return fit(b.String(), m.width)
}

func (m Model) pageHints() [][2]string {
	keys := [][2]string{{"esc", "back"}, {"tab", "next tab"}}
	switch m.page.tab {
	case pageLogs:
		if m.page.logs.searching {
			return [][2]string{{"enter", "keep filter"}, {"esc", "clear"}}
		}
		keys = append(keys, [2]string{"t", "type"}, [2]string{"f", "follow"}, [2]string{"/", "filter"},
			[2]string{"x", "wrap"}, [2]string{"T", "tags"}, [2]string{"g/G", "top/end"})
	case pageActivity:
		if logs := m.page.eventLogs; logs != nil {
			if logs.searching {
				return [][2]string{{"enter", "keep filter"}, {"esc", "clear"}}
			}
			return append(keys[:0], [2]string{"esc", "back to activity"}, [2]string{"f", "follow"}, [2]string{"/", "filter"},
				[2]string{"x", "wrap"}, [2]string{"T", "tags"}, [2]string{"g/G", "top/end"})
		}
		keys = append(keys, [2]string{"enter", "show logs"}, [2]string{"B", "retry build"}, [2]string{"R", "retry release"})
	case pageVariables:
		keys = append(keys, [2]string{"v", "show/hide values"})
	default:
		keys = append(keys, [2]string{"B", "retry build"}, [2]string{"R", "retry release"}, [2]string{"P", "pause"},
			[2]string{"S", "scale"}, [2]string{"Z", "size"})
	}
	return append(keys, [2]string{"u", "open url"}, [2]string{":", "commands"}, [2]string{"?", "help"})
}

func (m Model) pageBody(height int) string {
	p := m.page
	inner := m.width - 2
	var body []string
	switch p.tab {
	case pageLogs:
		body = p.logs.view(m.spinner.View())
	case pageActivity:
		if p.eventLogs != nil {
			body = p.eventLogs.view(m.spinner.View())
		} else {
			body = m.activityGrid(inner, height-2)
		}
	default:
		text := m.pageText()
		from := max(0, min(p.offset[p.tab], len(text)-1))
		body = text[from:]
	}
	return panel(pageTabNames[p.tab], strings.Join(body, "\n"), m.width, height, true)
}

// pageText is the content of the tabs that scroll as plain text.
func (m Model) pageText() []string {
	switch m.page.tab {
	case pageMetrics:
		return m.metricsText()
	case pageVariables:
		return m.variablesText()
	}
	return m.overviewText()
}

func (m Model) waiting(err error, what string) []string {
	if err != nil {
		return []string{"", " " + sBad.Render(firstLine(err.Error()))}
	}
	return []string{"", " " + m.spinner.View() + sMuted.Render(" Loading "+what+"…")}
}

func section(title string) string { return " " + sTitle.Render(title) }

func (m Model) overviewText() []string {
	p := m.page
	if p.detail == nil {
		return m.waiting(p.detailErr, "app")
	}
	spec := deploio.Map(p.detail, "spec", "forProvider")
	status := deploio.Map(p.detail, "status", "atProvider")

	lines := []string{"", section("Git")}
	lines = append(lines, kv([][2]string{
		{"URL", deploio.Str(spec, "git", "url")},
		{"Revision", deploio.Str(spec, "git", "revision")},
		{"Sub path", deploio.Str(spec, "git", "subPath")},
		{"Language", deploio.Str(spec, "language")},
		{"Buildpack stack", deploio.Str(spec, "buildpackStack")},
	}, 16)...)

	lines = append(lines, "", section("Hosts"))
	hostRows := [][2]string{}
	for i, url := range deploio.Strings(status, "defaultURLs") {
		label := ""
		if i == 0 {
			label = "Default"
		}
		hostRows = append(hostRows, [2]string{label, sInfo.Render(url)})
	}
	for i, raw := range deploio.List(status, "hosts") {
		label := ""
		if i == 0 {
			label = "Custom"
		}
		word := "unverified"
		if deploio.Str(raw, "latestSuccess") != "" && deploio.Str(raw, "error", "message") == "" {
			word = "verified"
		}
		text := state(word) + "  " + deploio.Str(raw, "name")
		if check := deploio.Str(raw, "checkType"); check != "" {
			text += sMuted.Render("  " + check)
		}
		if message := deploio.Str(raw, "error", "message"); message != "" {
			text += sMuted.Render("  " + firstLine(message))
		}
		hostRows = append(hostRows, [2]string{label, text})
	}
	hostRows = append(hostRows,
		[2]string{"CNAME target", deploio.Str(status, "cnameTarget")},
		[2]string{"TXT record", deploio.Str(status, "txtRecordContent")},
		[2]string{"Certificate", deploio.Str(status, "customHostsCertificateStatus")},
	)
	lines = append(lines, kv(hostRows, 16)...)

	lines = append(lines, "", section("Configuration"))
	lines = append(lines, m.configText(spec)...)

	lines = append(lines, "", section("Jobs"))
	jobs := jobLines(deploio.Map(spec, "config"))
	if len(jobs) == 0 {
		jobs = []string{" " + sMuted.Render("No deploy, worker or scheduled jobs.")}
	}
	return append(append(lines, jobs...), "")
}

// configText shows each setting with where its value comes from, which the
// latest release knows.
func (m Model) configText(spec deploio.Obj) []string {
	var released deploio.Obj
	if len(m.page.releases) > 0 {
		released = deploio.Map(m.page.releases[0], "spec", "forProvider", "configuration")
	}
	settings := [][2]string{{"Size", "size"}, {"Replicas", "replicas"}, {"Port", "port"}, {"Basic auth", "enableBasicAuth"}}
	rows := make([][]string, 0, len(settings))
	for _, setting := range settings {
		value, level := deploio.Dig(spec, "config", setting[1]), "application"
		if entry := deploio.Map(released, setting[1]); entry != nil {
			value, level = entry["value"], strings.ToLower(deploio.First(deploio.Str(entry, "origin"), "default"))
		} else if value == nil {
			level = "default"
		}
		text := "-"
		if value != nil {
			text = fmt.Sprint(value)
		}
		rows = append(rows, []string{setting[0], text, level})
	}
	columns := []column{{title: "NAME"}, {title: "VALUE"}, {title: "LEVEL", style: muted}}
	return grid(columns, rows, -1, 0, m.width-2, len(rows)+1, "")
}

func jobLines(config deploio.Obj) []string {
	var rows [][2]string
	if deploy := deploio.Map(config, "deployJob"); deploy != nil {
		text := deploio.Str(deploy, "command")
		if retries, ok := deploio.Int(deploy, "retries"); ok {
			text += sMuted.Render(fmt.Sprintf("  %d retries", retries))
		}
		if timeout := deploio.Str(deploy, "timeout"); timeout != "" {
			text += sMuted.Render("  timeout " + timeout)
		}
		rows = append(rows, [2]string{"Deploy · " + deploio.Str(deploy, "name"), text})
	}
	for _, job := range deploio.List(config, "workerJobs") {
		rows = append(rows, [2]string{"Worker · " + deploio.Str(job, "name"),
			deploio.Str(job, "command") + sMuted.Render("  "+deploio.Str(job, "size"))})
	}
	for _, job := range deploio.List(config, "scheduledJobs") {
		rows = append(rows, [2]string{"Scheduled · " + deploio.Str(job, "name"),
			deploio.Str(job, "command") + sMuted.Render("  "+deploio.Str(job, "schedule")+"  "+deploio.Str(job, "size"))})
	}
	width := 0
	for _, row := range rows {
		width = max(width, lipgloss.Width(row[0]))
	}
	return kv(rows, width)
}

func scalar(value any) string {
	if value == nil {
		return "-"
	}
	return fmt.Sprint(value)
}

func (m Model) metricsText() []string {
	lines := []string{"", section("CPU and memory per replica")}
	lines = append(lines, m.usageLines(m.page.app, m.width-2, true)...)
	return append(lines, " "+sMuted.Render("Read every 5 seconds while this page is open. The graphs start when you open the app;"),
		" "+sMuted.Render("for longer periods open the app in the Cockpit with w."))
}

func (m Model) variablesText() []string {
	p := m.page
	if p.detail == nil {
		return m.waiting(p.detailErr, "variables")
	}
	spec := deploio.Map(p.detail, "spec", "forProvider")
	hint := "Values are hidden. Press v to show them."
	if p.reveal {
		hint = "Values are shown. Press v to hide them."
	}
	lines := []string{"", " " + sMuted.Render(hint)}
	for _, group := range [][2]string{{"Runtime", "config"}, {"Build", ""}} {
		var vars []any
		if group[1] == "" {
			vars = deploio.List(spec, "buildEnv")
		} else {
			vars = deploio.List(spec, group[1], "env")
		}
		lines = append(lines, "", section(fmt.Sprintf("%s (%d)", group[0], len(vars))))
		rows := make([][2]string, 0, len(vars))
		width := 0
		for _, raw := range vars {
			name, value := deploio.Str(raw, "name"), deploio.Str(raw, "value")
			if !p.reveal {
				value = sFaint.Render("••••••••")
			}
			rows = append(rows, [2]string{name, value})
			width = max(width, lipgloss.Width(name))
		}
		sort.SliceStable(rows, func(i, j int) bool { return rows[i][0] < rows[j][0] })
		if len(rows) == 0 {
			lines = append(lines, " "+sMuted.Render("None."))
		}
		lines = append(lines, kv(rows, min(width, 44))...)
	}
	return append(lines, "")
}
