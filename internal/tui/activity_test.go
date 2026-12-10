package tui

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/renuo/deploio-cli/internal/deploio"
)

func build(name, status, at string) deploio.Obj {
	return deploio.Obj{
		"metadata": map[string]any{"name": name, "creationTimestamp": at},
		"spec": map[string]any{"forProvider": map[string]any{
			"sourceConfig": map[string]any{"git": map[string]any{"revision": "3d8d8d0300000000000000000000000000000000"}},
		}},
		"status": map[string]any{"atProvider": map[string]any{"buildStatus": status}},
	}
}

func release(name, build, at, size string, paused bool, env map[string]string) deploio.Obj {
	vars := []any{}
	for key, value := range env {
		vars = append(vars, map[string]any{"origin": "application", "value": map[string]any{"name": key, "value": value}})
	}
	return deploio.Obj{
		"metadata": map[string]any{"name": name, "creationTimestamp": at},
		"spec": map[string]any{"forProvider": map[string]any{
			"build":  map[string]any{"name": build},
			"paused": paused,
			"configuration": map[string]any{
				"size":     map[string]any{"value": size},
				"replicas": map[string]any{"value": int64(1)},
				"env":      vars,
			},
		}},
		"status": map[string]any{"atProvider": map[string]any{"releaseStatus": "superseded"}},
	}
}

func TestActivityTellsWhatEachReleaseChanged(t *testing.T) {
	builds := []deploio.Obj{build("main-build-1", "success", "2026-12-10T09:00:00Z"),
		build("main-build-2", "error", "2026-12-10T09:40:00Z")}
	releases := []deploio.Obj{
		release("r5", "main-build-1", "2026-12-10T09:30:00Z", "micro", false, map[string]string{"A": "1", "RELEASE_TRIGGER": "t2"}),
		release("r1", "main-build-1", "2026-12-10T09:05:00Z", "micro", false, map[string]string{"A": "1", "B": "x"}),
		release("r2", "main-build-1", "2026-12-10T09:10:00Z", "mini", false, map[string]string{"A": "1", "B": "x"}),
		release("r3", "main-build-1", "2026-12-10T09:15:00Z", "mini", true, map[string]string{"A": "2"}),
		release("r4", "main-build-1", "2026-12-10T09:20:00Z", "micro", false, map[string]string{"A": "1", "RELEASE_TRIGGER": "t1"}),
	}
	var got []string
	for _, e := range activity(builds, releases) {
		got = append(got, e.name+": "+e.title)
	}
	want := []string{
		"main-build-2: Build failed",
		"r5: Release retried",
		"r4: Resumed, Scaled to micro ×1, Set A",
		"r3: Paused, Set A, Removed B",
		"r2: Scaled to mini ×1",
		"r1: Deployed main-build-1",
		"main-build-1: Build succeeded",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("timeline is\n%s", strings.Join(got, "\n"))
	}
}

func TestReleaseLogsCoverTheTimeTheReleaseWasCurrent(t *testing.T) {
	m := keys(testModel(t), "enter", "2")
	m = send(m, releasesMsg{key: appKey(m.page.app), releases: []deploio.Obj{
		release("old", "main-build-1", "2026-12-10T09:00:00Z", "micro", false, nil),
		release("new", "main-build-1", "2026-12-10T10:00:00Z", "mini", false, nil),
	}})
	if view := m.View(); !strings.Contains(view, "Scaled to mini ×1") {
		t.Fatalf("activity misses the release:\n%s", view)
	}
	m = keys(m, "j", "enter")
	logs := m.page.eventLogs
	if logs == nil {
		t.Fatal("enter did not open the logs")
	}
	query := logs.query()
	if query.Kind != "runtime" || query.Since != created(m.page.releases[1]) || !query.Until.Equal(time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)) {
		t.Errorf("query is %+v", query)
	}
	if m = keys(m, "esc"); m.page == nil || m.page.eventLogs != nil {
		t.Error("esc should go back to the timeline")
	}
}
