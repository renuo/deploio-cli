// Package cli defines the deploio commands.
package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/mattn/go-isatty"
	"github.com/spf13/cobra"

	"github.com/renuo/deploio-cli/internal/deploio"
	"github.com/renuo/deploio-cli/internal/resolve"
	"github.com/renuo/deploio-cli/internal/tui"
	"github.com/renuo/deploio-cli/internal/ui"
	"github.com/renuo/deploio-cli/internal/version"
)

// indexAge is how long a cached app list may be used to look up names.
const indexAge = 10 * time.Minute

type env struct {
	app     string
	dryRun  bool
	noColor bool
	json    bool
	client  *deploio.Client
}

// newClient connects to the Nine API; tests replace it.
var newClient = deploio.New

// setup prepares output and the API client. Every command that talks to
// the API calls it first.
func (e *env) setup() error {
	ui.Color = !e.noColor && isatty.IsTerminal(os.Stdout.Fd())
	e.client = newClient(e.dryRun)
	return nil
}

// resolveApp finds the app from --app or from the git remote of the current
// directory. A cached app list is tried first; when it has no answer the
// list is fetched again, so a new app is found right away.
func (e *env) resolveApp() (resolve.Ref, error) {
	ref, cached, err := e.findApp(indexAge)
	if err != nil && cached {
		ref, _, err = e.findApp(0)
	}
	return ref, err
}

func (e *env) findApp(maxAge time.Duration) (resolve.Ref, bool, error) {
	apps, cached, err := e.client.AppSummaries(maxAge)
	if err != nil {
		return resolve.Ref{}, false, err
	}
	org := e.client.CurrentOrg()

	if e.app != "" {
		ref, err := appIndex(org, apps).Lookup(e.app, "App", "Run 'deploio apps' to see available apps.")
		return ref, cached, err
	}

	remote := gitRemote()
	if remote == "" {
		return resolve.Ref{}, false, errors.New(
			"No app specified. Use --app <project-app> or run from a git repo with a matching remote.")
	}
	var matches []deploio.AppSummary
	for _, app := range apps {
		if app.GitURL != "" && resolve.NormalizeGitURL(app.GitURL) == resolve.NormalizeGitURL(remote) {
			matches = append(matches, app)
		}
	}
	switch len(matches) {
	case 0:
		return resolve.Ref{}, cached, fmt.Errorf("No deploio apps found matching git remote: %s\n"+
			"Use --app to specify the app explicitly.\nRun 'deploio apps' to see available apps.", remote)
	case 1:
		return resolve.Ref{Project: matches[0].Namespace, Name: matches[0].Name}, cached, nil
	}
	msg := "Multiple apps found for this repo. Use --app to specify which one:"
	for _, app := range matches {
		msg += "\n  " + resolve.ShortName(org, app.Namespace, app.Name)
	}
	return resolve.Ref{}, false, errors.New(msg)
}

func appIndex(org string, apps []deploio.AppSummary) resolve.Index {
	items := make([]resolve.Item, len(apps))
	for i, app := range apps {
		items[i] = resolve.Item{Namespace: app.Namespace, Name: app.Name}
	}
	return resolve.NewIndex(org, items)
}

func gitRemote() string {
	out, err := exec.Command("git", "remote", "get-url", "origin").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// resolveProject turns a short project name into its full "org-project"
// form. The project named like the organization is its default project.
func (e *env) resolveProject(project string) string {
	org := e.client.CurrentOrg()
	if org == "" || project == org {
		return project
	}
	return org + "-" + project
}

// load runs fn behind a spinner.
func load[T any](label string, fn func() (T, error)) (value T, err error) {
	ui.Spin(label, func() { value, err = fn() })
	return value, err
}

func printJSON(v any) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return err
	}
	fmt.Fprint(ui.Out, buf.String())
	return nil
}

func printJSONList(items []deploio.Obj) error {
	if items == nil {
		items = []deploio.Obj{}
	}
	return printJSON(items)
}

// errSilent ends the command with exit code 1 after it printed its own error.
var errSilent = errors.New("")

func fail(msg string) error {
	ui.Error(msg)
	return errSilent
}

// group makes a command that runs its "list" subcommand by default, like
// "deploio apps" for "deploio apps list".
func group(use, short string, list *cobra.Command, flags func(*cobra.Command)) *cobra.Command {
	cmd := &cobra.Command{Use: use, Short: short, Args: cobra.NoArgs, RunE: list.RunE}
	if flags != nil {
		flags(cmd)
		flags(list)
	}
	cmd.AddCommand(list)
	return cmd
}

