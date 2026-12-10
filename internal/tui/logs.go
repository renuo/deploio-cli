package tui

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/renuo/deploio-cli/internal/deploio"
)

const (
	maxLogLines = 5000
	logBatch    = 400
)

// logKinds are the live logs of an app; build and release logs are in Activity.
var logKinds = []string{"app", "worker_job", "scheduled_job", "event", "runtime"}

// logGen numbers every log read, so lines of an old read are dropped.
var logGen int

// openLogs starts reading logs; tests replace it.
var openLogs = func(ctx context.Context, client *deploio.Client, query deploio.LogQuery) (io.ReadCloser, <-chan error) {
	return client.StreamLogs(ctx, query)
}

type logMsg struct {
	gen   int
	lines []string
	done  bool
	err   error
	next  tea.Cmd
}

// logView shows the logs of an app, a build or a release and keeps reading
// while they come in.
type logView struct {
	client *deploio.Client
	app    deploio.AppSummary
	// kind is the type of app logs. build or release, when set, show that
	// build, or the app while that release was current, instead.
	kind         string
	build        string
	release      string
	since, until time.Time
	// top keeps the first lines in view until the user scrolls.
	top    bool
	follow bool
	wrap   bool
	labels bool

	lines []string
	// offset is how many lines the view is scrolled up from the newest one.
	offset        int
	width, height int

	search    textinput.Model
	searching bool

	gen     int
	cancel  context.CancelFunc
	started bool
	running bool
	err     error
}

func newLogView(client *deploio.Client, app deploio.AppSummary) logView {
	search := textinput.New()
	search.Prompt = "/"
	search.CharLimit = 80
	search.PromptStyle, search.TextStyle = sAccent, sAccent
	return logView{client: client, app: app, kind: "app", follow: true, search: search}
}

func (l *logView) resize(width, height int) {
	l.width, l.height = width, height
}

func (l *logView) query() deploio.LogQuery {
	query := deploio.LogQuery{Project: l.app.Namespace, Follow: l.follow, NoLabels: !l.labels}
	switch {
	case l.build != "":
		query.Builds, query.Build, query.Since, query.Lines = true, l.build, l.since, 2000
	case l.release != "":
		query.App, query.Kind, query.Since, query.Until, query.Lines = l.app.Name, "runtime", l.since, l.until, 2000
	default:
		query.App, query.Kind, query.Lines = l.app.Name, l.kind, 500
	}
	return query
}

func (l *logView) stop() {
	if l.cancel != nil {
		l.cancel()
		l.cancel = nil
	}
	l.running = false
}

// start reads the logs again with the current settings and drops the old lines.
func (l *logView) start() tea.Cmd {
	l.stop()
	logGen++
	l.gen = logGen
	l.lines, l.offset, l.err = nil, 0, nil
	l.started, l.running = true, true

	ctx, cancel := context.WithCancel(context.Background())
	l.cancel = cancel
	stdout, done := openLogs(ctx, l.client, l.query())
	context.AfterFunc(ctx, func() { stdout.Close() })

	lines := make(chan string, 1024)
	failed := make(chan error, 1)
	go func() {
		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(make([]byte, 64*1024), 1024*1024)
		for scanner.Scan() {
			lines <- scanner.Text()
		}
		err := <-done
		if err != nil {
			err = errors.New(firstLine(err.Error()))
		}
		failed <- err
		close(lines)
	}()
	return readLog(l.gen, lines, failed)
}

// readLog waits for the next lines and hands over all that are ready.
func readLog(gen int, lines <-chan string, failed <-chan error) tea.Cmd {
	return func() tea.Msg {
		line, ok := <-lines
		if !ok {
			return logMsg{gen: gen, done: true, err: <-failed}
		}
		batch := []string{line}
		for len(batch) < logBatch {
			select {
			case line, ok := <-lines:
				if !ok {
					return logMsg{gen: gen, lines: batch, done: true, err: <-failed}
				}
				batch = append(batch, line)
			default:
				return logMsg{gen: gen, lines: batch, next: readLog(gen, lines, failed)}
			}
		}
		return logMsg{gen: gen, lines: batch, next: readLog(gen, lines, failed)}
	}
}

func (l *logView) receive(msg logMsg) tea.Cmd {
	if msg.gen != l.gen {
		return nil
	}
	for _, line := range msg.lines {
		l.lines = append(l.lines, strings.TrimRight(ansi.Strip(line), "\r"))
	}
	if l.offset > 0 {
		l.offset += len(msg.lines)
	}
	if extra := len(l.lines) - maxLogLines; extra > 0 {
		l.lines = l.lines[extra:]
	}
	if l.top {
		l.offset = max(0, len(l.lines)-max(1, l.height-1))
	}
	if msg.done {
		l.running, l.err = false, msg.err
		return nil
	}
	return msg.next
}

