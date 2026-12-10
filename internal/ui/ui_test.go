package ui

import (
	"bytes"
	"testing"
)

func capture(t *testing.T, fn func()) string {
	t.Helper()
	var buf bytes.Buffer
	oldOut, oldColor := Out, Color
	Out, Color = &buf, false
	defer func() { Out, Color = oldOut, oldColor }()
	fn()
	return buf.String()
}

func TestTable(t *testing.T) {
	got := capture(t, func() {
		Table([][]string{{"shop-main", "mini", "CHF 16"}, {"blog", "micro", "CHF 8"}}, []string{"APP", "SIZE", "PRICE"})
	})
	want := "" +
		"APP         SIZE     PRICE\n" +
		"──────────────────────────\n" +
		"shop-main   mini    CHF 16\n" +
		"blog        micro    CHF 8\n"
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestGroupedTableSeparatesGroups(t *testing.T) {
	got := capture(t, func() {
		GroupedTable([][][]string{{{"a", "1"}}, {{"b", "2"}}}, []string{"NAME", "N"})
	})
	want := "NAME   N\n────────\na      1\n\nb      2\n"
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestFieldsAlignValues(t *testing.T) {
	got := capture(t, func() { Table([][]string{{"Name", "shop"}, {"Project", "acme"}}, nil) })
	if want := "  Name     shop\n  Project  acme\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestStatusIsPlainWithoutColor(t *testing.T) {
	Color = false
	if got := Status("available"); got != "available" {
		t.Errorf("got %q", got)
	}
}

func TestEmptyTablePrintsNothing(t *testing.T) {
	if got := capture(t, func() { Table(nil, []string{"APP"}) }); got != "" {
		t.Errorf("got %q", got)
	}
}

func TestLinkIsPlainWithoutColor(t *testing.T) {
	Color = false
	if got := Link("example.com", ""); got != "example.com" {
		t.Errorf("got %q", got)
	}
	Color = true
	defer func() { Color = false }()
	if got := Link("example.com", ""); got != "\x1b]8;;https://example.com\x1b\\example.com\x1b]8;;\x1b\\" {
		t.Errorf("got %q", got)
	}
}

func TestTruncate(t *testing.T) {
	if got := Truncate("abcdefghij", 8); got != "abcde..." {
		t.Errorf("got %q", got)
	}
	if got := Truncate("short", 8); got != "short" {
		t.Errorf("got %q", got)
	}
}
