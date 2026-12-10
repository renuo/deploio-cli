// Package resolve turns the names users type ("project-app") into the
// project and resource names the API needs.
package resolve

import (
	"fmt"
	"sort"
	"strings"
)

type Ref struct {
	Project string
	Name    string
}

func (r Ref) FullName() string { return r.Project + "-" + r.Name }

// Item is anything that lives in a project: an app or a database.
type Item struct {
	Namespace string
	Name      string
}

// ProjectFromNamespace strips the organization prefix from a project name.
func ProjectFromNamespace(org, namespace string) string {
	if org != "" && strings.HasPrefix(namespace, org+"-") {
		return strings.TrimPrefix(namespace, org+"-")
	}
	return namespace
}

// ShortName is the "<project>-<name>" form shown to users and offered by
// shell completion.
func ShortName(org, namespace, name string) string {
	return ProjectFromNamespace(org, namespace) + "-" + name
}

// Index maps both the full ("org-project-name") and short ("project-name")
// names to their resource.
type Index map[string]Ref

func NewIndex(org string, items []Item) Index {
	index := Index{}
	for _, item := range items {
		ref := Ref{Project: item.Namespace, Name: item.Name}
		index[ref.FullName()] = ref
	}
	for _, item := range items {
		short := ShortName(org, item.Namespace, item.Name)
		if _, taken := index[short]; !taken {
			index[short] = Ref{Project: item.Namespace, Name: item.Name}
		}
	}
	return index
}

// NotFoundError carries a ready-to-print message with suggestions.
type NotFoundError struct{ Msg string }

func (e *NotFoundError) Error() string { return e.Msg }

// Lookup finds input. label is "App" or "Database" and hint is the command
// that lists what is available.
func (index Index) Lookup(input, label, hint string) (Ref, error) {
	if ref, ok := index[input]; ok {
		return ref, nil
	}
	names := make([]string, 0, len(index))
	for name := range index {
		names = append(names, name)
	}
	msg := fmt.Sprintf("%s not found: '%s'", label, input)
	if suggestions := Suggest(input, names); len(suggestions) > 0 {
		msg += "\n\nDid you mean?"
		for _, s := range suggestions {
			msg += "\n  " + s
		}
	}
	msg += "\n\n" + hint
	return Ref{}, &NotFoundError{msg}
}

// Suggest returns up to three names that are close to input.
func Suggest(input string, names []string) []string {
	type candidate struct {
		name     string
		distance int
	}
	limit := len(input)/3 + 1
	var found []candidate
	for _, name := range names {
		d := distance(strings.ToLower(input), strings.ToLower(name))
		if d <= limit || strings.Contains(name, input) {
			found = append(found, candidate{name, d})
		}
	}
	sort.Slice(found, func(i, j int) bool {
		if found[i].distance != found[j].distance {
			return found[i].distance < found[j].distance
		}
		return found[i].name < found[j].name
	})
	var out []string
	for i := 0; i < len(found) && i < 3; i++ {
		out = append(out, found[i].name)
	}
	return out
}

func distance(a, b string) int {
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(b)]
}

// NormalizeGitURL makes HTTPS and SSH GitHub URLs comparable.
func NormalizeGitURL(url string) string {
	url = strings.TrimSpace(url)
	url = strings.TrimSuffix(url, ".git")
	if strings.HasPrefix(url, "https://github.com/") {
		url = "git@github.com:" + strings.TrimPrefix(url, "https://github.com/")
	}
	return strings.ToLower(url)
}
