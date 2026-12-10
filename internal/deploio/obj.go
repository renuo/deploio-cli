package deploio

import (
	"fmt"
	"strconv"
)

// Obj is a resource read from the API, as nested maps.
type Obj = map[string]any

// Dig walks nested maps and returns nil when a key is missing.
func Dig(v any, keys ...string) any {
	for _, k := range keys {
		m, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = m[k]
	}
	return v
}

// Str returns the value at keys as text, or "" when it is missing.
func Str(v any, keys ...string) string {
	switch x := Dig(v, keys...).(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	default:
		return fmt.Sprint(x)
	}
}

func Int(v any, keys ...string) (int, bool) {
	switch x := Dig(v, keys...).(type) {
	case int64:
		return int(x), true
	case float64:
		return int(x), true
	case string:
		n, err := strconv.Atoi(x)
		return n, err == nil
	}
	return 0, false
}

func List(v any, keys ...string) []any {
	l, _ := Dig(v, keys...).([]any)
	return l
}

func Map(v any, keys ...string) Obj {
	m, _ := Dig(v, keys...).(map[string]any)
	return m
}

func Strings(v any, keys ...string) []string {
	var out []string
	for _, item := range List(v, keys...) {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// Condition returns the status ("True", "False", ...) of a status condition.
func Condition(o Obj, kind string) string {
	for _, c := range List(o, "status", "conditions") {
		if Str(c, "type") == kind {
			return Str(c, "status")
		}
	}
	return ""
}

// First returns the first non-empty value.
func First(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
