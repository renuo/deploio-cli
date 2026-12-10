package resolve

import (
	"strings"
	"testing"
)

var items = []Item{
	{Namespace: "acme-shop", Name: "main"},
	{Namespace: "acme-shop", Name: "develop"},
	{Namespace: "acme", Name: "landing"},
}

func TestLookupByShortAndFullName(t *testing.T) {
	index := NewIndex("acme", items)
	for input, want := range map[string]Ref{
		"shop-main":      {Project: "acme-shop", Name: "main"},
		"acme-shop-main": {Project: "acme-shop", Name: "main"},
		"acme-landing":   {Project: "acme", Name: "landing"},
	} {
		got, err := index.Lookup(input, "App", "hint")
		if err != nil || got != want {
			t.Errorf("Lookup(%q) = %v, %v; want %v", input, got, err, want)
		}
	}
}

func TestLookupSuggestsCloseNames(t *testing.T) {
	_, err := NewIndex("acme", items).Lookup("shop-mian", "App", "Run 'deploio apps' to see available apps.")
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, want := range []string{"App not found: 'shop-mian'", "Did you mean?", "  shop-main", "Run 'deploio apps'"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error does not contain %q:\n%s", want, err)
		}
	}
}

func TestShortNameKeepsForeignNamespaces(t *testing.T) {
	if got := ShortName("acme", "acme-shop", "main"); got != "shop-main" {
		t.Errorf("got %q", got)
	}
	if got := ShortName("acme", "other-shop", "main"); got != "other-shop-main" {
		t.Errorf("got %q", got)
	}
	if got := ShortName("", "acme-shop", "main"); got != "acme-shop-main" {
		t.Errorf("got %q", got)
	}
}

func TestGitURLsAreComparable(t *testing.T) {
	a := NormalizeGitURL("https://github.com/Acme/Shop.git")
	b := NormalizeGitURL("git@github.com:acme/shop\n")
	if a != b {
		t.Errorf("%q != %q", a, b)
	}
}
