// Package ui prints messages, tables and detail views for the plain
// (non-TUI) commands.
package ui

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/term"
	"github.com/mattn/go-isatty"
)

var (
	Out io.Writer = os.Stdout
	Err io.Writer = os.Stderr

	// Color turns styling, clickable links and the spinner on or off.
	Color = isatty.IsTerminal(os.Stdout.Fd())
	// Quiet turns the spinner off, for runs that print while they load.
	Quiet bool
)

var (
	accent = lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "#4F46E5", Dark: "#8E86FF"})
	muted  = lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "#6B7280", Dark: "#8A8FA3"})
	faint  = lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "#C9CDD6", Dark: "#454A5C"})
	good   = lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "#15803D", Dark: "#4ADE80"})
	bad    = lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "#DC2626", Dark: "#F87171"})
	warn   = lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "#B45309", Dark: "#FBBF24"})
	info   = lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "#0369A1", Dark: "#38BDF8"})
	bold   = lipgloss.NewStyle().Bold(true)
)

func paint(style lipgloss.Style, text string) string {
	if !Color {
		return text
	}
	return style.Render(text)
}

func Green(text string) string  { return paint(good, text) }
func Red(text string) string    { return paint(bad, text) }
func Yellow(text string) string { return paint(warn, text) }
func Dim(text string) string    { return paint(muted, text) }
func Bold(text string) string   { return paint(bold, text) }
func Accent(text string) string { return paint(accent, text) }

func Success(msg string) { fmt.Fprintln(Out, paint(good, "✓ ")+msg) }
func Error(msg string)   { fmt.Fprintln(Err, paint(bad, "✗ "+msg)) }
func Warning(msg string) { fmt.Fprintln(Out, paint(warn, "! ")+msg) }
func Info(msg string)    { fmt.Fprintln(Out, paint(info, "→ ")+msg) }
func Command(cmd string) { fmt.Fprintln(Out, paint(muted, "$ ")+paint(bold, cmd)) }
func Line(text string)   { fmt.Fprintln(Out, text) }

// Title is the first line of a detail view, like "shop-main  app".
func Title(name, kind string) {
	fmt.Fprintln(Out, paint(bold.Inherit(accent), name)+"  "+paint(muted, kind))
}

// Header starts a section of a detail view.
func Header(text string) {
	fmt.Fprintln(Out)
	fmt.Fprintln(Out, paint(bold, text))
}

// Footer is the summary line under a table.
func Footer(parts ...string) {
	fmt.Fprintln(Out)
	fmt.Fprintln(Out, paint(muted, strings.Join(parts, " · ")))
}

// Status colors a state word and puts a dot in front of it. Without color
// the word is returned as it is.
func Status(word string) string {
	if word == "" || word == "-" {
		return Dim("-")
	}
	if !Color {
		return word
	}
	style := info
	switch strings.ToLower(word) {
	case "ready", "available", "success", "succeeded", "true", "yes", "verified", "issued", "on":
		style = good
	case "error", "failed", "failure", "not ready", "false", "no", "crashed", "unverified":
		style = bad
	case "building", "running", "pending", "progressing", "deploying", "unknown":
		style = warn
	case "paused", "superseded", "replaced", "off":
		return muted.Render("◌ " + word)
	}
	return style.Render("● " + word)
}

// Meter is a bar for a percentage.
func Meter(percent float64, width int) string {
	filled := max(0, min(width, int(percent/100*float64(width))))
	style := good
	switch {
	case percent >= 90:
		style = bad
	case percent >= 70:
		style = warn
	}
	if !Color {
		return "[" + strings.Repeat("#", filled) + strings.Repeat(".", width-filled) + "]"
	}
	return style.Render(strings.Repeat("█", filled)) + faint.Render(strings.Repeat("░", width-filled))
}

// Link makes text clickable in terminals that support OSC 8 hyperlinks.
func Link(text, url string) string {
	if !Color {
		return text
	}
	if url == "" {
		url = text
		if !strings.HasPrefix(url, "http") {
			url = "https://" + url
		}
	}
	return "\x1b]8;;" + url + "\x1b\\" + text + "\x1b]8;;\x1b\\"
}

