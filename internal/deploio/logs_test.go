package deploio

import (
	"strings"
	"testing"
)

func TestLogSelectors(t *testing.T) {
	cases := []struct {
		query LogQuery
		want  []string
	}{
		{
			LogQuery{Project: "acme-shop", App: "main", Kind: "app"},
			[]string{`namespace="acme-shop"`, `app="main"`, `build=""`, `worker_job=""`},
		},
		{
			LogQuery{Project: "acme-shop", App: "main", Kind: "worker_job"},
			[]string{`app="main"`, `worker_job!=""`},
		},
		{
			LogQuery{Project: "acme-shop", Builds: true, Build: "main-build-1"},
			[]string{`build="main-build-1"`},
		},
	}
	for _, c := range cases {
		got, _ := c.query.selector()
		for _, matcher := range c.want {
			if !strings.Contains(got, matcher) {
				t.Errorf("%+v gave %s, which misses %s", c.query, got, matcher)
			}
		}
	}
}
