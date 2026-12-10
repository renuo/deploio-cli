package cli

import (
	"time"

	"github.com/spf13/cobra"

	"github.com/renuo/deploio-cli/internal/deploio"
	"github.com/renuo/deploio-cli/internal/resolve"
	"github.com/renuo/deploio-cli/internal/ui"
)

func newBuilds(e *env) *cobra.Command {
	cmd := &cobra.Command{Use: "builds", Short: "Build management commands"}
	cmd.PersistentFlags().BoolVar(&e.json, "json", false, "Output as JSON")

	var tail bool
	var lines int
	logs := &cobra.Command{
		Use:   "logs [BUILD_NAME]",
		Short: "Show build logs",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if err := e.setup(); err != nil {
				return err
			}
			build := ""
			if len(args) > 0 {
				build = args[0]
			}
			var ref resolve.Ref
			if e.app != "" {
				var err error
				if ref, err = e.resolveApp(); err != nil {
					return err
				}
			}
			if build == "" && ref.Name == "" {
				return fail("Give a build name or --app.")
			}
			return e.printLogs(deploio.LogQuery{
				Project: ref.Project, App: ref.Name, Builds: true, Build: build, Follow: tail, Lines: lines,
			})
		},
	}
	logs.Flags().BoolVarP(&tail, "tail", "t", false, "Stream logs continuously")
	logs.Flags().IntVarP(&lines, "lines", "n", 5000, "Number of lines to show")

	cmd.AddCommand(logs, &cobra.Command{
		Use:   "list",
		Short: "List builds (all or for a specific app)",
		Args:  cobra.NoArgs,
		RunE:  func(*cobra.Command, []string) error { return e.listBuilds() },
	})
	return cmd
}

func (e *env) listBuilds() error {
	if err := e.setup(); err != nil {
		return err
	}

	if e.app == "" {
		builds, err := load("Loading builds", e.client.GetAllBuilds)
		if err != nil {
			return err
		}
		if e.json {
			return printJSONList(builds)
		}
		if len(builds) == 0 {
			ui.Warning("No builds found")
			return nil
		}
		org := e.client.CurrentOrg()
		rows := make([][]string, len(builds))
		for i, build := range builds {
			app := ui.Presence(deploio.Str(build, "metadata", "labels", "application.apps.nine.ch/name"), "-")
			rows[i] = append([]string{resolve.ShortName(org, deploio.Str(build, "metadata", "namespace"), app)},
				buildRow(build, 20)...)
		}
		ui.Table(rows, []string{"APP", "BUILD", "STATUS", "REVISION", "CREATED"})
		ui.Footer(plural(len(builds), "build"))
		return nil
	}

	ref, err := e.resolveApp()
	if err != nil {
		return err
	}
	builds, err := load("Loading builds", func() ([]deploio.Obj, error) { return e.client.GetBuilds(ref.Project, ref.Name) })
	if err != nil {
		return err
	}
	if e.json {
		return printJSONList(builds)
	}
	if len(builds) == 0 {
		ui.Warning("No builds found for " + ref.FullName())
		return nil
	}
	rows := make([][]string, len(builds))
	for i, build := range builds {
		rows[i] = buildRow(build, 30)
	}
	ui.Table(rows, []string{"BUILD", "STATUS", "REVISION", "CREATED"})
	ui.Footer(plural(len(builds), "build"), ref.FullName())
	return nil
}

func buildRow(build deploio.Obj, revisionLength int) []string {
	revision := deploio.Str(build, "spec", "forProvider", "sourceConfig", "git", "revision")
	created := deploio.Str(build, "metadata", "creationTimestamp")
	return []string{
		ui.Presence(deploio.Str(build, "metadata", "name"), "-"),
		buildStatus(deploio.Str(build, "status", "atProvider", "buildStatus")),
		ui.Dim(ui.Truncate(shortRevision(revision), revisionLength)),
		formatTimestamp(created) + ui.Dim("  "+age(created)),
	}
}

func buildStatus(status string) string { return ui.Status(status) }

func formatTimestamp(timestamp string) string {
	if timestamp == "" {
		return "-"
	}
	t, err := time.Parse(time.RFC3339, timestamp)
	if err != nil {
		return timestamp
	}
	return t.Format("2006-01-02 15:04")
}
