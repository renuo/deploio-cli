package tui

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/renuo/deploio-cli/internal/deploio"
	"github.com/renuo/deploio-cli/internal/prices"
)

type (
	orgsMsg struct {
		orgs []deploio.Org
		err  error
	}
	appsMsg struct {
		apps   []deploio.AppSummary
		cached bool
		err    error
	}
	pricesMsg struct{ list *prices.List }
	// connectionsMsg holds the apps that use each service, by service key.
	connectionsMsg struct{ apps map[string][]string }
	servicesMsg    struct{ services []deploio.Obj }
	// projectsMsg holds the projects by name.
	projectsMsg struct {
		projects map[string]deploio.Obj
		err      error
	}
	usageTickMsg struct{ key string }
	pageTickMsg  struct{ key string }
	metricsMsg   struct {
		key     string
		window  time.Duration
		metrics *deploio.Metrics
		err     error
	}
	usageMsg struct {
		key      string
		replicas []replica
		err      error
	}
	detailMsg struct {
		key string
		app deploio.Obj
		err error
	}
	buildsMsg struct {
		key    string
		builds []deploio.Obj
		err    error
	}
	releasesMsg struct {
		key      string
		releases []deploio.Obj
		err      error
	}
	// loginMsg holds the basic auth user and password of an app.
	loginMsg struct {
		app      string
		user     string
		password string
		err      error
	}
	// actionMsg reports the end of something the user started.
	actionMsg struct {
		key  string
		text string
		err  error
	}
	refreshMsg      struct{}
	orgSwitchedMsg  struct{ err error }
	toastExpiredMsg struct{ id int }
)

type replica = deploio.Replica

// usage is the latest reading of what the replicas of an app use.
type usage struct {
	replicas []replica
	fetched  time.Time
	loading  bool
	err      error
}

func loadOrgs(client *deploio.Client) tea.Cmd {
	return func() tea.Msg {
		orgs, err := client.GetOrgs()
		return orgsMsg{orgs, err}
	}
}

// loadApps reads the app list. With allowCache the list saved by an earlier
// run is returned at once, so the screen is not empty while the API answers.
func loadApps(client *deploio.Client, allowCache bool) tea.Cmd {
	return func() tea.Msg {
		if allowCache {
			apps, cached, err := client.AppSummaries(7 * 24 * time.Hour)
			return appsMsg{apps, cached, err}
		}
		raw, err := client.RefreshApps()
		return appsMsg{deploio.Summaries(raw), false, err}
	}
}

func loadPrices(client *deploio.Client) tea.Cmd {
	return func() tea.Msg { return pricesMsg{prices.Fetch(client.Cache)} }
}

func switchOrg(client *deploio.Client, name string) tea.Cmd {
	return func() tea.Msg { return orgSwitchedMsg{client.SetOrg(name)} }
}

func loadUsage(client *deploio.Client, app deploio.AppSummary) tea.Cmd {
	return func() tea.Msg {
		replicas, err := client.AppStats(app.Namespace, app.Name)
		return usageMsg{appKey(app), replicas, err}
	}
}

func loadMetrics(client *deploio.Client, app deploio.AppSummary, window time.Duration) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		metrics, err := client.AppMetrics(ctx, app.Namespace, app.Name, window)
		return metricsMsg{appKey(app), window, metrics, err}
	}
}

func loadDetail(client *deploio.Client, app deploio.AppSummary) tea.Cmd {
	return func() tea.Msg {
		detail, err := client.GetApp(app.Namespace, app.Name)
		return detailMsg{appKey(app), detail, err}
	}
}

func loadAppBuilds(client *deploio.Client, app deploio.AppSummary) tea.Cmd {
	return func() tea.Msg {
		builds, err := client.GetBuilds(app.Namespace, app.Name)
		return buildsMsg{appKey(app), builds, err}
	}
}

func loadReleases(client *deploio.Client, app deploio.AppSummary) tea.Cmd {
	return func() tea.Msg {
		releases, err := client.GetReleases(app.Namespace, app.Name)
		return releasesMsg{appKey(app), releases, err}
	}
}