func (l *logView) key(msg tea.KeyMsg) tea.Cmd {
	if l.searching {
		switch msg.String() {
		case "esc":
			l.searching = false
			l.search.SetValue("")
			l.search.Blur()
		case "enter":
			l.searching = false
			l.search.Blur()
		default:
			var cmd tea.Cmd
			l.search, cmd = l.search.Update(msg)
			l.offset = 0
			return cmd
		}
		return nil
	}

	page := max(1, l.height-2)
	l.top = false
	switch msg.String() {
	case "/":
		l.searching = true
		return l.search.Focus()
	case "t":
		if l.build != "" || l.release != "" {
			return nil
		}
		l.kind = logKinds[(slices.Index(logKinds, l.kind)+1)%len(logKinds)]
		return l.start()
	case "f":
		l.follow = !l.follow
		return l.start()
	case "T":
		l.labels = !l.labels
		return l.start()
	case "x":
		l.wrap = !l.wrap
	case "up", "k":
		l.offset++
	case "down", "j":
		l.offset--
	case "pgup", "ctrl+u":
		l.offset += page
	case "pgdown", "ctrl+d", " ":
		l.offset -= page
	case "home", "g":
		l.offset = len(l.lines)
	case "end", "G":
		l.offset = 0
	}
	l.offset = max(0, min(l.offset, len(l.matching())-1))
	return nil
}

func (l *logView) matching() []string {
	query := strings.ToLower(strings.TrimSpace(l.search.Value()))
	if query == "" {
		return l.lines
	}
	var out []string
	for _, line := range l.lines {
		if strings.Contains(strings.ToLower(line), query) {
			out = append(out, line)
		}
	}
	return out
}

func logStyle(line string) string {
	lower := strings.ToLower(line)
	switch {
	case strings.Contains(lower, "error") || strings.Contains(lower, "fatal") || strings.Contains(lower, "exception"):
		return sBad.Render(line)
	case strings.Contains(lower, "warn"):
		return sWarn.Render(line)
	}
	return line
}

// view returns exactly height lines.
func (l *logView) view(spinner string) []string {
	source := "type " + strings.ReplaceAll(l.kind, "runtime", "all")
	switch {
	case l.build != "":
		source = "build " + l.build
	case l.release != "":
		source = "release " + l.release + " · " + l.since.Local().Format("15:04") + " until "
		if l.until.IsZero() {
			source += "now"
		} else {
			source += l.until.Local().Format("15:04")
		}
	}
	status := sMuted.Render("stopped")
	switch {
	case l.err != nil:
		status = sBad.Render(firstLine(l.err.Error()))
	case l.running && l.follow:
		status = sGood.Render("● live")
	case l.running:
		status = spinner + sMuted.Render(" loading")
	}
	onOff := func(label string, on bool) string {
		if on {
			return sAccent.Render(label + " on")
		}
		return sMuted.Render(label + " off")
	}
	lines := l.matching()
	left := " " + sTabOn.Render(source) + "  " + status + "  " + onOff("follow", l.follow) + "  " +
		onOff("wrap", l.wrap) + "  " + onOff("tags", l.labels)
	right := sMuted.Render(fmt.Sprintf("%d lines", len(lines)))
	if l.offset > 0 {
		right = sWarn.Render(fmt.Sprintf("↑ %d from the end", l.offset)) + "  " + right
	}
	if l.searching {
		right = l.search.View() + "  " + right
	} else if l.search.Value() != "" {
		right = sAccent.Render("/"+l.search.Value()) + "  " + right
	}
	out := []string{spread(left, right+" ", l.width)}

	rows := max(0, l.height-1)
	end := max(0, len(lines)-l.offset)
	var body []string
	for i := end - 1; i >= 0 && len(body) < rows; i-- {
		if !l.wrap {
			body = append(body, " "+logStyle(ansi.Truncate(lines[i], max(0, l.width-2), "…")))
			continue
		}
		parts := strings.Split(ansi.Hardwrap(lines[i], max(1, l.width-2), true), "\n")
		for j := len(parts) - 1; j >= 0 && len(body) < rows; j-- {
			body = append(body, " "+logStyle(parts[j]))
		}
	}
	switch {
	case len(body) == 0 && l.running:
		body = []string{" " + sMuted.Render("Waiting for log lines…")}
	case len(body) == 0:
		body = []string{" " + sMuted.Render("No log lines.")}
	}
	for i := len(body) - 1; i >= 0; i-- {
		out = append(out, body[i])
	}
	for len(out) < l.height {
		out = append(out, "")
	}
	return out
}
