package tui

import (
	"strings"
	"testing"

	"github.com/renuo/deploio-cli/internal/deploio"
)

func TestResourcesAreChangedAsADraftFirst(t *testing.T) {
	m := keys(testModel(t), "j", "j", "enter")
	m.page.detail = deploio.Obj{"spec": map[string]any{"forProvider": map[string]any{"config": map[string]any{
		"workerJobs": []any{map[string]any{"name": "sidekiq", "size": "micro"}},
	}}}}
	if view := m.View(); !strings.Contains(view, "Resources") || !strings.Contains(view, "sidekiq") {
		t.Fatalf("overview misses the resources:\n%s", view)
	}

	m = keys(m, "+", "s")
	view := m.View()
	for _, text := range []string{"Not applied yet.", "was mini ×2", "standard-1", "×3", "enter apply"} {
		if !strings.Contains(view, text) {
			t.Errorf("draft misses %q:\n%s", text, view)
		}
	}
	if m.dialog != dialogNone {
		t.Fatal("a draft must not ask before enter")
	}

	m = keys(m, "enter")
	change := m.confirm.change
	if m.dialog != dialogConfirm || change.Size != "standard-1" || change.Replicas == nil || *change.Replicas != 3 {
		t.Fatalf("change is %+v", change)
	}

	m = keys(m, "esc", "j", "s", "enter")
	if size := m.confirm.change.WorkerSizes["sidekiq"]; size != "mini" || !strings.Contains(m.View(), "worker sidekiq") {
		t.Fatalf("worker change is %+v:\n%s", m.confirm.change, m.View())
	}

	m = keys(m, "esc", "esc")
	if m.page == nil || m.page.drafting {
		t.Error("esc must discard the draft and stay on the page")
	}
	if m = keys(m, "k", "-", "+"); m.page.drafting {
		t.Error("back at the values of the app there is nothing to apply")
	}
}
