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

var pageTabNames = [pageTabCount]string{"Overview", "Activity", "Logs", "Metrics", "ENV Variables"}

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

	// A draft holds new sizes, by process, and a new replica count that are
	// not applied yet. resource is the selected process.
	resource      int
	drafting      bool
	draftSizes    map[string]string
	draftReplicas int

	logs logView

	// window is the period of the Metrics tab, an index of metricWindows.
	window      int
	metrics     *deploio.Metrics
	metricsErr  error
	metricsAt   time.Time
	metricsBusy bool
}

func (p *appPage) loadMetrics(client *deploio.Client) tea.Cmd {
	p.metricsBusy, p.metricsAt = true, time.Now()
	return loadMetrics(client, p.app, metricWindows[p.window].length)
}

func (p *appPage) receiveMetrics(msg metricsMsg) {
	if msg.key != appKey(p.app) || msg.window != metricWindows[p.window].length {
		return
	}
	p.metricsBusy, p.metricsErr = false, msg.err
	if msg.err == nil {
		p.metrics = msg.metrics
	}
}

// showWindow changes the period of the Metrics tab by step entries.
func (p *appPage) showWindow(client *deploio.Client, step int) tea.Cmd {
	next := max(0, min(p.window+step, len(metricWindows)-1))
	if next == p.window {
		return nil
	}
	p.window, p.metrics, p.metricsErr = next, nil, nil
	return p.loadMetrics(client)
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
			p.settle()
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
			p.settle()
		}
	}
}

func (m Model) pageBodyHeight() int { return max(3, m.height-headerHeight-3) }

func (m Model) logSize() (int, int) { return m.width - 2, m.pageBodyHeight() - 2 }

func (m *Model) openPage(app deploio.AppSummary, tab pageTab) tea.Cmd {
	m.closePage()
	m.filtering = false
	m.filter.Blur()
	page := &appPage{app: app, logs: newLogView(m.client, app), window: defaultWindow}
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
	if tab == pageMetrics && !m.page.metricsBusy && time.Since(m.page.metricsAt) > metricsEvery {
		return m.page.loadMetrics(m.client)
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

	if p.tab == pageOverview {
		if cmd, ok := m.resourcesKey(msg.String()); ok {
			return cmd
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
		case "B", "R", "P", "S", "Z", "H", "h", "u", "w", "y", "c":
			return m.actionKey(msg.String())
		}
		return p.logs.key(msg)
	case pageActivity:
		if p.eventLogs != nil {
			switch msg.String() {
			case "B", "R", "P", "S", "Z", "H", "h", "u", "w", "y", "c":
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
		if cmd, ok := m.variablesKey(msg.String()); ok {
			return cmd
		}
	case pageMetrics:
		switch msg.String() {
		case "[":
			return p.showWindow(m.client, -1)
		case "]":
			return p.showWindow(m.client, 1)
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
		return append(keys, [2]string{"a", "add"}, [2]string{"A", "add build variable"}, [2]string{"e", "edit"},
			[2]string{"d", "remove"}, [2]string{"v", "show/hide values"}, [2]string{":", "commands"}, [2]string{"?", "help"})
	case pageMetrics:
		keys = append(keys, [2]string{"[ ]", "period"}, [2]string{"↑↓", "scroll"})
	default:
		if m.page.drafting {
			return [][2]string{{"enter", "apply"}, {"esc", "discard"}, {"↑↓", "process"}, {"+/-", "replicas"}, {"s", "size"}}
		}
		keys = append(keys, [2]string{"↑↓", "process"}, [2]string{"+/-", "replicas"}, [2]string{"s", "size"},
			[2]string{"B", "retry build"},
			[2]string{"R", "retry release"}, [2]string{"P", "pause"})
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

	lines := append(m.resourcesText(), "", section("Git"))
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
	p := m.page
	width := m.width - 2
	lines := []string{"", section("Replicas now")}
	lines = append(lines, m.usageLines(p.app, width)...)

	window := metricWindows[p.window]
	periods := make([]string, len(metricWindows))
	for i, w := range metricWindows {
		periods[i] = sTabOff.Render(w.name)
		if i == p.window {
			periods[i] = sTabOn.Render(w.name)
		}
	}
	state := ""
	switch {
	case p.metricsBusy:
		state = m.spinner.View() + sMuted.Render(" reading")
	case p.metrics != nil && p.metrics.Restarts >= 1:
		state = sWarn.Render(plural(int(p.metrics.Restarts), "restart") + " in this period")
	case p.metrics != nil:
		state = sMuted.Render("no restarts in this period")
	}
	lines = append(lines, "", section("History")+"  "+strings.Join(periods, "")+"  "+state, "")

	switch {
	case p.metricsErr != nil && p.metrics == nil:
		return append(lines, " "+sBad.Render(fit(firstLine(p.metricsErr.Error()), width-2)))
	case p.metrics == nil:
		return lines
	}
	for _, line := range chartGrid(metricCharts(p.metrics), p.metrics.From, p.metrics.To, window.labels, width-2) {
		lines = append(lines, " "+line)
	}
	return append(lines,
		" "+sMuted.Render("Requests and response time are measured at the load balancer. The response time is the"),
		" "+sMuted.Render("average of the last 1024 requests. Max and avg are over all replicas."))
}
