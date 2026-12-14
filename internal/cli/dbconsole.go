package cli

import (
	"errors"
	"os"
	"os/exec"
	"os/signal"

	"github.com/spf13/cobra"

	"github.com/renuo/deploio-cli/internal/dbconsole"
	"github.com/renuo/deploio-cli/internal/deploio"
	"github.com/renuo/deploio-cli/internal/ui"
)

func newDBConsole(e *env) *cobra.Command {
	return &cobra.Command{
		Use:   "dbconsole [-- CLIENT OPTIONS]",
		Short: "Open the database of an app in psql or mysql",
		Long: "Open the database of an app in psql or mysql, which must be installed on this machine.\n" +
			"The database is the one in the DATABASE_URL of the app. Options after -- go to the client.",
		Example: "  deploio dbconsole -a shop-main\n" +
			"  deploio dbconsole -a shop-main -- -c 'select count(*) from users'",
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) > 0 && cmd.ArgsLenAtDash() != 0 {
				return errors.New("Unexpected argument '" + args[0] + "'. Usage: deploio dbconsole -a APP [-- CLIENT OPTIONS]")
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
