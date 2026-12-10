package tui

import (
	"sort"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
)

const paletteRows = 12

type paletteItem struct {
	title string
	hint  string
	run   func(m *Model) tea.Cmd
}

// palette is the "type what you want" dialog.
type palette struct {
	input  textinput.Model
	items  []paletteItem
	cursor int
}

func (m *Model) openPalette() tea.Cmd {
	input := textinput.New()
	input.Prompt = "› "
	input.Placeholder = "Type an action or an app name"
	input.CharLimit = 60
	input.PromptStyle = sAccent
	m.palette = palette{input: input, items: m.paletteItems()}
	m.dialog = dialogPalette
	return m.palette.input.Focus()
}

func (m Model) paletteItems() []paletteItem {
	var items []paletteItem
	add := func(title, hint string, run func(m *Model) tea.Cmd) {
		items = append(items, paletteItem{title, hint, run})
	}
	action := func(name string) func(m *Model) tea.Cmd {
		return func(m *Model) tea.Cmd { return m.action(name) }
	}

	if app, ok := m.contextApp(); ok {
		name := m.appName(app)
		pause := "Pause"
		if app.Paused {
			pause = "Resume"
		}
		add("Show logs", name, action("logs"))
		add("Open URL in browser", name, action("url"))
		add("Open in Cockpit", name, action("cockpit"))
		add("Copy URL", name, action("copy"))
		add("Open console", name, action("console"))
		add("Retry build", name, action("build"))
		add("Retry release", name, action("release"))
		add(pause+" app", name, action("pause"))
		basicAuth := "Enable"
		if m.basicAuth(app) {
			basicAuth = "Disable"
		}
		add(basicAuth+" basic auth", name, action("basic auth"))
		add("Show basic auth user and password", name, action("login"))
		add("Scale replicas", name, action("scale"))
		add("Change size", name, action("size"))
	}
	if m.page != nil {
		add("Add variable", m.appName(m.page.app), func(m *Model) tea.Cmd {
			m.page.tab = pageVariables
			return m.openVariableForm(envVar{}, false)
		})
		for i, title := range pageTabNames {
			tab := pageTab(i)
			add("Show "+title, "tab", func(m *Model) tea.Cmd { return m.showPageTab(tab) })
		}
		add("Back to the list", "", func(m *Model) tea.Cmd {
			m.closePage()
			return m.usageSoon()
		})
	}
	for i, title := range tabNames {
		tab := homeTab(i)
		add("Go to "+title, "list", func(m *Model) tea.Cmd {
			m.closePage()
			return m.showTab(tab)
		})
	}
	add("Switch organization", m.org, func(m *Model) tea.Cmd {
		m.openOrgs()
		return nil
	})
	add("Refresh", "", func(m *Model) tea.Cmd { return m.reload(true) })
	add("Show keys", "", func(m *Model) tea.Cmd {
		m.dialog = dialogHelp
		return nil
	})
	add("Quit", "", func(m *Model) tea.Cmd {
		m.closePage()
		return tea.Quit
	})

	for _, app := range m.apps {
		app := app
		add("Open "+m.appName(app), appState(app), func(m *Model) tea.Cmd { return m.openPage(app, pageOverview) })
	}
	return items
}

// matchScore is 0 when text does not match query; higher is better.
func matchScore(query, text string) int {
	query, text = strings.ToLower(strings.TrimSpace(query)), strings.ToLower(text)
	if query == "" {
		return 1
	}
	if words := strings.Fields(query); matches(query, text) {
		return 1000 - strings.Index(text, words[0])
	}
	// Letters in order, like "rb" for "retry build".
	at := 0
	for _, r := range text {
		if at < len(query) && rune(query[at]) == r {
			at++
		}
	}
	if at == len(query) {
		return 100
	}
	return 0
}

func (p palette) matching() []paletteItem {
	query := p.input.Value()
	type scored struct {
		item  paletteItem
		score int
	}
	var found []scored
	for _, item := range p.items {
		if score := matchScore(query, item.title+" "+item.hint); score > 0 {
			found = append(found, scored{item, score})
		}
	}
	sort.SliceStable(found, func(i, j int) bool { return found[i].score > found[j].score })
	out := make([]paletteItem, len(found))
	for i, f := range found {
		out[i] = f.item
	}
	return out
}

func (m *Model) paletteKey(msg tea.KeyMsg) tea.Cmd {
	items := m.palette.matching()
	switch msg.String() {
	case "esc":
		m.dialog = dialogNone
	case "down", "ctrl+n":
		m.palette.cursor = min(m.palette.cursor+1, len(items)-1)
	case "up", "ctrl+p":
		m.palette.cursor = max(m.palette.cursor-1, 0)
	case "enter":
		m.dialog = dialogNone
		if m.palette.cursor < len(items) {
			return items[m.palette.cursor].run(m)
		}
	default:
		var cmd tea.Cmd
		m.palette.input, cmd = m.palette.input.Update(msg)
		m.palette.cursor = 0
		return cmd
	}
	return nil
}

func (m Model) paletteView() string {
	const width = 62
	items := m.palette.matching()
	lines := []string{m.palette.input.View(), sFaint.Render(strings.Repeat("─", width))}
	from := max(0, min(m.palette.cursor-paletteRows+1, len(items)-paletteRows))
	for i := from; i < len(items) && i < from+paletteRows; i++ {
		item := items[i]
		if i == m.palette.cursor {
			lines = append(lines, sSelected.Render(spread(" "+item.title, item.hint+" ", width)))
		} else {
			lines = append(lines, spread(" "+item.title, sMuted.Render(item.hint)+" ", width))
		}
	}
	if len(items) == 0 {
		lines = append(lines, sMuted.Render(" Nothing matches."))
	}
	for len(lines) < paletteRows+2 {
		lines = append(lines, "")
	}
	lines = append(lines, sMuted.Render(plural(len(items), "result"))+"    "+
		sKey.Render("enter")+sMuted.Render(" run    ")+sKey.Render("esc")+sMuted.Render(" close"))
	return dialog("Commands", lines, width+4)
}
