package cli

import (
	"errors"
	"os"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/renuo/deploio-cli/internal/deploio"
	"github.com/renuo/deploio-cli/internal/ui"
)

// railsDBConsole opens the database from inside the app, where it is always
// reachable. The password lets the client log in without asking.
var railsDBConsole = []string{"bin/rails", "dbconsole", "--include-password"}

func newDBConsole(e *env) *cobra.Command {
	return &cobra.Command{
		Use:   "dbconsole [-- OPTIONS]",
		Short: "Open the database of an app with rails dbconsole",
		Long: "Open the database of an app with 'rails dbconsole', run inside the app.\n" +
			"Options after -- go to rails dbconsole.",
		Example: "  deploio dbconsole -a shop-main\n" +
			"  deploio dbconsole -a shop-main -- --db animals",
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) > 0 && cmd.ArgsLenAtDash() != 0 {
				return errors.New("Unexpected argument '" + args[0] + "'. Usage: deploio dbconsole -a APP [-- OPTIONS]")
			}
			return nil
		},
		RunE: func(_ *cobra.Command, args []string) error { return e.openDatabase(args) },
	}
}

func (e *env) openDatabase(args []string) error {
	if err := e.setup(); err != nil {
		return err
	}
	ref, err := e.resolveApp()
	if err != nil {
		return err
	}
	command := append(slices.Clone(railsDBConsole), args...)
	if e.dryRun {
		ui.Info("Dry run: would run " + ui.Bold(strings.Join(command, " ")) + " in " + ref.FullName())
		return nil
	}
	ctx, stop := interrupted()
	defer stop()
	err = e.client.Exec(ctx, ref.Project, ref.Name, command, os.Stdin, os.Stdout, os.Stderr)
	// 127 is "command not found" of the shell.
	if code, ok := errors.AsType[deploio.ExitCode](err); ok && code == 127 {
		return fail("bin/rails was not found in " + ref.FullName() + ". deploio dbconsole only works for Rails apps.")
	}
	return err
}
