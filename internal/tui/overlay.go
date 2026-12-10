package tui

import (
	"fmt"
	"sort"
	"strconv"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/renuo/deploio-cli/internal/deploio"
)

// confirmation asks before something changes an app.
type confirmation struct {
	title  string
	text   string
	app    string
	change deploio.AppChange
	run    tea.Cmd
}

// choice lets the user pick one option before a confirmation.
type choice struct {
	title   string
	options []string
	notes   []string
	cursor  int
	pick    func(m *Model, option string)
}

func (m *Model) ask(title, text string, app deploio.AppSummary, done string, change deploio.AppChange) {
	m.dialog = dialogConfirm
	m.confirm = confirmation{
		title:  title,
		text:   text,
		app:    m.appName(app),
		change: change,
		run:    updateApp(m.client, app, done, change),
	}
}

func (m *Model) actionKey(key string) tea.Cmd {
	names := map[string]string{
		"B": "build", "R": "release", "P": "pause", "S": "scale", "Z": "size",
		"u": "url", "w": "cockpit", "y": "copy", "c": "console", "l": "logs",
	}
	if name, ok := names[key]; ok {
		return m.action(name)
	}
	return nil
}

// action runs one of the app actions on the open or selected app.
func (m *Model) action(name string) tea.Cmd {
	app, ok := m.contextApp()
	if !ok {
		return m.notify("Select an app first", true)
	}
	label := m.appName(app)

	switch name {
	case "build":
		m.ask("Retry build", "Build "+label+" again from "+shortRevision(app.Revision)+"?", app,
			"Build started for "+label, deploio.AppChange{RetryBuild: true})
	case "release":
		m.ask("Retry release", "Release "+label+" again with the latest build?", app,
			"Release started for "+label, deploio.AppChange{RetryRelease: true})
	case "pause":
		if app.Paused {
			m.ask("Resume app", "Start "+label+" again?", app, label+" is starting", deploio.AppChange{Pause: new(false)})
		} else {
			m.ask("Pause app", "Stop all replicas of "+label+"? The app will be offline until you resume it.", app,
				label+" is paused", deploio.AppChange{Pause: new(true)})
		}
	case "scale":
		m.choose("Replicas for "+label, []string{"1", "2", "3", "4", "5"}, nil, fmt.Sprint(app.Replicas),
			func(m *Model, option string) {
				m.ask("Scale app", fmt.Sprintf("Run %s with %s instead of %d?", label, replicaWord(option), app.Replicas),
					app, label+" scaled to "+replicaWord(option), deploio.AppChange{Replicas: replicas(option)})
			})
	case "size":
		sizes, notes := m.sizes()
		m.choose("Size for "+label, sizes, notes, app.Size, func(m *Model, option string) {
			m.ask("Change size", fmt.Sprintf("Change %s from %s to %s?", label, app.Size, option), app,
				label+" changed to "+option, deploio.AppChange{Size: option})
		})
	case "url":
		if app.URL == "" {
			return m.notify("This app has no URL yet", true)
		}
		return openURL(app.URL)
	case "cockpit":
		return openURL(cockpitURL(m.org, app))
	case "copy":
		return copyText(app.URL, app.URL)
	case "console":
		return console(m.client, app)
	case "logs":
		if m.page == nil {
			return m.openPage(app, pageLogs)
		}
		return m.showPageTab(pageLogs)
	}
	return nil
}

func replicaWord(count string) string {
	if count == "1" {
		return "1 replica"
	}
	return count + " replicas"
}

func (m *Model) choose(title string, options, notes []string, current string, pick func(*Model, string)) {
	m.dialog = dialogChoice
	m.choice = choice{title: title, options: options, notes: notes, pick: pick}
	for i, option := range options {
		if option == current {
			m.choice.cursor = i
		}
	}
}

// sizes lists the app sizes from the price list, cheapest first.
func (m Model) sizes() (names, notes []string) {
	if m.prices == nil || len(m.prices.App) == 0 {
		return []string{"micro", "mini", "standard-1", "standard-2"}, nil
	}
	for name := range m.prices.App {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool {
		a, b := m.prices.App[names[i]], m.prices.App[names[j]]
		if a != b {
			return a < b
		}
		return names[i] < names[j]
	})
	for _, name := range names {
		notes = append(notes, money(m.prices.App[name])+" / month")
	}
	return names, notes
}

func (m *Model) openOrgs() {
	m.dialog = dialogOrgs
	for i, org := range m.orgs {
		if org.Current {
			m.orgCursor = i
		}
	}
}