// updateApp changes an app and reports back with done as the text.
func updateApp(client *deploio.Client, app deploio.AppSummary, done string, change deploio.AppChange) tea.Cmd {
	return func() tea.Msg {
		return actionMsg{key: appKey(app), text: done, err: client.UpdateApp(app.Namespace, app.Name, change)}
	}
}

func loadLogin(client *deploio.Client, app deploio.AppSummary, label string) tea.Cmd {
	return func() tea.Msg {
		user, password, err := client.BasicAuth(app.Namespace, app.Name)
		return loginMsg{label, user, password, err}
	}
}

func muted(string) lipgloss.Style { return sMuted }

func loadProjects(client *deploio.Client) tea.Cmd {
	return func() tea.Msg {
		projects, err := client.GetProjects("")
		byName := make(map[string]deploio.Obj, len(projects))
		for _, project := range projects {
			byName[deploio.Str(project, "metadata", "name")] = project
		}
		return projectsMsg{byName, err}
	}
}

func loadServices(client *deploio.Client) tea.Cmd {
	return func() tea.Msg { return servicesMsg{client.GetAllServices("")} }
}

// loadConnections finds the apps that use each service: the ones with the URL
// of the service in their env vars. A URL takes a few API calls.
func loadConnections(client *deploio.Client, services []deploio.Obj) tea.Cmd {
	return func() tea.Msg {
		urls := make([]string, len(services))
		var wg sync.WaitGroup
		slots := make(chan struct{}, 8)
		for i, service := range services {
			wg.Add(1)
			go func() {
				defer wg.Done()
				slots <- struct{}{}
				defer func() { <-slots }()
				urls[i] = client.GetServiceConnectionString(deploio.Str(service, "_type"),
					deploio.Str(service, "metadata", "name"), deploio.Str(service, "metadata", "namespace"))
			}()
		}
		wg.Wait()

		apps, _ := client.GetAllApps()
		appsIn, servicesIn := map[string][]deploio.Obj{}, map[string][]int{}
		for _, app := range apps {
			namespace := deploio.Str(app, "metadata", "namespace")
			appsIn[namespace] = append(appsIn[namespace], app)
		}
		for i, service := range services {
			namespace := deploio.Str(service, "metadata", "namespace")
			servicesIn[namespace] = append(servicesIn[namespace], i)
		}
		connected := map[string][]string{}
		for namespace, positions := range servicesIn {
			projectURLs := make([]string, len(positions))
			for j, i := range positions {
				projectURLs[j] = urls[i]
			}
			for j, names := range deploio.ConnectedApps(appsIn[namespace], projectURLs) {
				if len(names) > 0 {
					connected[serviceKey(services[positions[j]])] = names
				}
			}
		}
		return connectionsMsg{connected}
	}
}

func serviceLabel(kind string) string {
	switch kind {
	case "keyvaluestore":
		return "key-value store"
	case "cloudvm":
		return "cloud VM"
	case "postgres":
		return "postgres"
	case "postgresdatabases":
		return "postgres (shared)"
	case "mysql":
		return "mysql"
	case "mysqldatabases":
		return "mysql (shared)"
	}
	return kind
}

func readyWord(status string) string {
	switch status {
	case "True":
		return "ready"
	case "False":
		return "not ready"
	}
	return "-"
}

// appState is the word shown for an app, like in the web cockpit.
func appState(app deploio.AppSummary) string {
	switch {
	case app.Paused:
		return "paused"
	case app.Ready:
		return "available"
	}
	return "not ready"
}

func money(amount float64) string {
	if amount <= 0 {
		return "-"
	}
	return "CHF " + prices.Number(amount)
}

func shortRevision(revision string) string {
	if len(revision) == 40 && !strings.ContainsAny(revision, "/-_.") {
		return revision[:8]
	}
	return revision
}

func ago(timestamp string) string {
	t, err := time.Parse(time.RFC3339, timestamp)
	if err != nil {
		return timestamp
	}
	return since(t) + " ago"
}

func since(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", max(0, int(d.Seconds())))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}

func repoName(url string) string {
	url = strings.TrimSuffix(url, ".git")
	if i := strings.LastIndex(url, ":"); i >= 0 && !strings.Contains(url, "://") {
		return url[i+1:]
	}
	if parts := strings.Split(url, "/"); len(parts) >= 2 {
		return strings.Join(parts[len(parts)-2:], "/")
	}
	return url
}
