package tui

import (
	"fmt"
	"sort"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/renuo/deploio-cli/internal/deploio"
)

type envVar struct {
	name, value string
	build       bool
}

// env lists the variables in the order of the Variables tab: runtime first,
// then build, each sorted by name.
func (p *appPage) env() []envVar {
	spec := deploio.Map(p.detail, "spec", "forProvider")
	var vars []envVar
	for _, build := range []bool{false, true} {
		raw := deploio.List(spec, "config", "env")
		if build {
			raw = deploio.List(spec, "buildEnv")
		}
		group := make([]envVar, 0, len(raw))
		for _, v := range raw {
			group = append(group, envVar{deploio.Str(v, "name"), deploio.Str(v, "value"), build})
		}
		sort.SliceStable(group, func(i, j int) bool { return group[i].name < group[j].name })
		vars = append(vars, group...)
	}
	return vars
}

func (p *appPage) selectedVariable() (envVar, bool) {
	vars := p.env()
	if len(vars) == 0 {
		return envVar{}, false
	}
	return vars[min(p.cursor[pageVariables], len(vars)-1)], true
}

func (m Model) variablesText() []string {
	lines, _ := m.variablesLines()
	return lines
}

// variablesLines also returns the line the cursor is on.
func (m Model) variablesLines() ([]string, int) {
	p := m.page
	if p.detail == nil {
		return m.waiting(p.detailErr, "variables"), 0
	}
	hint := "Values are hidden. Press v to show them."
	if p.reveal {
		hint = "Values are shown. Press v to hide them."
	}
	lines := []string{"", " " + sMuted.Render(hint)}

	vars := p.env()
	cursor := min(p.cursor[pageVariables], len(vars)-1)
	cursorLine := 0
	width := 0
	for _, v := range vars {
		width = max(width, lipgloss.Width(v.name))
	}
	width = min(width, 44)

	for _, build := range []bool{false, true} {
		title, count := "Runtime", 0
		if build {
			title = "Build"
		}
		var rows []string
		for i, v := range vars {
			if v.build != build {
				continue
			}
			count++
			value := v.value
			if !p.reveal {
				value = "••••••••"
			}
			switch {
			case i == cursor:
				cursorLine = len(lines) + 2 + len(rows)
				rows = append(rows, sSelected.Render(fit(" "+fit(v.name, width)+" "+value, m.width-2)))
			case p.reveal:
				rows = append(rows, " "+sMuted.Render(fit(v.name, width))+" "+value)
			default:
				rows = append(rows, " "+sMuted.Render(fit(v.name, width))+" "+sFaint.Render(value))
			}
		}
		lines = append(lines, "", section(fmt.Sprintf("%s (%d)", title, count)))
		if count == 0 {
			rows = []string{" " + sMuted.Render("None.")}
		}
		lines = append(lines, rows...)
	}
	return append(lines, ""), cursorLine
}

// variablesKey handles a key of the Variables tab; false when it is not one.
func (m *Model) variablesKey(key string) (tea.Cmd, bool) {
	p := m.page
	if p.detail == nil {
		return nil, false
	}
	switch key {
	case "v":
		p.reveal = !p.reveal
	case "a", "A":
		return m.openVariableForm(envVar{build: key == "A"}, false), true
	case "e", "enter":
		if selected, ok := p.selectedVariable(); ok {
			return m.openVariableForm(selected, true), true
		}
	case "d":
		if selected, ok := p.selectedVariable(); ok {
			label := m.appName(p.app)
			m.ask("Remove variable", "Remove "+selected.name+" from "+label+"? "+selected.effect(), p.app,
				"Removed "+selected.name+" from "+label,
				deploio.AppChange{Env: []deploio.EnvChange{{Name: selected.name, Build: selected.build, Remove: true}}})
		}
	default:
		if !m.moveInPage(key, len(p.env())) {
			return nil, false
		}
		_, line := m.variablesLines()
		page := max(1, m.pageBodyHeight()-2)
		offset := min(p.offset[pageVariables], max(0, line-4))
		if line >= offset+page {
			offset = line - page + 1
		}
		p.offset[pageVariables] = offset
	}
	return nil, true
}

