package tui

import (
	"reflect"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/renuo/deploio-cli/internal/deploio"
	"github.com/renuo/deploio-cli/internal/deploio/deploiotest"
)

func testModel(t *testing.T) Model {
	t.Helper()
	client := deploiotest.New(t, deploiotest.Setup{DryRun: true})
	m := New(client)
	m = send(m, tea.WindowSizeMsg{Width: 140, Height: 40})
	m = send(m, orgsMsg{orgs: []deploio.Org{{Name: "acme", Current: true}, {Name: "other"}}})
	return send(m, appsMsg{apps: []deploio.AppSummary{
		{Namespace: "acme-shop", Name: "main", Ready: true, Size: "mini", Replicas: 2, URL: "https://shop.example"},
		{Namespace: "acme-blog", Name: "main", Ready: true, Size: "micro", Replicas: 1},
		{Namespace: "acme-blog", Name: "develop", Paused: true, Size: "micro"},
	}})
}

func send(m Model, msg tea.Msg) Model {
	next, _ := m.Update(msg)
	return next.(Model)
}

func keys(m Model, names ...string) Model {
	for _, name := range names {
		msg := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(name)}
		switch name {
		case "enter":
			msg = tea.KeyMsg{Type: tea.KeyEnter}
		case "esc":
			msg = tea.KeyMsg{Type: tea.KeyEsc}
		case "tab":
			msg = tea.KeyMsg{Type: tea.KeyTab}
		}
		m = send(m, msg)
	}
	return m
}

func TestAppsAreGroupedByProject(t *testing.T) {
	view := testModel(t).View()
	blog, shop := strings.Index(view, "BLOG"), strings.Index(view, "SHOP")
	if blog < 0 || shop < 0 || blog > shop {
		t.Fatalf("projects missing or out of order:\n%s", view)
	}
	if !strings.Contains(view, "3 apps") || !strings.Contains(view, "paused") {
		t.Errorf("counts or states missing:\n%s", view)
	}
}

func TestKeysTypedInOneBurstAreHandledOneByOne(t *testing.T) {
	m := send(testModel(t), tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("jj")})
	if app, _ := m.selectedApp(); m.appName(app) != "shop-main" {
		t.Errorf("selected %q, want shop-main", m.appName(app))
	}
}

func TestFilter(t *testing.T) {
	m := keys(testModel(t), "/", "s", "h", "o", "enter")
	if items := m.visibleItems(); len(items) != 1 || items[0].app.Namespace != "acme-shop" {
		t.Errorf("filter kept %v", items)
	}
	if m = keys(m, "esc"); len(m.visibleItems()) != 3 {
		t.Error("esc did not clear the filter")
	}
}

func TestOpenAppAndGoBack(t *testing.T) {
	m := keys(testModel(t), "j", "j", "enter")
	if m.page == nil || m.page.app.Namespace != "acme-shop" {
		t.Fatal("enter did not open the app")
	}
	m = send(m, detailMsg{key: "acme-shop/main", app: deploio.Obj{"spec": map[string]any{"forProvider": map[string]any{
		"git":    map[string]any{"url": "git@github.com:acme/shop.git"},
		"config": map[string]any{"env": []any{map[string]any{"name": "TOKEN", "value": "hunter2"}}},
	}}}})
	if view := m.View(); !strings.Contains(view, "git@github.com:acme/shop.git") {
		t.Errorf("overview misses the git url:\n%s", view)
	}

	m = keys(m, "5")
	if view := m.View(); !strings.Contains(view, "TOKEN") || strings.Contains(view, "hunter2") {
		t.Errorf("variables must show names and hide values:\n%s", view)
	}
	if view := keys(m, "v").View(); !strings.Contains(view, "hunter2") {
		t.Error("v did not show the values")
	}
	if m = keys(m, "esc"); m.page != nil {
		t.Error("esc did not go back")
	}
}

func TestActionsAskFirst(t *testing.T) {
	m := keys(testModel(t), "j", "j", "B")
	if m.dialog != dialogConfirm {
		t.Fatal("no confirmation")
	}
	if want := "Build shop-main again"; !strings.Contains(m.View(), want) || !m.confirm.change.RetryBuild {
		t.Errorf("dialog misses %q:\n%s", want, m.View())
	}
	if m = keys(m, "esc"); m.dialog != dialogNone {
		t.Error("esc did not cancel")
	}

	m = keys(m, "S", "j", "enter")
	if replicas := m.confirm.change.Replicas; replicas == nil || *replicas != 3 {
		t.Errorf("scale change is %+v", m.confirm.change)
	}
	m = keys(m, "esc", "k", "P")
	if pause := m.confirm.change.Pause; pause == nil || !*pause {
		t.Errorf("pause change is %+v", m.confirm.change)
	}
	m = keys(m, "esc", "H")
	if basicAuth := m.confirm.change.BasicAuth; basicAuth == nil || !*basicAuth {
		t.Errorf("basic auth change is %+v", m.confirm.change)
	}
}

