// Package tui is the interactive dashboard.
//
// It has two screens: the home screen with the Apps and Billing tabs, and the
// app page that opens for one app. The Apps tab lists each project with its
// apps and its services (servers, buckets, databases and so on). The Billing tab shows
// what they cost per month, grouped by project and by project label.
// Dialogs (command palette, confirmations, help) are drawn on top of either.
package tui

import (
	"context"
	"io"
	"os/exec"
	"runtime"
	"sort"
	"time"

	"github.com/atotto/clipboard"
	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/renuo/deploio-cli/internal/deploio"
	"github.com/renuo/deploio-cli/internal/prices"
	"github.com/renuo/deploio-cli/internal/resolve"
)

const (
	refreshEvery  = 30 * time.Second
	usageDelay    = 350 * time.Millisecond
	usageMaxAge   = 10 * time.Second
	pageUsageTick = 5 * time.Second
	metricsEvery  = time.Minute
	toastTime     = 4 * time.Second
)

type homeTab int

const (
	tabApps homeTab = iota
	tabBilling
	tabCount
)

var tabNames = [tabCount]string{"Apps", "Billing"}

type dialogKind int

const (
	dialogNone dialogKind = iota
	dialogHelp
	dialogOrgs
	dialogPalette
	dialogConfirm
	dialogChoice
	dialogVariable
	dialogService
	dialogLogin
)

type Model struct {
	client *deploio.Client

	width, height int
	dialog        dialogKind

	org       string
	orgs      []deploio.Org
	orgCursor int

	apps        []deploio.AppSummary
	appsLoading bool
	appsLoaded  time.Time
	appsErr     error
	prices      *prices.List

	// services are the buckets, databases and other services of all projects.
	services []deploio.Obj
	backups  []deploio.Obj
	items    []item
	service  deploio.Obj
	login    loginMsg

	// projects holds the projects by name, for their labels.
	projects map[string]deploio.Obj
	bill     billing

	tab    homeTab
	cursor [tabCount]int
	offset [tabCount]int

	filter    textinput.Model
	filtering bool

	// connections holds the apps that use each service; connect asks to read
	// them again with the next list of services.
	connections map[string][]string
	connect     bool

	usage map[string]*usage
	page  *appPage

	palette  palette
	confirm  confirmation
	choice   choice
	variable variableForm

	toast    string
	toastBad bool
	toastID  int

	spinner spinner.Model
}

func New(client *deploio.Client) Model {
	filter := textinput.New()
	filter.Prompt = "/"
	filter.CharLimit = 60
	filter.PromptStyle, filter.TextStyle = sAccent, sAccent

	spin := spinner.New()
	spin.Spinner = spinner.MiniDot
	spin.Style = sAccent

	return Model{
		client:      client,
		filter:      filter,
		spinner:     spin,
		usage:       map[string]*usage{},
		appsLoading: true,
		connect:     true,
		bill:        billing{byProject: true},
	}
}

// Run starts the dashboard and blocks until the user quits.
func Run(client *deploio.Client) error {
	model, err := tea.NewProgram(New(client), tea.WithAltScreen()).Run()
	if m, ok := model.(Model); ok && m.page != nil {
		m.page.stop()
	}
	return err
}

