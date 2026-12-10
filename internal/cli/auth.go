package cli

import (
	"context"
	"errors"
	"os"
	"os/signal"

	"github.com/spf13/cobra"

	"github.com/renuo/deploio-cli/internal/deploio"
	"github.com/renuo/deploio-cli/internal/ui"
)

func authCommands(e *env, aliasNote string) []*cobra.Command {
	commands := []*cobra.Command{
		{
			Use:   "login",
			Short: "Log in to Deploio in the browser" + aliasNote,
			Args:  cobra.NoArgs,
			RunE:  func(*cobra.Command, []string) error { return e.login() },
		},
		{
			Use:   "logout",
			Short: "Log out from Deploio" + aliasNote,
			Args:  cobra.NoArgs,
			RunE:  func(*cobra.Command, []string) error { return e.logout() },
		},
		{
			Use:   "whoami",
			Short: "Show the current account and organization" + aliasNote,
			Args:  cobra.NoArgs,
			RunE:  func(*cobra.Command, []string) error { return e.whoami() },
		},
	}
	commands[2].Flags().BoolVar(&e.json, "json", false, "Output as JSON")
	return commands
}

func newAuth(e *env) *cobra.Command {
	cmd := &cobra.Command{Use: "auth", Short: "Log in, log out and show the current account"}
	cmd.AddCommand(authCommands(e, "")...)
	cmd.AddCommand(tokenCommands()...)
	return cmd
}

func authAliases(e *env) []*cobra.Command {
	return authCommands(e, " (same as auth)")
}

// tokenCommands print tokens for kubectl. A login writes "deploio auth oidc ..."
// or "deploio auth client-credentials ..." to the kubeconfig, so kubectl and
// nctl can use it too.
func tokenCommands() []*cobra.Command {
	var commands []*cobra.Command
	for _, name := range []string{"oidc", "client-credentials"} {
		commands = append(commands, &cobra.Command{
			Use:                name,
			Hidden:             true,
			DisableFlagParsing: true,
			RunE: func(_ *cobra.Command, args []string) error {
				return deploio.PrintToken(context.Background(), append([]string{"auth", name}, args...), os.Stdout)
			},
		})
	}
	return commands
}

// interrupted is cancelled by ctrl+c, so a running call can end cleanly.
func interrupted() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt)
}

func (e *env) login() error {
	if err := e.setup(); err != nil {
		return err
	}
	if e.dryRun {
		ui.Info("Dry run: would open the browser to log in")
		return nil
	}
	ctx, stop := interrupted()
	defer stop()
	ui.Info("Opening the browser to log in…")
	user, err := e.client.Login(ctx)
	if err != nil {
		return err
	}
	ui.Success("Logged in as " + ui.Bold(user.Email))
	e.printAccount(user)
	return nil
}

func (e *env) logout() error {
	if err := e.setup(); err != nil {
		return err
	}
	if e.dryRun {
		ui.Info("Dry run: would log out")
		return nil
	}
	ctx, stop := interrupted()
	defer stop()
	err := e.client.Logout(ctx)
	if errors.Is(err, deploio.ErrLoggedOut) {
		ui.Info("You are already logged out")
		return nil
	}
	if err != nil {
		return err
	}
	ui.Success("Logged out")
	return nil
}

func (e *env) whoami() error {
	if err := e.setup(); err != nil {
		return err
	}
	user, err := load("Loading account", e.client.Whoami)
	if err != nil {
		return err
	}
	if e.json {
		return printJSON(user)
	}
	ui.Title(user.Email, "account")
	e.printAccount(user)
	return nil
}

func (e *env) printAccount(user *deploio.User) {
	ui.Header("Organization")
	ui.Fields([][]string{
		{"Current", ui.Bold(user.Organization)},
		{"Project", ui.Presence(user.Project, "-")},
	})
	if len(user.Orgs) > 1 {
		ui.Header("Other organizations")
		var others []string
		for _, org := range user.Orgs {
			if org != user.Organization {
				others = append(others, org)
			}
		}
		ui.List(others)
		ui.Line("")
		ui.Line(ui.Dim("Switch with: deploio orgs set ORG"))
	}
}
