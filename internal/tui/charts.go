package tui

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/NimbleMarkets/ntcharts/linechart/timeserieslinechart"
	"github.com/charmbracelet/lipgloss"

	"github.com/renuo/deploio-cli/internal/deploio"
)

// Ten rows leave eight for the graph, so the labels land on the quarters of
// the Y axis.
const chartHeight = 10

var metricWindows = []struct {
	name   string
	length time.Duration
	// labels is how a time on the X axis is written.
	labels string
}{
	{"1h", time.Hour, "15:04"},
	{"6h", 6 * time.Hour, "15:04"},
	{"24h", 24 * time.Hour, "15:04"},
	{"3d", 3 * 24 * time.Hour, "Mon 15:04"},
	{"7d", 7 * 24 * time.Hour, "Mon 15:04"},
	{"30d", 30 * 24 * time.Hour, "02 Jan"},
}

const defaultWindow = 2

// chart is one graph of the Metrics tab.
type chart struct {
	title, summary string
	series         []deploio.Series
	// top is the least value the Y axis ends at.
	top float64
}

var seriesColors = map[string]lipgloss.TerminalColor{
	"max": cInfo, "avg": cAccent, "limit": cBad,
	"2xx": cGood, "3xx": cInfo, "4xx": cWarn, "5xx": cBad,
}

var otherColors = []lipgloss.TerminalColor{cInfo, cWarn, cGood, cAccent, cBad}

func seriesStyle(name string, i int) lipgloss.Style {
	color, ok := seriesColors[name]
	if !ok {
		color = otherColors[i%len(otherColors)]
	}
	return lipgloss.NewStyle().Foreground(color)
}

// view draws the chart with its title above and its legend below.
func (c chart) view(from, to time.Time, timeLabels string, width int) []string {
	lines := []string{sTitle.Render(c.title) + "  " + sMuted.Render(c.summary)}
	top, points := c.top, 0
	for _, series := range c.series {
		points += len(series.Points)
		for _, point := range series.Points {
			top = max(top, point.Value)
		}
	}
	if points == 0 {
		return append(lines, "", sMuted.Render("No data in this period."))
	}
	top = roundUp(top)

	format := "%.0f"
	switch {
	case top < 2:
		format = "%.2f"
	case top < 20:
		format = "%.1f"
	}
	labelWidth := len(fmt.Sprintf(format, top))
	graph := timeserieslinechart.New(width, chartHeight,
		timeserieslinechart.WithTimeRange(from, to),
		timeserieslinechart.WithYRange(0, top),
		timeserieslinechart.WithAxesStyles(sFaint, sMuted),
		timeserieslinechart.WithXYSteps(len(timeLabels)+5, 2),
		timeserieslinechart.WithXLabelFormatter(func(_ int, v float64) string {
			return time.Unix(int64(v), 0).Format(timeLabels)
		}),
		timeserieslinechart.WithYLabelFormatter(func(_ int, v float64) string {
			return fmt.Sprintf("%*s", labelWidth, fmt.Sprintf(format, v))
		}),
	)
	names := make([]string, 0, len(c.series))
	legend := make([]string, 0, len(c.series))
	for i, series := range c.series {
		style := seriesStyle(series.Name, i)
		names = append(names, series.Name)
		legend = append(legend, style.Render("━━")+" "+sMuted.Render(series.Name))
		graph.SetDataSetStyle(series.Name, style)
		for _, point := range series.Points {
			graph.PushDataSet(series.Name, timeserieslinechart.TimePoint{Time: point.Time, Value: point.Value})
		}
	}
	graph.DrawBrailleDataSets(names)
	lines = append(lines, strings.Split(graph.View(), "\n")...)
	if len(legend) > 1 {
		lines = append(lines, strings.Join(legend, "  "))
	}
	return lines
}

// roundUp returns the next value that splits into four round steps.
func roundUp(value float64) float64 {
	if value <= 0 {
		return 1
	}
	scale := math.Pow(10, math.Floor(math.Log10(value)))
	for _, step := range []float64{1, 1.2, 1.6, 2, 2.4, 3, 4, 5, 6, 8, 10} {
		if value <= step*scale {
			return step * scale
		}
	}
	return 10 * scale
}