func (m *Model) dialogKey(msg tea.KeyMsg) tea.Cmd {
	key := msg.String()
	switch m.dialog {
	case dialogPalette:
		return m.paletteKey(msg)

	case dialogHelp:
		m.dialog = dialogNone

	case dialogConfirm:
		switch key {
		case "y", "Y":
			m.dialog = dialogNone
			return tea.Batch(m.confirm.run, m.notify("Updating "+m.confirm.app+"…", false))
		case "n", "N", "esc", "q":
			m.dialog = dialogNone
		}

	case dialogChoice:
		switch key {
		case "esc", "q":
			m.dialog = dialogNone
		case "down", "j":
			m.choice.cursor = min(m.choice.cursor+1, len(m.choice.options)-1)
		case "up", "k":
			m.choice.cursor = max(m.choice.cursor-1, 0)
		case "enter":
			m.dialog = dialogNone
			m.choice.pick(m, m.choice.options[m.choice.cursor])
		}

	case dialogOrgs:
		switch key {
		case "esc", "q", "o":
			m.dialog = dialogNone
		case "down", "j":
			m.orgCursor = min(m.orgCursor+1, len(m.orgs)-1)
		case "up", "k":
			m.orgCursor = max(m.orgCursor-1, 0)
		case "enter":
			m.dialog = dialogNone
			if m.orgCursor < len(m.orgs) && !m.orgs[m.orgCursor].Current {
				m.appsLoading = true
				return switchOrg(m.client, m.orgs[m.orgCursor].Name)
			}
		}
	}
	return nil
}

func (m Model) dialogView() string {
	switch m.dialog {
	case dialogPalette:
		return m.paletteView()
	case dialogHelp:
		return dialog("Keys", helpLines(), 60)
	case dialogConfirm:
		return dialog(m.confirm.title, []string{
			m.confirm.text,
			"",
			sKey.Render("y") + sMuted.Render(" confirm    ") + sKey.Render("esc") + sMuted.Render(" cancel"),
		}, 50)
	case dialogChoice:
		lines := make([]string, 0, len(m.choice.options)+2)
		for i, option := range m.choice.options {
			note := ""
			if i < len(m.choice.notes) {
				note = m.choice.notes[i]
			}
			text := fit(option, 16) + fit(note, 22)
			if i == m.choice.cursor {
				lines = append(lines, sSelected.Render(" "+text))
			} else {
				lines = append(lines, " "+fit(option, 16)+sMuted.Render(fit(note, 22)))
			}
		}
		lines = append(lines, "", sKey.Render("enter")+sMuted.Render(" choose    ")+sKey.Render("esc")+sMuted.Render(" cancel"))
		return dialog(m.choice.title, lines, 44)
	case dialogOrgs:
		lines := make([]string, 0, len(m.orgs)+2)
		for i, org := range m.orgs {
			mark := "  "
			if org.Current {
				mark = "✓ "
			}
			if i == m.orgCursor {
				lines = append(lines, sSelected.Render(fit(" "+mark+org.Name, 40)))
			} else {
				lines = append(lines, " "+sGood.Render(mark)+org.Name)
			}
		}
		if len(m.orgs) == 0 {
			lines = append(lines, sMuted.Render("No organizations found."))
		}
		lines = append(lines, "", sKey.Render("enter")+sMuted.Render(" switch    ")+sKey.Render("esc")+sMuted.Render(" cancel"))
		return dialog("Organization", lines, 46)
	}
	return ""
}

func helpLines() []string {
	groups := []struct {
		title string
		keys  [][2]string
	}{
		{"Everywhere", [][2]string{
			{": or ctrl+k", "command palette: every action and every app"},
			{"↑ ↓ j k", "move"}, {"g G", "first, last"}, {"tab 1-5", "switch tab"},
			{"r", "refresh"}, {"?", "this help"}, {"ctrl+c", "quit"},
		}},
		{"Lists", [][2]string{
			{"enter", "open app, show a project's apps, show build logs"},
			{"/", "filter"}, {"o", "switch organization"}, {"q", "quit"},
		}},
		{"App", [][2]string{
			{"l", "logs"}, {"u", "open URL"}, {"w", "open in Cockpit"}, {"y", "copy URL"}, {"c", "console"},
			{"B", "retry build"}, {"R", "retry release"}, {"P", "pause or resume"},
			{"S", "scale replicas"}, {"Z", "change size"}, {"esc", "back to the list"},
		}},
		{"Activity", [][2]string{
			{"enter", "logs of a build, or of the app while a release was current"}, {"esc", "back to the timeline"},
		}},
		{"Logs", [][2]string{
			{"t", "next log type"}, {"f", "follow on/off"}, {"/", "filter lines"},
			{"x", "wrap long lines"}, {"T", "show tags"},
		}},
	}
	var lines []string
	for i, group := range groups {
		if i > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, sTitle.Render(group.title))
		for _, pair := range group.keys {
			lines = append(lines, sKey.Render(fit(pair[0], 14))+sMuted.Render(pair[1]))
		}
	}
	return lines
}

func replicas(option string) *int32 {
	n, _ := strconv.Atoi(option)
	return new(int32(n))
}
