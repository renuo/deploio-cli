package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// fit cuts or pads text to exactly width cells.
func fit(text string, width int) string {
	if width <= 0 {
		return ""
	}
	if lipgloss.Width(text) > width {
		text = ansi.Truncate(text, width, "…")
	}
	return text + strings.Repeat(" ", width-lipgloss.Width(text))
}

// spread puts left and right at the two ends of a line of width cells.
func spread(left, right string, width int) string {
	gap := width - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 1 {
		left = ansi.Truncate(left, max(0, width-lipgloss.Width(right)-1), "…")
		gap = max(1, width-lipgloss.Width(left)-lipgloss.Width(right))
	}
	return left + strings.Repeat(" ", gap) + right
}

// panel draws a rounded box of exactly width x height with the title set
// into the top border.
func panel(title, body string, width, height int, focused bool) string {
	border := sFaint
	if focused {
		border = sAccent
	}
	inner := max(0, width-2)

	top := "╭" + strings.Repeat("─", inner) + "╮"
	if title != "" && inner > 6 {
		label := ansi.Truncate(title, inner-4, "…")
		rest := inner - 3 - lipgloss.Width(label)
		top = border.Render("╭─ ") + sBold.Render(label) + border.Render(" "+strings.Repeat("─", max(0, rest))+"╮")
	} else {
		top = border.Render(top)
	}

	lines := strings.Split(body, "\n")
	out := make([]string, 0, height)
	out = append(out, top)
	side := border.Render("│")
	for i := 0; i < height-2; i++ {
		line := ""
		if i < len(lines) {
			line = lines[i]
		}
		out = append(out, side+fit(line, inner)+side)
	}
	out = append(out, border.Render("╰"+strings.Repeat("─", inner)+"╯"))
	return strings.Join(out, "\n")
}

// overlay draws box over the middle of base.
func overlay(base, box string, width, height int) string {
	baseLines := strings.Split(base, "\n")
	for len(baseLines) < height {
		baseLines = append(baseLines, "")
	}
	boxLines := strings.Split(box, "\n")
	boxWidth := 0
	for _, line := range boxLines {
		boxWidth = max(boxWidth, lipgloss.Width(line))
	}
	x := max(0, (width-boxWidth)/2)
	y := max(0, (height-len(boxLines))/3)
	for i, line := range boxLines {
		if y+i >= len(baseLines) {
			break
		}
		under := fit(baseLines[y+i], width)
		baseLines[y+i] = ansi.Truncate(under, x, "") + fit(line, boxWidth) + ansi.TruncateLeft(under, x+boxWidth, "")
	}
	return strings.Join(baseLines, "\n")
}

// dialog is a box for overlays, sized to its content.
func dialog(title string, lines []string, minWidth int) string {
	width := max(minWidth, lipgloss.Width(title)+6)
	for _, line := range lines {
		width = max(width, lipgloss.Width(line)+4)
	}
	padded := make([]string, 0, len(lines)+2)
	padded = append(padded, "")
	for _, line := range lines {
		padded = append(padded, " "+line)
	}
	padded = append(padded, "")
	return panel(title, strings.Join(padded, "\n"), width, len(padded)+2, true)
}

func dot(state string) string {
	if state == "paused" {
		return sMuted.Render("◌")
	}
	return stateStyle(state).Render("●")
}

// state renders a status word with its dot, like "● available".
func state(word string) string {
	if word == "" {
		word = "-"
	}
	return dot(word) + " " + stateStyle(word).Render(word)
}

// kv renders "Label   value" rows with aligned values.
func kv(rows [][2]string, labelWidth int) []string {
	out := make([]string, 0, len(rows))
	for _, row := range rows {
		value := row[1]
		if value == "" {
			value = sMuted.Render("-")
		}
		out = append(out, " "+sMuted.Render(fit(row[0], labelWidth))+" "+value)
	}
	return out
}

