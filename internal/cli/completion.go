package cli

import (
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/renuo/deploio-cli/internal/deploio"
	"github.com/renuo/deploio-cli/internal/resolve"
)

type completer = func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective)

func newCompletion(root *cobra.Command) *cobra.Command {
	var shell string
	cmd := &cobra.Command{
		Use:       "completion [zsh|bash|fish]",
		Short:     "Generate shell completion script",
		Args:      cobra.MaximumNArgs(1),
		ValidArgs: []string{"zsh", "bash", "fish"},
		RunE: func(_ *cobra.Command, args []string) error {
			if len(args) > 0 {
				shell = args[0]
			}
			switch strings.ToLower(shell) {
			case "zsh":
				return root.GenZshCompletion(os.Stdout)
			case "bash":
				return root.GenBashCompletionV2(os.Stdout, true)
			case "fish":
				return root.GenFishCompletion(os.Stdout, true)
			}
			return fmt.Errorf("Unknown shell: %s. Supported: zsh, bash, fish", shell)
		},
	}
	cmd.Flags().StringVarP(&shell, "shell", "s", "zsh", "Shell type (zsh, bash, fish)")
	_ = cmd.RegisterFlagCompletionFunc("shell", cobra.FixedCompletions([]string{"zsh", "bash", "fish"}, cobra.ShellCompDirectiveNoFileComp))
	return cmd
}

func quietClient() *deploio.Client { return newClient(false) }

func completions(names []string) ([]string, cobra.ShellCompDirective) {
	sort.Strings(names)
	return names, cobra.ShellCompDirectiveNoFileComp
}

// completeFirstArg only completes the first positional argument.
func completeFirstArg(complete completer) completer {
	return func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		if len(args) > 0 {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		return complete(cmd, args, toComplete)
	}
}

// completeApps suggests apps as <project>-<app>, from the cached app list
// when there is one.
func completeApps(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	client := quietClient()
	apps, _, err := client.AppSummaries(indexAge)
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	org := client.CurrentOrg()
	names := make([]string, len(apps))
	for i, app := range apps {
		names[i] = resolve.ShortName(org, app.Namespace, app.Name)
	}
	return completions(names)
}

// completeProjects suggests the projects that have apps.
func completeProjects(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	client := quietClient()
	apps, _, err := client.AppSummaries(indexAge)
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	org := client.CurrentOrg()
	seen := map[string]bool{}
	var names []string
	for _, app := range apps {
		if name := resolve.ProjectFromNamespace(org, app.Namespace); !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	return completions(names)
}

// completeLabels suggests the label keys used on projects.
func completeLabels(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	projects, err := quietClient().GetProjects("")
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	seen := map[string]bool{}
	var keys []string
	for _, project := range projects {
		for key := range deploio.Map(project, "metadata", "labels") {
			if !strings.HasPrefix(key, "nine.ch/") && !seen[key] {
				seen[key] = true
				keys = append(keys, key)
			}
		}
	}
	return completions(keys)
}

func completeOrgs(_ *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
	if len(args) > 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	orgs, _ := quietClient().GetOrgs()
	names := make([]string, len(orgs))
	for i, org := range orgs {
		names[i] = org.Name
	}
	return completions(names)
}

// completeDatabases suggests databases as <project>-<database>.
func completeDatabases(db database) completer {
	return func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
		client := quietClient()
		key := db.command + "-names"
		var names []string
		if client.Cache.Get(key, deploio.ContextStamp(), indexAge, &names) {
			return completions(names)
		}
		databases, err := db.all(client)
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		org := client.CurrentOrg()
		for _, d := range databases {
			names = append(names, resolve.ShortName(org, deploio.Str(d, "metadata", "namespace"), deploio.Str(d, "metadata", "name")))
		}
		client.Cache.Set(key, deploio.ContextStamp(), names)
		return completions(names)
	}
}