// chartGrid puts the charts next to each other in columns.
func chartGrid(charts []chart, from, to time.Time, timeLabels string, width int) []string {
	const gap = 3
	columns := 1
	if width >= 110 {
		columns = 2
	}
	cell := (width - gap*(columns-1)) / columns
	block := lipgloss.NewStyle().Width(cell)
	var lines []string
	for start := 0; start < len(charts); start += columns {
		row := make([]string, 0, 2*columns)
		for i := start; i < min(start+columns, len(charts)); i++ {
			if i > start {
				row = append(row, strings.Repeat(" ", gap))
			}
			row = append(row, block.Render(strings.Join(charts[i].view(from, to, timeLabels, cell), "\n")))
		}
		lines = append(lines, strings.Split(lipgloss.JoinHorizontal(lipgloss.Top, row...), "\n")...)
		lines = append(lines, "")
	}
	return lines
}

// metricCharts turns the metrics of an app into the charts to show.
func metricCharts(metrics *deploio.Metrics) []chart {
	charts := []chart{
		{title: "Memory", summary: memorySummary(metrics.Memory), series: metrics.Memory},
		{title: "CPU", summary: nowAndPeak(metrics.CPU, "max", "%", "of the limit"), series: metrics.CPU, top: 10},
		{title: "Requests", summary: requestSummary(metrics.Requests), series: metrics.Requests},
		{title: "Response time", summary: nowAndPeak(metrics.ResponseTime, "avg", " ms", "on average"),
			series: metrics.ResponseTime},
	}
	if len(metrics.WorkerMemory)+len(metrics.WorkerCPU) > 0 {
		charts = append(charts,
			chart{title: "Worker jobs: memory", summary: "MiB", series: metrics.WorkerMemory},
			chart{title: "Worker jobs: CPU", summary: "% of the limit", series: metrics.WorkerCPU, top: 10},
		)
	}
	return charts
}

func find(series []deploio.Series, name string) (now, peak float64, ok bool) {
	for _, s := range series {
		if s.Name != name || len(s.Points) == 0 {
			continue
		}
		for _, point := range s.Points {
			peak = max(peak, point.Value)
		}
		return s.Points[len(s.Points)-1].Value, peak, true
	}
	return 0, 0, false
}

func memorySummary(series []deploio.Series) string {
	now, peak, ok := find(series, "max")
	if !ok {
		return "MiB"
	}
	text := fmt.Sprintf("%.0f MiB now · %.0f MiB peak", now, peak)
	if limit, _, ok := find(series, "limit"); ok && limit > 0 {
		text += fmt.Sprintf(" · %.0f%% of %.0f MiB", peak/limit*100, limit)
	}
	return text
}

func nowAndPeak(series []deploio.Series, name, unit, what string) string {
	now, peak, ok := find(series, name)
	if !ok {
		return strings.TrimSpace(unit + " " + what)
	}
	return fmt.Sprintf("%s%s now · %s%s peak, %s", short(now), unit, short(peak), unit, what)
}

func requestSummary(series []deploio.Series) string {
	var total, failed float64
	for _, s := range series {
		for i, point := range s.Points {
			if i == 0 {
				continue
			}
			count := point.Value * point.Time.Sub(s.Points[i-1].Time).Minutes()
			total += count
			if s.Name == "5xx" {
				failed += count
			}
		}
	}
	if total == 0 {
		return "per minute"
	}
	return fmt.Sprintf("per minute · %s in total · %.1f%% failed (5xx)", count(total), failed/total*100)
}

func short(value float64) string {
	if value < 10 {
		return fmt.Sprintf("%.1f", value)
	}
	return fmt.Sprintf("%.0f", value)
}

func count(value float64) string {
	switch {
	case value >= 1e6:
		return fmt.Sprintf("%.1fM", value/1e6)
	case value >= 1e4:
		return fmt.Sprintf("%.0fk", value/1e3)
	case value >= 1e3:
		return fmt.Sprintf("%.1fk", value/1e3)
	}
	return fmt.Sprintf("%.0f", value)
}
