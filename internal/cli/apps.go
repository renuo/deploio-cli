package cli

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/renuo/deploio-cli/internal/deploio"
	"github.com/renuo/deploio-cli/internal/prices"
	"github.com/renuo/deploio-cli/internal/resolve"
	"github.com/renuo/deploio-cli/internal/ui"
)

func newApps(e *env) *cobra.Command {
	var project string
	var chf bool

	list := &cobra.Command{
		Use:   "list",
		Short: "List apps (all or filtered by project)",
		Args:  cobra.NoArgs,
		RunE:  func(*cobra.Command, []string) error { return e.listApps(project, chf) },
	}
	cmd := group("apps", "Apps management commands", list, func(c *cobra.Command) {
		c.Flags().StringVarP(&project, "project", "p", "", "Filter by project name")
		c.Flags().BoolVar(&chf, "chf", false, "Show estimated price (CHF) for each app")
		_ = c.RegisterFlagCompletionFunc("project", completeProjects)
	})
	cmd.PersistentFlags().BoolVar(&e.json, "json", false, "Output as JSON")
	cmd.AddCommand(&cobra.Command{
		Use:   "info",
		Short: "Show app details",
		Args:  cobra.NoArgs,
		RunE:  func(*cobra.Command, []string) error { return e.appInfo() },
	}, &cobra.Command{
		Use:       "basic-auth [enable|disable]",
		Short:     "Show the basic auth user and password of an app, or turn basic auth on or off",
		Args:      cobra.MatchAll(cobra.MaximumNArgs(1), cobra.OnlyValidArgs),
		ValidArgs: []string{"enable", "disable"},
		RunE: func(_ *cobra.Command, args []string) error {
			if len(args) == 0 {
				return e.showBasicAuth()
			}
			return e.setBasicAuth(args[0] == "enable")
		},
	})
	return cmd
}

func (e *env) listApps(project string, chf bool) error {
	if err := e.setup(); err != nil {
		return err
	}
	apps, err := load("Loading apps", func() ([]deploio.Obj, error) {
		if project != "" {
			return e.client.GetAppsByProject(e.resolveProject(project))
		}
		return e.client.GetAllApps()
	})
	if err != nil {
		return err
	}
	if e.json {
		return printJSONList(apps)
	}
	if len(apps) == 0 {
		if project != "" {
			ui.Warning("No apps found in project " + project)
		} else {
			ui.Warning("No apps found")
		}
		return nil
	}

	org := e.client.CurrentOrg()
	var list *prices.List
	if chf {
		list = prices.Fetch(e.client.Cache)
	}

	rows := make([][]string, len(apps))
	counts := map[string]int{}
	var total float64
	for i, app := range apps {
		namespace := deploio.Str(app, "metadata", "namespace")
		state := appState(deploio.Summarize(app))
		counts[state]++
		rows[i] = []string{
			resolve.ShortName(org, namespace, deploio.Str(app, "metadata", "name")),
			ui.Dim(resolve.ProjectFromNamespace(org, namespace)),
			ui.Status(state),
			fmt.Sprintf("%s ×%d", deploio.AppSize(app), deploio.AppReplicas(app)),
			ui.Dim(shortRevision(deploio.Str(app, "spec", "forProvider", "git", "revision"))),
		}
		if chf {
			price, known := list.ForApp(app)
			total += price
			rows[i] = append(rows[i], prices.Format(price, known))
		}
	}

	headers := []string{"APP", "PROJECT", "STATUS", "SIZE", "REVISION"}
	if chf {
		headers = append(headers, "PRICE")
	}
	ui.Table(rows, headers)

	footer := []string{plural(len(apps), "app")}
	for _, state := range []string{"available", "not ready", "paused"} {
		if counts[state] > 0 {
			footer = append(footer, fmt.Sprintf("%d %s", counts[state], state))
		}
	}
	if chf {
		footer = append(footer, "CHF "+prices.Number(total)+"/mo")
	}
	ui.Footer(footer...)
	return nil
}

func (e *env) appInfo() error {
	if err := e.setup(); err != nil {
		return err
	}
	ref, err := e.resolveApp()
	if err != nil {
		return err
	}
	app, err := load("Loading app", func() (deploio.Obj, error) { return e.client.GetApp(ref.Project, ref.Name) })
	if err != nil {
		return err
	}
	if e.json {
		return printJSON(app)
	}

	forProvider := deploio.Map(app, "spec", "forProvider")
	atProvider := deploio.Map(app, "status", "atProvider")
	dash := func(value string) string { return ui.Presence(value, "-") }

	ui.Title(ref.FullName(), "app")

	ui.Header("General")
	ui.Table([][]string{
		{"Name", dash(deploio.Str(app, "metadata", "name"))},
		{"Project", dash(deploio.Str(app, "metadata", "namespace"))},
		{"Size", deploio.AppSize(app)},
		{"Replicas", strconv.Itoa(deploio.AppReplicas(app))},
		{"Port", ui.Presence(deploio.Str(forProvider, "config", "port"), "8080")},
		{"Basic Auth", basicAuth(deploio.Dig(forProvider, "config", "enableBasicAuth"))},
	}, nil)

	url := "-"
	if u := deploio.AppURL(app); u != "" {
		url = ui.Link(u, "")
	}
	ui.Header("Status")
	ui.Table([][]string{
		{"State", ui.Status(appState(deploio.Summarize(app)))},
		{"Ready", condition(app, "Ready")},
		{"Synced", condition(app, "Synced")},
		{"Default URL", url},
		{"Latest Build", dash(deploio.Str(atProvider, "latestBuild"))},
		{"Latest Release", dash(deploio.Str(atProvider, "latestRelease"))},
	}, nil)
	e.printReplicas(ref)

	if hosts := deploio.Strings(forProvider, "hosts"); len(hosts) > 0 {
		ui.Header("Hosts")
		links := make([]string, len(hosts))
		for i, host := range hosts {
			links[i] = ui.Link(host, "https://"+host)
		}
		ui.List(links)
	}

	ui.Header("Git")
	ui.Table([][]string{
		{"Repository", dash(deploio.Str(forProvider, "git", "url"))},
		{"Revision", dash(deploio.Str(forProvider, "git", "revision"))},
		{"Sub Path", dash(deploio.Str(forProvider, "git", "subPath"))},
	}, nil)

	var build [][]string
	if dockerfile := deploio.Str(forProvider, "dockerfilePath"); dockerfile != "" {
		build = append(build, []string{"Dockerfile", dockerfile})
	}
	for _, variable := range deploio.List(forProvider, "buildEnv") {
		build = append(build, []string{deploio.Str(variable, "name"), ui.Truncate(dash(deploio.Str(variable, "value")), 60)})
	}
	if len(build) > 0 {
		ui.Header("Build")
		ui.Table(build, []string{"SETTING", "VALUE"})
	}
	return nil
}