func TestPaletteFindsAppsAndActions(t *testing.T) {
	m := keys(testModel(t), ":", "s", "h", "o", "p")
	items := m.palette.matching()
	if len(items) == 0 || items[0].title != "Open shop-main" {
		t.Fatalf("first result is %v", items)
	}
	if m = keys(m, "enter"); m.page == nil || m.page.app.Namespace != "acme-shop" {
		t.Error("enter did not open the app")
	}
	if matchScore("rb", "Retry build") == 0 || matchScore("xyz", "Retry build") != 0 {
		t.Error("letters in order should match, others not")
	}
}

func TestLogViewFiltersAndKeepsThePlace(t *testing.T) {
	logs := newLogView(nil, deploio.AppSummary{Namespace: "acme-shop", Name: "main"})
	logs.resize(80, 6)
	logs.gen = 1
	logs.receive(logMsg{gen: 1, lines: []string{"one", "two ERROR", "three"}})
	logs.receive(logMsg{gen: 0, lines: []string{"from an older run"}})
	if len(logs.lines) != 3 {
		t.Fatalf("got %d lines", len(logs.lines))
	}
	logs.search.SetValue("error")
	if got := logs.matching(); len(got) != 1 || got[0] != "two ERROR" {
		t.Errorf("filter gave %v", got)
	}
	want := deploio.LogQuery{Project: "acme-shop", App: "main", Kind: "app", Follow: true, Lines: 500, NoLabels: true}
	if got := logs.query(); !reflect.DeepEqual(got, want) {
		t.Errorf("query is %+v", got)
	}
}

func variablesPage(t *testing.T) Model {
	t.Helper()
	m := keys(testModel(t), "j", "j", "enter", "5")
	return send(m, detailMsg{key: "acme-shop/main", app: deploio.Obj{"spec": map[string]any{"forProvider": map[string]any{
		"config": map[string]any{"env": []any{
			map[string]any{"name": "TOKEN", "value": "hunter2"},
			map[string]any{"name": "API_URL", "value": "https://api.example"},
		}},
		"buildEnv": []any{map[string]any{"name": "NODE_ENV", "value": "production"}},
	}}}})
}

func TestAddVariable(t *testing.T) {
	m := keys(variablesPage(t), "a")
	if m.dialog != dialogVariable {
		t.Fatal("a did not open the form")
	}
	if m = keys(m, "enter"); m.dialog != dialogVariable || !strings.Contains(m.View(), "Type a name") {
		t.Errorf("an empty name was accepted:\n%s", m.View())
	}
	m = keys(m, "R", "A", "I", "L", "S", "=", "j", "enter")
	if m.dialog != dialogNone || !strings.Contains(m.View(), "Updating shop-main") {
		t.Errorf("NAME=value was not saved:\n%s", m.View())
	}

	m = keys(m, "A", "D", "E", "B", "U", "G", "tab", "1")
	if view := m.View(); !strings.Contains(view, "Add build variable") || !strings.Contains(view, "builds the app again") {
		t.Errorf("build form is wrong:\n%s", view)
	}
	if m = keys(m, "esc"); m.dialog != dialogNone {
		t.Error("esc did not close the form")
	}
}

func TestEditAndRemoveVariable(t *testing.T) {
	m := keys(variablesPage(t), "j", "e")
	if view := m.View(); !strings.Contains(view, "Edit TOKEN") || strings.Contains(view, "hunter2") {
		t.Fatalf("editing must name the variable and keep a hidden value hidden:\n%s", view)
	}
	m = keys(m, "esc", "v", "e")
	if !strings.Contains(m.View(), "hunter2") || m.variable.value.Value() != "hunter2" {
		t.Errorf("a shown value was not filled in:\n%s", m.View())
	}

	m = keys(m, "esc", "j", "d")
	want := deploio.EnvChange{Name: "NODE_ENV", Build: true, Remove: true}
	if m.dialog != dialogConfirm || len(m.confirm.change.Env) != 1 || m.confirm.change.Env[0] != want {
		t.Errorf("remove asks for %+v", m.confirm.change)
	}
}

func TestBasicAuthLoginIsShownAndCleared(t *testing.T) {
	m := send(testModel(t), loginMsg{app: "shop-main", user: "main", password: "s3cret"})
	if view := m.View(); m.dialog != dialogLogin || !strings.Contains(view, "s3cret") {
		t.Fatalf("login is not shown:\n%s", view)
	}
	if m = keys(m, "esc"); m.dialog != dialogNone || m.login.password != "" {
		t.Error("esc did not close the dialog and forget the password")
	}
}
