package cli

import (
	"github.com/spf13/cobra"

	"github.com/renuo/deploio-cli/internal/ui"
)

func newOrgs(e *env) *cobra.Command {
	list := &cobra.Command{
		Use:   "list",
		Short: "List all organizations",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			if err := e.setup(); err != nil {
				return err
			}
			orgs, err := e.client.GetOrgs()
			if err != nil {
				return err
			}
			if e.json {
				if orgs == nil {
					return printJSON([]string{})
				}
				return printJSON(orgs)
			}
			if len(orgs) == 0 {
				ui.Warning("No organizations found")
				return nil
			}
			rows := make([][]string, len(orgs))
			for i, org := range orgs {
				rows[i] = []string{" ", org.Name}
				if org.Current {
					rows[i] = []string{ui.Green("✓"), ui.Bold(org.Name) + ui.Dim("  current")}
				}
			}
			ui.Table(rows, []string{"", "ORGANIZATION"})
			ui.Footer(plural(len(orgs), "organization"))
			return nil
		},
	}
	cmd := group("orgs", "Organization management commands", list, nil)
	cmd.PersistentFlags().BoolVar(&e.json, "json", false, "Output as JSON")
	cmd.AddCommand(&cobra.Command{
		Use:               "set ORG_NAME",
		Short:             "Set the current organization",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completeOrgs,
		RunE: func(_ *cobra.Command, args []string) error {
			if err := e.setup(); err != nil {
				return err
			}
			if e.dryRun {
				ui.Info("Dry run: would switch to organization " + ui.Bold(args[0]))
				return nil
			}
			if err := e.client.SetOrg(args[0]); err != nil {
				return err
			}
			ui.Success("Switched to organization " + ui.Bold(args[0]))
			return nil
		},
	})
	return cmd
}