func newRoot() (*cobra.Command, *env) {
	e := &env{}
	name := "deploio"
	if filepath.Base(os.Args[0]) == "depl" {
		name = "depl"
	}

	root := &cobra.Command{
		Use:           name,
		Short:         "CLI for Deploio",
		Long:          "A CLI for Deploio, with simple commands and a dashboard.",
		Version:       version.Version,
		SilenceErrors: true,
		SilenceUsage:  true,
	}
	root.SetVersionTemplate("deploio-cli {{.Version}}\n")
	root.CompletionOptions.DisableDefaultCmd = true

	flags := root.PersistentFlags()
	flags.StringVarP(&e.app, "app", "a", "", "App in <project>-<app> format")
	flags.BoolVar(&e.dryRun, "dry-run", false, "Show what would change without changing it")
	flags.BoolVar(&e.noColor, "no-color", false, "Disable colored output")
	_ = root.RegisterFlagCompletionFunc("app", completeApps)

	root.AddCommand(
		&cobra.Command{
			Use:   "version",
			Short: "Show version",
			Args:  cobra.NoArgs,
			Run:   func(*cobra.Command, []string) { fmt.Println("deploio-cli " + version.Version) },
		},
		newCompletion(root),
		newAuth(e),
		newApps(e),
		newOrgs(e),
		newProjects(e),
		newServices(e),
		newBuilds(e),
		newDatabase(e, postgres),
		newDatabase(e, mysql),
		newLogs(e),
		newExec(e),
		newDBConsole(e),
		&cobra.Command{
			Use:   "tui",
			Short: "Launch interactive TUI dashboard",
			Args:  cobra.NoArgs,
			RunE: func(*cobra.Command, []string) error {
				return tui.Run(newClient(false))
			},
		},
	)
	for _, alias := range authAliases(e) {
		root.AddCommand(alias)
	}
	return root, e
}

// Execute runs the CLI and returns the process exit code.
func Execute() int {
	root, _ := newRoot()
	err := root.Execute()
	switch {
	case err == nil:
		return 0
	case errors.Is(err, errSilent):
		return 1
	}
	if code, ok := errors.AsType[deploio.ExitCode](err); ok {
		return int(code)
	}
	ui.Error(err.Error())
	return 1
}

func newLogs(e *env) *cobra.Command {
	var tail bool
	var lines int
	cmd := &cobra.Command{
		Use:   "logs",
		Short: "Show logs for an app",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			if err := e.setup(); err != nil {
				return err
			}
			ref, err := e.resolveApp()
			if err != nil {
				return err
			}
			return e.printLogs(deploio.LogQuery{Project: ref.Project, App: ref.Name, Follow: tail, Lines: lines})
		},
	}
	cmd.Flags().BoolVarP(&tail, "tail", "t", false, "Stream logs continuously")
	cmd.Flags().IntVarP(&lines, "lines", "n", 100, "Number of lines to show")
	return cmd
}

func newExec(e *env) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "exec [-- COMMAND]",
		Aliases: []string{"run"},
		Short:   "Run command in app container",
		RunE: func(_ *cobra.Command, args []string) error {
			if err := e.setup(); err != nil {
				return err
			}
			ref, err := e.resolveApp()
			if err != nil {
				return err
			}
			if len(args) == 0 {
				return fail("No command specified. Usage: deploio exec -a APP -- COMMAND")
			}
			if e.dryRun {
				ui.Info("Dry run: would run " + ui.Bold(strings.Join(args, " ")) + " in " + ref.FullName())
				return nil
			}
			ctx, stop := interrupted()
			defer stop()
			return e.client.Exec(ctx, ref.Project, ref.Name, args, os.Stdin, os.Stdout, os.Stderr)
		},
	}
	// Everything after the first word of the command belongs to the command.
	cmd.Flags().SetInterspersed(false)
	return cmd
}

// printLogs prints log lines until they are all there, or with Follow
// until ctrl+c.
func (e *env) printLogs(query deploio.LogQuery) error {
	query.Format = func(line deploio.LogLine) string {
		text := ui.Dim(line.Time.Format("2006-01-02 15:04:05"))
		if line.Source != "" {
			text += "  " + ui.Accent(line.Source)
		}
		return text + "  " + line.Text
	}
	ctx, stop := interrupted()
	defer stop()
	var err error
	if query.Follow {
		err = e.client.WriteLogs(ctx, ui.Out, query)
	} else {
		ui.Spin("Loading logs", func() { err = e.client.WriteLogs(ctx, ui.Out, query) })
	}
	if errors.Is(err, deploio.ErrNoLogs) {
		ui.Warning("No logs in the last 30 days")
		return nil
	}
	return err
}
