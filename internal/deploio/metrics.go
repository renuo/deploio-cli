package deploio

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"sync"
	"time"
)

const metricsURL = "https://metrics.nineapis.ch"

// Point is the value of a metric at one time.
type Point struct {
	Time  time.Time
	Value float64
}

// Series is one line of a chart.
type Series struct {
	Name   string
	Points []Point
}

// Metrics is what an app used and served between From and To.
type Metrics struct {
	From, To time.Time
	// Memory is in MiB, CPU in percent of the limit. Both have the lines
	// "max" and "avg" over all replicas, Memory also "limit".
	Memory, CPU []Series
	// Requests are per minute, one line per status class ("2xx" to "5xx").
	Requests []Series
	// ResponseTime is the average in milliseconds.
	ResponseTime []Series
	// WorkerMemory and WorkerCPU have one line per worker job.
	WorkerMemory, WorkerCPU []Series
	Restarts                float64
}

// metricPoints is how many values a line has at most.
const metricPoints = 120

// AppMetrics reads the metrics of the app for the time window that ends now.
func (c *Client) AppMetrics(ctx context.Context, project, app string, window time.Duration) (*Metrics, error) {
	client, err := c.in(project)
	if err != nil {
		return nil, err
	}
	now := time.Now().Truncate(time.Second)
	q := metricsQuery{
		base: fmt.Sprintf("%s/select/organization/%s/project/%s/prometheus/api/v1/query_range",
			cmp.Or(c.MetricsURL, metricsURL), url.PathEscape(c.CurrentOrg()), url.PathEscape(project)),
		token: client.Token(ctx),
		from:  now.Add(-window), to: now,
		step: max(30*time.Second, (window / metricPoints).Truncate(time.Second)),
	}
	// Rates need a few readings: the metrics are read about every 30 seconds.
	over := fmt.Sprintf("[%ds]", int(max(q.step, 2*time.Minute).Seconds()))
	of := fmt.Sprintf("{app=%q}", app)
	const mib = "1048576"
	cpu := func(metric, by string) string {
		return fmt.Sprintf("100 * sum by (%[2]s) (rate(%[1]s_cpu_usage_seconds%[3]s%[4]s))"+
			" / sum by (%[2]s) (%[1]s_cpu_limit_cores%[3]s)", metric, by, of, over)
	}

	metrics := &Metrics{From: q.from, To: q.to}
	queries := []struct {
		into  *[]Series
		name  string
		query string
	}{
		{&metrics.Memory, "max", "max(max_over_time(application_memory_usage_bytes" + of + over + ")) / " + mib},
		{&metrics.Memory, "avg", "avg(avg_over_time(application_memory_usage_bytes" + of + over + ")) / " + mib},
		{&metrics.Memory, "limit", "max(application_memory_limit_bytes" + of + ") / " + mib},
		{&metrics.CPU, "max", "max(" + cpu("application", "replica") + ")"},
		{&metrics.CPU, "avg", "avg(" + cpu("application", "replica") + ")"},
		{&metrics.Requests, "2xx", "60 * sum(rate(application_http_requests_2xx" + of + over + "))"},
		{&metrics.Requests, "3xx", "60 * sum(rate(application_http_requests_3xx" + of + over + "))"},
		{&metrics.Requests, "4xx", "60 * sum(rate(application_http_requests_4xx" + of + over + "))"},
		{&metrics.Requests, "5xx", "60 * sum(rate(application_http_requests_5xx" + of + over + "))"},
		{&metrics.ResponseTime, "avg", "1000 * avg(application_http_response_duration_avg" + of + ")"},
		{&metrics.WorkerMemory, "",
			"max by (worker_job) (max_over_time(worker_job_memory_usage_bytes" + of + over + ")) / " + mib},
		{&metrics.WorkerCPU, "", "max by (worker_job) (" + cpu("worker_job", "worker_job, replica") + ")"},
	}
	restarts := fmt.Sprintf("sum(increase(application_restarts_total%s[%ds]))"+
		" or sum(increase(worker_job_restarts_total%[1]s[%[2]ds]))", of, int(window.Seconds()))

	results := make([][]Series, len(queries)+1)
	errs := make([]error, len(queries)+1)
	var wait sync.WaitGroup
	for i, query := range queries {
		wait.Go(func() { results[i], errs[i] = q.run(ctx, query.query, "worker_job") })
	}
	wait.Go(func() {
		last := q
		last.from, last.step = q.to, time.Second
		results[len(queries)], errs[len(queries)] = last.run(ctx, restarts, "")
	})
	wait.Wait()

	for i, err := range errs {
		if err != nil {
			return nil, failed(err)
		}
		if i == len(queries) {
			for _, series := range results[i] {
				for _, point := range series.Points {
					metrics.Restarts += point.Value
				}
			}
			continue
		}
		for _, series := range results[i] {
			if queries[i].name != "" {
				series.Name = queries[i].name
			}
			*queries[i].into = append(*queries[i].into, series)
		}
	}
	metrics.Memory = withoutSameAverage(metrics.Memory)
	metrics.CPU = withoutSameAverage(metrics.CPU)
	return metrics, nil
}

// withoutSameAverage drops "avg" when it equals "max", as it does with one
// replica: two lines on top of each other say nothing.
func withoutSameAverage(series []Series) []Series {
	var top, average *Series
	for i := range series {
		switch series[i].Name {
		case "max":
			top = &series[i]
		case "avg":
			average = &series[i]
		}
	}
	if top == nil || average == nil || !slices.Equal(top.Points, average.Points) {
		return series
	}
	return slices.DeleteFunc(series, func(s Series) bool { return s.Name == "avg" })
}

type metricsQuery struct {
	base, token string
	from, to    time.Time
	step        time.Duration
}

// run returns one series per result, named by label.
func (q metricsQuery) run(ctx context.Context, query, label string) ([]Series, error) {
	params := url.Values{
		"query": {query},
		"start": {strconv.FormatInt(q.from.Unix(), 10)},
		"end":   {strconv.FormatInt(q.to.Unix(), 10)},
		"step":  {strconv.Itoa(int(q.step.Seconds()))},
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, q.base+"?"+params.Encode(), nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Authorization", "Bearer "+q.token)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		text, _ := io.ReadAll(io.LimitReader(response.Body, 300))
		return nil, fmt.Errorf("could not read metrics: %s %s", response.Status, text)
	}
	var body struct {
		Data struct {
			Result []struct {
				Metric map[string]string `json:"metric"`
				Values [][2]any          `json:"values"`
			} `json:"result"`
		} `json:"data"`
	}
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		return nil, fmt.Errorf("could not read metrics: %w", err)
	}
	series := make([]Series, 0, len(body.Data.Result))
	for _, result := range body.Data.Result {
		points := make([]Point, 0, len(result.Values))
		for _, pair := range result.Values {
			seconds, _ := pair[0].(float64)
			text, _ := pair[1].(string)
			value, err := strconv.ParseFloat(text, 64)
			if err != nil || math.IsNaN(value) {
				continue
			}
			points = append(points, Point{time.Unix(int64(seconds), 0), value})
		}
		series = append(series, Series{Name: result.Metric[label], Points: points})
	}
	slices.SortFunc(series, func(a, b Series) int { return cmp.Compare(a.Name, b.Name) })
	return series, nil
}