func (v envVar) effect() string {
	if v.build {
		return "Deploio builds the app again."
	}
	return "Deploio releases the app again."
}

// variableForm is the dialog that adds a variable or changes its value.
type variableForm struct {
	app         deploio.AppSummary
	name, value textinput.Model
	build       bool
	editing     bool
	hidden      bool
	problem     string
}

func (m *Model) openVariableForm(v envVar, editing bool) tea.Cmd {
	field := func(placeholder string) textinput.Model {
		input := textinput.New()
		input.Prompt = ""
		input.Placeholder = placeholder
		input.Width = 48
		return input
	}
	form := variableForm{
		app: m.page.app, name: field("NAME or NAME=value"), value: field("Value"),
		build: v.build, editing: editing, hidden: editing && !m.page.reveal,
	}
	form.name.SetValue(v.name)
	if !form.hidden {
		form.value.SetValue(v.value)
	}
	m.variable, m.dialog = form, dialogVariable
	if editing {
		return m.variable.value.Focus()
	}
	return m.variable.name.Focus()
}

func (m *Model) variableFormKey(msg tea.KeyMsg) tea.Cmd {
	form := &m.variable
	form.problem = ""
	switch msg.String() {
	case "esc":
		m.dialog = dialogNone
		return nil
	case "tab", "shift+tab", "up", "down":
		if form.editing {
			return nil
		}
		if form.name.Focused() {
			form.name.Blur()
			return form.value.Focus()
		}
		form.value.Blur()
		return form.name.Focus()
	case "enter":
		if name, value, found := strings.Cut(form.name.Value(), "="); found && !form.editing {
			form.name.SetValue(name)
			form.value.SetValue(value)
		}
		name := strings.TrimSpace(form.name.Value())
		switch {
		case name == "" || strings.ContainsAny(name, " \t"):
			form.problem = "Type a name without spaces."
			form.value.Blur()
			return form.name.Focus()
		case form.value.Value() == "":
			form.problem = "Type a value."
			form.name.Blur()
			return form.value.Focus()
		}
		m.dialog = dialogNone
		label := m.appName(form.app)
		change := deploio.AppChange{Env: []deploio.EnvChange{{Name: name, Value: form.value.Value(), Build: form.build}}}
		return tea.Batch(updateApp(m.client, form.app, "Set "+name+" on "+label, change),
			m.notify("Updating "+label+"…", false))
	}
	var cmd tea.Cmd
	if form.name.Focused() {
		form.name, cmd = form.name.Update(msg)
	} else {
		form.value, cmd = form.value.Update(msg)
	}
	return cmd
}

func (m Model) variableFormView() string {
	form := m.variable
	title := "Add runtime variable"
	switch {
	case form.editing:
		title = "Edit " + form.name.Value()
	case form.build:
		title = "Add build variable"
	}
	name := form.name.View()
	if form.editing {
		name = form.name.Value()
	}
	lines := kv([][2]string{{"Name", name}, {"Value", form.value.View()}}, 6)
	lines = append(lines, "")
	if form.problem != "" {
		lines = append(lines, " "+sBad.Render(form.problem))
	} else if form.hidden {
		lines = append(lines, " "+sMuted.Render("The current value is hidden. Type the new one."))
	}
	keys := sKey.Render("enter") + sMuted.Render(" save    ")
	if !form.editing {
		keys += sKey.Render("tab") + sMuted.Render(" next field    ")
	}
	lines = append(lines, " "+sMuted.Render(envVar{build: form.build}.effect()), "",
		" "+keys+sKey.Render("esc")+sMuted.Render(" cancel"))
	return dialog(title, lines, 64)
}
