package deploio

import (
	"reflect"
	"testing"
)

func TestConnectedApps(t *testing.T) {
	app := func(name, value string) Obj {
		return Obj{
			"metadata": map[string]any{"name": name},
			"spec": map[string]any{"forProvider": map[string]any{"config": map[string]any{
				"env": []any{map[string]any{"name": "DATABASE_URL", "value": value}},
			}}},
		}
	}
	apps := []Obj{
		app("main", "postgres://main_1:pw@shared.example.com/main_1"),
		app("develop", "postgres://develop_2:pw@shared.example.com:5432/develop_2?pool=5"),
		app("worker", "rediss://:pw@cache.example.com:6379/1"),
	}
	got := ConnectedApps(apps, []string{
		"postgresql://main_1:pw@shared.example.com:5432/main_1?sslmode=require",
		"postgresql://develop_2:pw@shared.example.com:5432/develop_2?sslmode=require",
		"rediss://:pw@cache.example.com:6379",
		"",
	})
	want := [][]string{{"main"}, {"develop"}, {"worker"}, nil}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("connected = %v, want %v", got, want)
	}
}
