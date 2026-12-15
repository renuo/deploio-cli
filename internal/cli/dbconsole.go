package cli

import (
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/renuo/deploio-cli/internal/dbconsole"
	"github.com/renuo/deploio-cli/internal/deploio"
	"github.com/renuo/deploio-cli/internal/resolve"
	"github.com/renuo/deploio-cli/internal/ui"
)

// railsDBConsole opens the database from inside the app, where it is always
// reachable. The password lets the client log in without asking.
var railsDBConsole = []string{"bin/rails", "dbconsole", "--include-password"}

func newDBConsole(e *env) *cobra.Command {
	var local bool
	cmd := &cobra.Command{
		Use:   "dbconsole [-- OPTIONS]",
		Short: "Open the database of an app, like rails dbconsole",
		Long: "Open the database of an app with 'rails dbconsole', run inside the app.\n" +
			"With --local, open the DATABASE_URL of the app in psql or mysql on this machine instead.\n" +
			"Options after -- go to rails dbconsole, or with --local to psql or mysql.",
		Example: "  deploio dbconsole -a shop-main\n" +
			"  deploio dbconsole -a shop-main --local -- -c 'select count(*) from users'",
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) > 0 && cmd.ArgsLenAtDash() != 0 {
				return errors.New("Unexpected argument '" + args[0] + "'. Usage: deploio dbconsole -a APP [--local] [-- OPTIONS]")
			}
			return nil
		},
		RunE: func(_ *cobra.Command, args []string) error {
			if err := e.setup(); err != nil {
				return err
			}
			ref, err := e.resolveApp()
			if err != nil {
				return err
			}
			if local {
				return e.openLocalDatabase(ref, args)
			}
			return e.openAppDatabase(ref, args)
		},
	}
	cmd.Flags().BoolVar(&local, "local", false, "Use psql or mysql on this machine instead of running inside the app")
	return cmd
}

func (e *env) openAppDatabase(ref resolve.Ref, args []string) error {
	command := append(slices.Clone(railsDBConsole), args...)
	if e.dryRun {
		ui.Info("Dry run: would run " + ui.Bold(strings.Join(command, " ")) + " in " + ref.FullName())
		return nil
	}
	ctx, stop := interrupted()
	defer stop()
	err := e.client.Exec(ctx, ref.Project, ref.Name, command, os.Stdin, os.Stdout, os.Stderr)
	// 127 is "command not found" of the shell.
	if code, ok := errors.AsType[deploio.ExitCode](err); ok && code == 127 {
		return fail("bin/rails was not found in " + ref.FullName() + ". " +
			"For an app that is not a Rails app, use --local to open its DATABASE_URL with psql or mysql on this machine.")
	}
	return err
}

func (e *env) openLocalDatabase(ref resolve.Ref, args []string) error {
	app, err := load("Loading app", func() (deploio.Obj, error) { return e.client.GetApp(ref.Project, ref.Name) })
	if err != nil {
		return err
	}
	url := deploio.AppEnv(app, "DATABASE_URL")
	if url == "" {
		return fail("No DATABASE_URL found in the env variables of " + ref.FullName() + ".")
	}
	db, err := dbconsole.Parse(url)
	if err != nil {
		return err
	}
	if e.dryRun {
		ui.Info("Dry run: would open " + ui.Bold(db.String()) + " of " + ref.FullName() + " in " + db.Client)
		return nil
	}
	if err := db.CheckRequirements(); err != nil {
		return err
	}
	if _, err := load("Connecting", func() (struct{}, error) { return struct{}{}, db.CheckReachable() }); err != nil {
		return err
	}

	cmd, cleanup, err := db.Command(args)
	if err != nil {
		return err
	}
	defer cleanup()
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr

	interrupts := make(chan os.Signal, 1)
	signal.Notify(interrupts, os.Interrupt)
	defer signal.Stop(interrupts)

	err = cmd.Run()
	if exit, ok := errors.AsType[*exec.ExitError](err); ok && exit.ExitCode() > 0 {
		return deploio.ExitCode(exit.ExitCode())
	}
	return err
}