func List(items []string) {
	for _, item := range items {
		fmt.Fprintln(Out, "  "+paint(muted, "•")+" "+item)
	}
}

// Fields prints "label  value" rows with aligned values.
func Fields(rows [][]string) {
	width := 0
	for _, row := range rows {
		width = max(width, lipgloss.Width(row[0]))
	}
	for _, row := range rows {
		value := ""
		if len(row) > 1 {
			value = row[1]
		}
		fmt.Fprintln(Out, "  "+paint(muted, pad(row[0], width))+"  "+value)
	}
}

// Table prints rows under a header line. Without headers it prints fields.
func Table(rows [][]string, headers []string) {
	if headers == nil {
		Fields(rows)
		return
	}
	GroupedTable([][][]string{rows}, headers)
}

// rightAligned are the columns that hold amounts.
var rightAligned = map[string]bool{"PRICE": true, "SIZE ON DISK": true}

// GroupedTable prints all groups as one table with an empty line between
// groups. Lines are cut to the terminal width.
func GroupedTable(groups [][][]string, headers []string) {
	var all [][]string
	for _, group := range groups {
		all = append(all, group...)
	}
	if len(all) == 0 {
		return
	}

	columns := len(headers)
	for _, row := range all {
		columns = max(columns, len(row))
	}
	widths := make([]int, columns)
	for _, row := range append([][]string{headers}, all...) {
		for i, cell := range row {
			widths[i] = max(widths[i], lipgloss.Width(cell))
		}
	}

	limit := 0
	if Color {
		if width, _, err := term.GetSize(os.Stdout.Fd()); err == nil {
			limit = width
		}
	}
	line := func(row []string) string {
		cells := make([]string, columns)
		for i, width := range widths {
			cell := ""
			if i < len(row) {
				cell = row[i]
			}
			if i < len(headers) && rightAligned[headers[i]] {
				cells[i] = strings.Repeat(" ", width-lipgloss.Width(cell)) + cell
			} else {
				cells[i] = pad(cell, width)
			}
		}
		text := strings.TrimRight(strings.Join(cells, "   "), " ")
		if limit > 0 && lipgloss.Width(text) > limit {
			text = ansi.Truncate(text, limit, "…")
		}
		return text
	}

	if headers != nil {
		total := -3
		for _, width := range widths {
			total += width + 3
		}
		if limit > 0 {
			total = min(total, limit)
		}
		fmt.Fprintln(Out, paint(muted.Bold(true), line(headers)))
		fmt.Fprintln(Out, paint(faint, strings.Repeat("─", total)))
	}
	first := true
	for _, group := range groups {
		if len(group) == 0 {
			continue
		}
		if !first {
			fmt.Fprintln(Out)
		}
		first = false
		for _, row := range group {
			fmt.Fprintln(Out, line(row))
		}
	}
}

func pad(text string, width int) string {
	return text + strings.Repeat(" ", max(0, width-lipgloss.Width(text)))
}

// Spin shows a spinner on stderr while fn runs. It stays silent when the
// output is not a terminal and for work that is done in a moment.
func Spin(label string, fn func()) {
	if !Color || Quiet || !isatty.IsTerminal(os.Stderr.Fd()) {
		fn()
		return
	}
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		select {
		case <-done:
			return
		case <-time.After(120 * time.Millisecond):
		}
		frames := []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
		ticker := time.NewTicker(80 * time.Millisecond)
		defer ticker.Stop()
		for i := 0; ; i++ {
			fmt.Fprint(Err, "\r"+accent.Render(frames[i%len(frames)])+" "+muted.Render(label+"…"))
			select {
			case <-done:
				fmt.Fprint(Err, "\r\x1b[2K")
				return
			case <-ticker.C:
			}
		}
	}()
	fn()
	close(done)
	wg.Wait()
}

// Presence returns fallback when value is empty.
func Presence(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

// Truncate shortens value to max characters, ending in "...".
func Truncate(value string, max int) string {
	runes := []rune(value)
	if max <= 3 || len(runes) <= max {
		return value
	}
	return string(runes[:max-3]) + "..."
}
