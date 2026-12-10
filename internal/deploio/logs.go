package deploio

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/grafana/loki/v3/pkg/logcli/output"
	"github.com/grafana/loki/v3/pkg/loghttp"
	"github.com/grafana/loki/v3/pkg/logproto"
	apps "github.com/ninech/apis/apps/v1alpha1"

	"github.com/renuo/deploio-cli/internal/nctl/api/log"
)

// Deploio keeps logs for 30 days.
const logRetention = 30 * 24 * time.Hour

// LogQuery selects log lines of an app or of builds.
type LogQuery struct {
	Project string
	App     string
	// Builds selects build logs: of Build when set, or else of all builds of App.
	Builds bool
	Build  string
	// Kind narrows app logs to "app", "build", "worker_job", "deploy_job",
	// "scheduled_job", "event" or "runtime" (all but builds). Empty means all.
	Kind string
	// Since and Until limit the lines to a time window. With Since the
	// oldest lines come first.
	Since, Until time.Time
	Follow       bool
	Lines        int
	NoLabels     bool
	// Format turns a line into text. Without it lines are plain text.
	Format func(LogLine) string
}

// LogLine is one line of a log. Source is the replica, job or build that
// wrote it.
type LogLine struct {
	Time   time.Time
	Source string
	Text   string
}

func (l LogLine) String() string {
	text := l.Time.Format("2006-01-02 15:04:05")
	if l.Source != "" {
		text += "  " + l.Source
	}
	return text + "  " + l.Text
}

// lineOutput prints lines for the log client of nctl.
type lineOutput struct {
	out     io.Writer
	format  func(LogLine) string
	sources []string
	count   *int
}

func (o *lineOutput) FormatAndPrintln(ts time.Time, labels loghttp.LabelSet, _ int, text string) {
	*o.count++
	line := LogLine{Time: ts.Local(), Text: strings.TrimRight(text, "\r\n")}
	for _, key := range o.sources {
		if value := labels[key]; value != "" {
			line.Source = value
			break
		}
	}
	fmt.Fprintln(o.out, o.format(line))
}

func (o *lineOutput) WithWriter(w io.Writer) output.LogOutput {
	copied := *o
	copied.out = w
	return &copied
}

// ErrNoLogs means the query found no lines.
var ErrNoLogs = errors.New("no logs found in the last 30 days")

// selector returns the log query and the labels that name the source of a
// line, most specific first.
func (q LogQuery) selector() (string, []string) {
	if q.Builds {
		if q.Build != "" {
			return log.BuildQuery(q.Build, q.Project), []string{apps.LogLabelBuild}
		}
		return log.BuildsOfAppQuery(q.App, q.Project), []string{apps.LogLabelBuild}
	}
	matchers := append(kindMatchers(q.Kind), log.InProject(q.Project), log.Equal(apps.LogLabelApplication, q.App))
	return log.Selector(matchers...), []string{
		apps.LogLabelReplica, apps.LogLabelWorkerJob, apps.LogLabelDeployJob, apps.LogLabelScheduledJob,
		apps.LogLabelBuild, apps.LogLabelSource,
	}
}

func kindMatchers(kind string) []log.Matcher {
	switch kind {
	case "app":
		return []log.Matcher{
			log.Equal(apps.LogLabelDeployJob, ""),
			log.Equal(apps.LogLabelWorkerJob, ""),
			log.Equal(apps.LogLabelScheduledJob, ""),
			log.Equal(apps.LogLabelBuild, ""),
		}
	case "build":
		return []log.Matcher{log.NotEqual(apps.LogLabelBuild, "")}
	case "runtime":
		return []log.Matcher{log.Equal(apps.LogLabelBuild, "")}
	case "deploy_job":
		return []log.Matcher{log.NotEqual(apps.LogLabelDeployJob, "")}
	case "worker_job":
		return []log.Matcher{log.NotEqual(apps.LogLabelWorkerJob, "")}
	case "scheduled_job":
		return []log.Matcher{log.NotEqual(apps.LogLabelScheduledJob, "")}
	case "event":
		return []log.Matcher{log.Equal(apps.LogLabelSource, apps.LogSourceEvent)}
	}
	return nil
}

// WriteLogs writes log lines to out. With Follow it keeps writing until ctx
// is cancelled.
func (c *Client) WriteLogs(ctx context.Context, out io.Writer, query LogQuery) error {
	client, err := c.in(query.Project)
	if err != nil {
		return err
	}
	logs, err := log.NewClient(logsAddress(), client.Token, query.Project, false)
	if err != nil {
		return failed(err)
	}
	selector, sources := query.selector()
	if query.NoLabels {
		sources = nil
	}
	format := query.Format
	if format == nil {
		format = LogLine.String
	}
	var count int
	output := &lineOutput{out: out, format: format, sources: sources, count: &count}
	now := time.Now()
	request := log.Query{
		QueryString: selector,
		Limit:       query.Lines,
		Start:       now.Add(-logRetention),
		End:         now,
		Direction:   logproto.BACKWARD,
		Quiet:       true,
	}
	if !query.Since.IsZero() {
		request.Start, request.Direction = query.Since, logproto.FORWARD
	}
	if !query.Until.IsZero() {
		request.End = query.Until
	}
	if err := logs.QueryRange(ctx, output, request); err != nil {
		return failed(err)
	}
	if query.Follow && query.Until.IsZero() {
		request.Start = now
		err := logs.TailQuery(ctx, 0, output, request)
		if ctx.Err() != nil {
			return nil
		}
		return failed(err)
	}
	if count == 0 {
		return ErrNoLogs
	}
	return nil
}

// StreamLogs returns log lines as they arrive. Cancel ctx to stop; the
// channel then gets the error, or nil.
func (c *Client) StreamLogs(ctx context.Context, query LogQuery) (io.ReadCloser, <-chan error) {
	reader, writer := io.Pipe()
	done := make(chan error, 1)
	go func() {
		err := c.WriteLogs(ctx, writer, query)
		if ctx.Err() != nil || errors.Is(err, ErrNoLogs) {
			err = nil
		}
		writer.Close()
		done <- err
	}()
	return reader, done
}

func logsAddress() string {
	if address := os.Getenv("NCTL_LOG_ADDR"); address != "" {
		return address
	}
	return logsURL
}
