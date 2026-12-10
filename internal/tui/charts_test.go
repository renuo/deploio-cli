package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/renuo/deploio-cli/internal/deploio"
)

func testMetrics() *deploio.Metrics {
	from := time.Date(2026, 12, 10, 14, 0, 0, 0, time.Local)
	line := func(name string, values ...float64) deploio.Series {
		series := deploio.Series{Name: name}
		for i, value := range values {
			at := from.Add(time.Duration(i) * 30 * time.Minute)
			series.Points = append(series.Points, deploio.Point{Time: at, Value: value})
		}
		return series
	}
	return &deploio.Metrics{
		From: from, To: from.Add(time.Hour),
		Memory:   []deploio.Series{line("max", 300, 420, 400), line("limit", 640, 640, 640)},
		CPU:      []deploio.Series{line("max", 5, 60, 20)},
		Requests: []deploio.Series{line("2xx", 100, 100, 100), line("5xx", 0, 25, 25)},
		Restarts: 2,
	}
}

func TestMetricsTabShowsHistory(t *testing.T) {
	m := keys(testModel(t), "enter", "4")
	if m.page.tab != pageMetrics || !m.page.metricsBusy {
		t.Fatal("the Metrics tab did not ask for the history")
	}
	m = send(m, metricsMsg{key: appKey(m.page.app), window: metricWindows[defaultWindow].length, metrics: testMetrics()})
	view := ansi.Strip(m.View())
	for _, want := range []string{
		"400 MiB now · 420 MiB peak · 66% of 640 MiB", "800│", "20% now · 60% peak",
		"7.5k in total · 20.0% failed (5xx)", "No data in this period.", "2 restarts in this period", "14:00",
	} {
		if !strings.Contains(view, want) {
			t.Errorf("%q missing:\n%s", want, view)
		}
	}
}

func TestMetricsPeriod(t *testing.T) {
	m := keys(testModel(t), "enter", "4")
	m = send(m, metricsMsg{key: appKey(m.page.app), window: metricWindows[defaultWindow].length, metrics: testMetrics()})
	m = keys(m, "]")
	if m.page.window != defaultWindow+1 || m.page.metrics != nil || !m.page.metricsBusy {
		t.Fatalf("] did not ask for a longer period: window %d", m.page.window)
	}
	m = send(m, metricsMsg{key: appKey(m.page.app), window: metricWindows[defaultWindow].length, metrics: testMetrics()})
	if m.page.metrics != nil {
		t.Error("the answer for the old period was shown")
	}
}