func (e *env) showBasicAuth() error {
	if err := e.setup(); err != nil {
		return err
	}
	ref, err := e.resolveApp()
	if err != nil {
		return err
	}
	var state any
	var user, password string
	_, err = load("Loading basic auth", func() (struct{}, error) {
		app, err := e.client.GetApp(ref.Project, ref.Name)
		if err != nil {
			return struct{}{}, err
		}
		state = deploio.Dig(app, "spec", "forProvider", "config", "enableBasicAuth")
		user, password, err = e.client.BasicAuth(ref.Project, ref.Name)
		return struct{}{}, err
	})
	if err != nil && !errors.Is(err, deploio.ErrNoBasicAuth) {
		return err
	}
	if e.json {
		return printJSON(map[string]any{"enabled": state == true, "username": user, "password": password})
	}

	ui.Title(ref.FullName(), "basic auth")
	ui.Table([][]string{
		{"Basic Auth", basicAuth(state)},
		{"User", ui.Presence(user, "-")},
		{"Password", ui.Presence(password, "-")},
	}, nil)
	if err != nil {
		ui.Warning("Deploio has not created a user and password for this app")
	}
	return nil
}

func (e *env) setBasicAuth(on bool) error {
	if err := e.setup(); err != nil {
		return err
	}
	ref, err := e.resolveApp()
	if err != nil {
		return err
	}
	verb, done := "disable", "disabled"
	if on {
		verb, done = "enable", "enabled"
	}
	if e.dryRun {
		ui.Info("Dry run: would " + verb + " basic auth for " + ui.Bold(ref.FullName()))
		return nil
	}
	_, err = load("Updating app", func() (struct{}, error) {
		return struct{}{}, e.client.UpdateApp(ref.Project, ref.Name, deploio.AppChange{BasicAuth: &on})
	})
	if err != nil {
		return err
	}
	ui.Success("Basic auth " + done + " for " + ui.Bold(ref.FullName()))
	if on {
		ui.Info("Deploio creates the user and password. Run 'deploio apps basic-auth' to see them.")
	}
	return nil
}

// printReplicas shows what each replica uses right now.
func (e *env) printReplicas(ref resolve.Ref) {
	replicas, err := load("Reading usage", func() ([]deploio.Replica, error) {
		return e.client.AppStats(ref.Project, ref.Name)
	})
	if err != nil || len(replicas) == 0 {
		return
	}
	ui.Header("Replicas")
	for _, r := range replicas {
		ui.Line(fmt.Sprintf("  %s  %s  %s", r.Name, ui.Status(strings.ToLower(r.Status)), ui.Dim(r.Restarts+" restarts")))
		ui.Line(fmt.Sprintf("    %s %s %5.1f%%  %s", ui.Dim("cpu"), ui.Meter(r.CPUPercent, 24), r.CPUPercent, ui.Dim(r.CPU)))
		ui.Line(fmt.Sprintf("    %s %s %5.1f%%  %s", ui.Dim("mem"), ui.Meter(r.MemoryPercent, 24), r.MemoryPercent, ui.Dim(r.Memory)))
	}
}

func basicAuth(value any) string {
	switch value {
	case true:
		return "on"
	case false:
		return "off"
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

// ready turns the Ready condition into a colored state word.
func ready(obj deploio.Obj) string {
	switch deploio.Condition(obj, "Ready") {
	case "True":
		return ui.Status("ready")
	case "False":
		return ui.Status("not ready")
	}
	return ui.Dim("-")
}

// condition turns a True/False condition into a colored yes or no.
func condition(obj deploio.Obj, kind string) string {
	switch deploio.Condition(obj, kind) {
	case "True":
		return ui.Status("yes")
	case "False":
		return ui.Status("no")
	}
	return ui.Dim("-")
}

func shortRevision(revision string) string {
	if len(revision) == 40 && !strings.ContainsAny(revision, "/-_.") {
		return revision[:8]
	}
	return ui.Truncate(ui.Presence(revision, "-"), 30)
}

func plural(n int, word string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, word)
	}
	return fmt.Sprintf("%d %ss", n, word)
}

// age is how long ago an RFC 3339 timestamp was, like "3h ago".
func age(timestamp string) string {
	t, err := time.Parse(time.RFC3339, timestamp)
	if err != nil {
		return ""
	}
	d := time.Since(t)
	switch {
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	}
	return fmt.Sprintf("%dd ago", int(d.Hours()/24))
}