func (m Model) Init() tea.Cmd {
	return tea.Batch(
		m.spinner.Tick,
		loadOrgs(m.client),
		loadApps(m.client, true),
		loadServices(m.client),
		loadProjects(m.client),
		loadPrices(m.client),
		tea.Tick(refreshEvery, func(time.Time) tea.Msg { return refreshMsg{} }),
	)
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		if m.page != nil {
			m.page.logs.resize(m.logSize())
			if m.page.eventLogs != nil {
				m.page.eventLogs.resize(m.logSize())
			}
		}
		m.clamp()
		return m, nil

	case tea.KeyMsg:
		// Keys typed very fast arrive as one message; handle them one by one.
		if msg.Type == tea.KeyRunes && len(msg.Runes) > 1 && !m.typing() && !msg.Paste {
			var cmds []tea.Cmd
			for _, r := range msg.Runes {
				var cmd tea.Cmd
				m, cmd = m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
				cmds = append(cmds, cmd)
			}
			return m, tea.Batch(cmds...)
		}
		return m.handleKey(msg)

	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd

	case orgsMsg:
		if msg.err != nil {
			cmd := m.notify(firstLine(msg.err.Error()), true)
			return m, cmd
		}
		m.orgs = msg.orgs
		for _, org := range msg.orgs {
			if org.Current {
				m.org = org.Name
			}
		}
		m.arrange()
		return m, nil

	case appsMsg:
		m.appsErr = msg.err
		if msg.err == nil {
			selected := m.selectedKey()
			m.apps, m.appsLoaded = msg.apps, time.Now()
			m.arrange()
			m.restore(selected)
			if m.page != nil {
				m.page.refreshSummary(m.apps)
			}
		}
		if msg.cached {
			return m, tea.Batch(loadApps(m.client, false), m.usageSoon())
		}
		m.appsLoading = false
		m.clamp()
		return m, m.usageSoon()

	case pricesMsg:
		m.prices = msg.list
		return m, nil

	case servicesMsg:
		selected := m.selectedKey()
		m.setServices(msg.services)
		m.arrange()
		m.restore(selected)
		m.clamp()
		if m.connect {
			m.connect = false
			return m, loadConnections(m.client, m.services)
		}
		return m, nil

	case projectsMsg:
		if msg.err == nil {
			m.projects = msg.projects
			m.clamp()
		}
		return m, nil

	case connectionsMsg:
		selected := m.selectedKey()
		m.connections = msg.apps
		m.arrange()
		m.restore(selected)
		m.clamp()
		return m, nil

	case usageTickMsg:
		app, ok := m.selectedApp()
		if !ok || m.page != nil || m.tab != tabApps || appKey(app) != msg.key {
			return m, nil
		}
		cmd := m.fetchUsage(app, usageMaxAge)
		return m, cmd

	case pageTickMsg:
		if m.page == nil || appKey(m.page.app) != msg.key {
			return m, nil
		}
		key := msg.key
		cmd := m.fetchUsage(m.page.app, pageUsageTick-time.Second)
		if m.page.tab == pageMetrics && time.Since(m.page.metricsAt) > metricsEvery {
			cmd = tea.Batch(cmd, m.page.loadMetrics(m.client))
		}
		return m, tea.Batch(cmd, tea.Tick(pageUsageTick, func(time.Time) tea.Msg { return pageTickMsg{key} }))

	case usageMsg:
		entry := m.usageFor(msg.key)
		entry.loading, entry.err, entry.fetched = false, msg.err, time.Now()
		if msg.err == nil {
			entry.replicas = msg.replicas
		}
		return m, nil

	case metricsMsg:
		if m.page != nil {
			m.page.receiveMetrics(msg)
		}
		return m, nil

	case detailMsg, buildsMsg, releasesMsg:
		if m.page != nil {
			m.page.receive(msg)
		}
		return m, nil

	case logMsg:
		if m.page == nil {
			return m, nil
		}
		if events := m.page.eventLogs; events != nil && events.gen == msg.gen {
			return m, events.receive(msg)
		}
		return m, m.page.logs.receive(msg)

	case loginMsg:
		if msg.err != nil {
			cmd := m.notify(firstLine(msg.err.Error()), true)
			return m, cmd
		}
		m.login, m.dialog = msg, dialogLogin
		return m, nil

	case actionMsg:
		if msg.err != nil {
			cmd := m.notify(firstLine(msg.err.Error()), true)
			return m, cmd
		}
		cmds := []tea.Cmd{m.notify(msg.text, false)}
		if msg.key != "" {
			cmds = append(cmds, loadApps(m.client, false))
			if m.page != nil && appKey(m.page.app) == msg.key {
				cmds = append(cmds, m.page.load(m.client))
			}
		}
		return m, tea.Batch(cmds...)

	case refreshMsg:
		cmds := []tea.Cmd{tea.Tick(refreshEvery, func(time.Time) tea.Msg { return refreshMsg{} })}
		if m.dialog == dialogNone && !m.filtering {
			cmds = append(cmds, m.reload(false))
		}
		return m, tea.Batch(cmds...)

	case orgSwitchedMsg:
		if msg.err != nil {
			cmd := m.notify("Could not switch organization: "+firstLine(msg.err.Error()), true)
			return m, cmd
		}
		m.closePage()
		m.apps, m.appsLoading, m.usage = nil, true, map[string]*usage{}
		m.services, m.backups, m.items = nil, nil, nil
		m.connections, m.connect = nil, true
		m.projects, m.bill.label = nil, ""
		m.cursor, m.offset = [tabCount]int{}, [tabCount]int{}
		m.filter.SetValue("")
		return m, tea.Batch(loadOrgs(m.client), loadApps(m.client, false), loadServices(m.client), loadProjects(m.client))

	case toastExpiredMsg:
		if msg.id == m.toastID {
			m.toast = ""
		}
		return m, nil
	}
	return m, nil
}

// typing reports whether keys go into a text field.
func (m Model) typing() bool {
	return m.filtering || m.dialog == dialogPalette || m.dialog == dialogVariable || (m.page != nil && m.page.searching())
}

func (m Model) handleKey(msg tea.KeyMsg) (Model, tea.Cmd) {
	key := msg.String()
	if key == "ctrl+c" {
		m.closePage()
		return m, tea.Quit
	}
	if m.dialog != dialogNone {
		cmd := m.dialogKey(msg)
		return m, cmd
	}
	if key == "ctrl+k" || (key == ":" && !m.typing()) {
		cmd := m.openPalette()
		return m, cmd
	}
	if m.page != nil {
		cmd := m.pageKey(msg)
		return m, cmd
	}
	cmd := m.homeKey(msg)
	return m, cmd
}

// Shared helpers

func (m *Model) notify(text string, bad bool) tea.Cmd {
	m.toastID++
	m.toast, m.toastBad = text, bad
	id := m.toastID
	return tea.Tick(toastTime, func(time.Time) tea.Msg { return toastExpiredMsg{id} })
}

