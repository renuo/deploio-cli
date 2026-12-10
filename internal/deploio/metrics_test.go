package deploio_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/renuo/deploio-cli/internal/deploio/deploiotest"
)

func TestAppMetrics(t *testing.T) {
	var path string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		path = r.URL.Path
		query := r.URL.Query().Get("query")
		if !strings.Contains(query, `app="main"`) {
			t.Errorf("query is not about the app: %s", query)
		}
		result := ""
		switch {
		case strings.Contains(query, "worker_job_memory"):
			result = `{"metric":{"worker_job":"sidekiq"},"values":[[1000,"200"],[1030,"NaN"],[1060,"210"]]}`
		case strings.Contains(query, "restarts_total"):
			result = `{"metric":{},"values":[[1060,"3"]]}`
		case strings.Contains(query, "application_memory_usage"), strings.Contains(query, "application_cpu"):
			result = `{"metric":{},"values":[[1000,"300"],[1030,"320"]]}`
		}
		fmt.Fprintf(w, `{"status":"success","data":{"resultType":"matrix","result":[%s]}}`, result)
	}))
	defer server.Close()

	client := deploiotest.New(t, deploiotest.Setup{})
	client.MetricsURL = server.URL
	metrics, err := client.AppMetrics(context.Background(), "acme-shop", "main", time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	want := "/select/organization/" + deploiotest.Org + "/project/acme-shop/prometheus/api/v1/query_range"
	if path != want {
		t.Errorf("asked %s, want %s", path, want)
	}
	if len(metrics.Memory) != 1 || metrics.Memory[0].Name != "max" || metrics.Memory[0].Points[1].Value != 320 {
		t.Errorf("memory with one replica should be one line: %+v", metrics.Memory)
	}
	workers := metrics.WorkerMemory
	if len(workers) != 1 || workers[0].Name != "sidekiq" || len(workers[0].Points) != 2 {
		t.Errorf("worker memory: %+v", workers)
	}
	if metrics.Restarts != 3 || len(metrics.Requests) != 0 {
		t.Errorf("restarts %v, requests %+v", metrics.Restarts, metrics.Requests)
	}
}

func TestAppMetricsFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
	}))
	defer server.Close()

	client := deploiotest.New(t, deploiotest.Setup{})
	client.MetricsURL = server.URL
	if _, err := client.AppMetrics(context.Background(), "acme-shop", "main", time.Hour); err == nil ||
		!strings.Contains(err.Error(), "401") {
		t.Errorf("error %v, want the 401", err)
	}
}