// meter is a horizontal bar for a percentage. Above 100% it stays full.
func meter(percent float64, width int) string {
	filled := int(percent / 100 * float64(width))
	filled = max(0, min(width, filled))
	style := sGood
	switch {
	case percent >= 90:
		style = sBad
	case percent >= 70:
		style = sWarn
	}
	return style.Render(strings.Repeat("█", filled)) + sFaint.Render(strings.Repeat("░", width-filled))
}

var sparkLevels = []rune("▁▂▃▄▅▆▇█")

// sparkline draws the last width values scaled to top.
func sparkline(values []float64, width int, top float64) string {
	if width <= 0 {
		return ""
	}
	if len(values) > width {
		values = values[len(values)-width:]
	}
	for _, v := range values {
		top = max(top, v)
	}
	var b strings.Builder
	b.WriteString(strings.Repeat(" ", width-len(values)))
	for _, v := range values {
		level := 0
		if top > 0 {
			level = int(v / top * float64(len(sparkLevels)-1))
		}
		b.WriteRune(sparkLevels[max(0, min(len(sparkLevels)-1, level))])
	}
	return b.String()
}

// hints renders "key action" pairs for the bottom line.
func hints(pairs [][2]string, width int) string {
	parts := make([]string, 0, len(pairs))
	for _, pair := range pairs {
		parts = append(parts, sKey.Render(pair[0])+" "+sMuted.Render(pair[1]))
	}
	return " " + ansi.Truncate(strings.Join(parts, sFaint.Render("  ·  ")), max(0, width-2), "…")
}

// column describes one column of a grid.
type column struct {
	title string
	// max limits the width; 0 means no limit.
	max int
	// style colors a cell that is not selected.
	style func(cell string) lipgloss.Style
}

// grid renders rows as an aligned table with a header, a cursor and
// scrolling. It returns exactly height lines of width cells.
func grid(columns []column, rows [][]string, cursor, offset, width, height int, empty string) []string {
	widths := make([]int, len(columns))
	for i, col := range columns {
		widths[i] = lipgloss.Width(col.title)
	}
	for _, row := range rows {
		for i, cell := range row {
			if i < len(widths) {
				widths[i] = max(widths[i], lipgloss.Width(cell))
			}
		}
	}
	for i, col := range columns {
		if col.max > 0 {
			widths[i] = min(widths[i], col.max)
		}
	}

	line := func(cells []string, styled bool) string {
		var b strings.Builder
		b.WriteString(" ")
		for i := range columns {
			cell := ""
			if i < len(cells) {
				cell = cells[i]
			}
			text := fit(cell, widths[i])
			if styled && columns[i].style != nil {
				text = columns[i].style(cell).Render(text)
			}
			b.WriteString(text + "   ")
		}
		return b.String()
	}

	titles := make([]string, len(columns))
	for i, col := range columns {
		titles[i] = col.title
	}
	out := []string{sMuted.Render(fit(line(titles, false), width))}
	for i := offset; i < len(rows) && len(out) < height; i++ {
		if i == cursor {
			out = append(out, sSelected.Render(fit(line(rows[i], false), width)))
		} else {
			out = append(out, fit(line(rows[i], true), width))
		}
	}
	if len(rows) == 0 {
		out = append(out, sMuted.Render(fit(" "+empty, width)))
	}
	for len(out) < height {
		out = append(out, strings.Repeat(" ", width))
	}
	return out
}

// scrollTo returns the offset that keeps cursor inside a window of page rows.
func scrollTo(cursor, offset, page, total int) int {
	if cursor < offset {
		offset = cursor
	}
	if cursor >= offset+page {
		offset = cursor - page + 1
	}
	return max(0, min(offset, total-page))
}

func firstLine(text string) string {
	return strings.SplitN(strings.TrimSpace(text), "\n", 2)[0]
}

func plural(n int, word string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, word)
	}
	return fmt.Sprintf("%d %ss", n, word)
}