// reload fetches the apps and whatever is on screen again.
func (m *Model) reload(showSpinner bool) tea.Cmd {
	cmds := []tea.Cmd{loadApps(m.client, false)}
	if showSpinner {
		m.appsLoading, m.connect = true, true
	}
	if m.page != nil {
		cmds = append(cmds, m.page.load(m.client))
		if m.page.tab == pageMetrics {
			cmds = append(cmds, m.page.loadMetrics(m.client))
		}
	} else {
		cmds = append(cmds, loadServices(m.client), loadProjects(m.client))
	}
	return tea.Batch(cmds...)
}

func (m *Model) usageFor(key string) *usage {
	entry, ok := m.usage[key]
	if !ok {
		entry = &usage{}
		m.usage[key] = entry
	}
	return entry
}

// fetchUsage asks for the usage of app unless a reading younger than maxAge
// is there or one is on its way.
func (m *Model) fetchUsage(app deploio.AppSummary, maxAge time.Duration) tea.Cmd {
	entry := m.usageFor(appKey(app))
	if entry.loading || time.Since(entry.fetched) < maxAge {
		return nil
	}
	entry.loading = true
	return loadUsage(m.client, app)
}

// usageSoon asks for the usage of the selected app after a short pause, so
// that moving through the list does not start a call per row.
func (m Model) usageSoon() tea.Cmd {
	app, ok := m.selectedApp()
	if !ok || m.page != nil || m.tab != tabApps {
		return nil
	}
	key := appKey(app)
	return tea.Tick(usageDelay, func(time.Time) tea.Msg { return usageTickMsg{key} })
}

func (m Model) appName(app deploio.AppSummary) string {
	return resolve.ShortName(m.org, app.Namespace, app.Name)
}

func (m Model) project(app deploio.AppSummary) string {
	return resolve.ProjectFromNamespace(m.org, app.Namespace)
}

func appKey(app deploio.AppSummary) string {
	return app.Namespace + "/" + app.Name
}

// sortApps orders apps by project and then by name.
func (m *Model) sortApps() {
	sort.SliceStable(m.apps, func(i, j int) bool {
		a, b := m.apps[i], m.apps[j]
		if m.project(a) != m.project(b) {
			return m.project(a) < m.project(b)
		}
		return a.Name < b.Name
	})
}

// appCost is the monthly price of the app and its worker jobs, when known.
func (m Model) appCost(app deploio.AppSummary) (float64, bool) {
	if app.Paused {
		return 0, false
	}
	return m.prices.ForSizes(app.Size, max(1, app.Replicas), app.WorkerSizes)
}

// contextApp is the app that actions apply to: the open one, or the one
// selected in the list.
func (m Model) contextApp() (deploio.AppSummary, bool) {
	if m.page != nil {
		return m.page.app, true
	}
	if m.tab == tabApps {
		return m.selectedApp()
	}
	return deploio.AppSummary{}, false
}

func (m Model) findApp(namespace, name string) (deploio.AppSummary, bool) {
	for _, app := range m.apps {
		if app.Namespace == namespace && app.Name == name {
			return app, true
		}
	}
	return deploio.AppSummary{}, false
}

func cockpitURL(org string, app deploio.AppSummary) string {
	return "https://cockpit.nine.ch/en/" + org + "/deploio/apps/applications/" + app.Name + "?namespace=" + app.Namespace
}

func openURL(url string) tea.Cmd {
	return func() tea.Msg {
		opener := "xdg-open"
		if runtime.GOOS == "darwin" {
			opener = "open"
		}
		if err := exec.Command(opener, url).Start(); err != nil {
			return actionMsg{err: err}
		}
		return actionMsg{text: "Opened " + url}
	}
}

func copyText(text, label string) tea.Cmd {
	return func() tea.Msg {
		if err := clipboard.WriteAll(text); err != nil {
			return actionMsg{err: err}
		}
		return actionMsg{text: "Copied " + label}
	}
}

// consoleSession opens a shell in an app while the dashboard is suspended.
type consoleSession struct {
	client *deploio.Client
	app    deploio.AppSummary
	in     io.Reader
	out    io.Writer
	err    io.Writer
}

func (c *consoleSession) Run() error {
	return c.client.Exec(context.Background(), c.app.Namespace, c.app.Name, nil, c.in, c.out, c.err)
}

func (c *consoleSession) SetStdin(in io.Reader)   { c.in = in }
func (c *consoleSession) SetStdout(out io.Writer) { c.out = out }
func (c *consoleSession) SetStderr(err io.Writer) { c.err = err }

func console(client *deploio.Client, app deploio.AppSummary) tea.Cmd {
	return tea.Exec(&consoleSession{client: client, app: app}, func(err error) tea.Msg {
		if err != nil {
			return actionMsg{err: err}
		}
		return actionMsg{text: "Console closed"}
	})
}

// searching is true while a log filter takes the keys.
func (p *appPage) searching() bool {
	switch p.tab {
	case pageLogs:
		return p.logs.searching
	case pageActivity:
		return p.eventLogs != nil && p.eventLogs.searching
	}
	return false
}
