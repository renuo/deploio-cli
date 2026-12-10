package cli

import (
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/spf13/cobra"

	"github.com/renuo/deploio-cli/internal/deploio"
	"github.com/renuo/deploio-cli/internal/prices"
	"github.com/renuo/deploio-cli/internal/ui"
)

func newProjects(e *env) *cobra.Command {
	var chf bool
	var tag string

	list := &cobra.Command{
		Use:   "list",
		Short: "List all projects",
		Args:  cobra.NoArgs,
		RunE:  func(*cobra.Command, []string) error { return e.listProjects(chf, tag) },
	}
	cmd := group("projects", "Project management commands", list, func(c *cobra.Command) {
		c.Flags().BoolVar(&chf, "chf", false, "Show estimated total price (CHF) for each project with breakdown")
		c.Flags().StringVar(&tag, "tag", "", "Only show projects with this tag")
	})
	cmd.PersistentFlags().BoolVar(&e.json, "json", false, "Output as JSON")

	cmd.AddCommand(
		&cobra.Command{
			Use:               "tag PROJECT TAG...",
			Short:             "Add tags to a project",
			Args:              cobra.MinimumNArgs(1),
			ValidArgsFunction: completeFirstArg(completeProjects),
			RunE: func(_ *cobra.Command, args []string) error {
				return e.updateTags(args, e.tagProject)
			},
		},
		&cobra.Command{
			Use:               "untag PROJECT TAG...",
			Short:             "Remove tags from a project",
			Args:              cobra.MinimumNArgs(1),
			ValidArgsFunction: completeFirstArg(completeProjects),
			RunE: func(_ *cobra.Command, args []string) error {
				return e.updateTags(args, e.untagProject)
			},
		},
	)
	return cmd
}

func (e *env) tagProject(name string, tags []string) error {
	if e.dryRun {
		ui.Info("Dry run: would tag " + ui.Bold(name) + " with " + ui.Accent(strings.Join(tags, ", ")))
		return nil
	}
	if err := e.client.TagProject(name, tags); err != nil {
		return err
	}
	ui.Success("Tagged " + ui.Bold(name) + " with " + ui.Accent(strings.Join(tags, ", ")))
	return nil
}

func (e *env) untagProject(name string, tags []string) error {
	if e.dryRun {
		ui.Info("Dry run: would remove " + ui.Accent(strings.Join(tags, ", ")) + " from " + ui.Bold(name))
		return nil
	}
	if err := e.client.UntagProject(name, tags); err != nil {
		return err
	}
	ui.Success("Removed " + ui.Accent(strings.Join(tags, ", ")) + " from " + ui.Bold(name))
	return nil
}

func (e *env) updateTags(args []string, update func(string, []string) error) error {
	if err := e.setup(); err != nil {
		return err
	}
	if len(args) < 2 {
		return fail("No tag given")
	}
	return update(e.resolveProject(args[0]), args[1:])
}

func (e *env) listProjects(chf bool, tag string) error {
	if err := e.setup(); err != nil {
		return err
	}
	projects, err := load("Loading projects", func() ([]deploio.Obj, error) { return e.client.GetProjects(tag) })
	if err != nil {
		return err
	}
	if e.json {
		return printJSONList(projects)
	}
	if len(projects) == 0 {
		ui.Warning("No projects found")
		return nil
	}
	if chf {
		return e.projectsWithPrices(projects)
	}

	org := e.client.CurrentOrg()
	rows := make([][]string, len(projects))
	for i, project := range projects {
		namespace := deploio.Str(project, "metadata", "namespace")
		organization := namespace
		if org != "" && namespace == org {
			organization += " (current)"
		}
		rows[i] = []string{
			ui.Presence(deploio.Str(project, "metadata", "name"), "-"),
			projectDisplayName(project),
			ui.Dim(organization),
			ui.Accent(strings.Join(deploio.ProjectTags(project), ", ")),
		}
	}
	ui.Table(rows, []string{"PROJECT", "DISPLAY NAME", "ORGANIZATION", "TAGS"})
	ui.Footer(plural(len(projects), "project"))
	return nil
}

// projectDisplayName falls back to the project name without its
// organization prefix, e.g. "n10518-mytextur" -> "mytextur".
func projectDisplayName(project deploio.Obj) string {
	if name := deploio.Str(project, "spec", "displayName"); name != "" {
		return name
	}
	return strings.TrimPrefix(deploio.Str(project, "metadata", "name"), deploio.Str(project, "metadata", "namespace")+"-")
}

func (e *env) projectsWithPrices(projects []deploio.Obj) error {
	var (
		list     *prices.List
		apps     []deploio.Obj
		appsErr  error
		services []deploio.Obj
		wg       sync.WaitGroup
	)
	wg.Add(3)
	go func() { defer wg.Done(); list = prices.Fetch(e.client.Cache) }()
	go func() { defer wg.Done(); apps, appsErr = e.client.GetAllApps() }()
	go func() { defer wg.Done(); services = e.client.GetAllServices("") }()
	ui.Spin("Loading apps, services and prices", wg.Wait)
	if appsErr != nil {
		return appsErr
	}

	byProject := func(items []deploio.Obj) map[string][]deploio.Obj {
		grouped := map[string][]deploio.Obj{}
		for _, item := range items {
			namespace := deploio.Str(item, "metadata", "namespace")
			grouped[namespace] = append(grouped[namespace], item)
		}
		return grouped
	}
	appsByProject, servicesByProject := byProject(apps), byProject(services)
	name := func(o deploio.Obj) string { return deploio.Str(o, "metadata", "name") }
	price := func(value float64) string {
		if value > 0 {
			return "CHF " + prices.Number(value) + "/mo"
		}
		return "-"
	}

	sort.SliceStable(projects, func(i, j int) bool { return name(projects[i]) < name(projects[j]) })

	var groups [][][]string
	var grandTotal float64
	for _, project := range projects {
		projectApps, projectServices := appsByProject[name(project)], servicesByProject[name(project)]
		if len(projectApps) == 0 && len(projectServices) == 0 {
			continue
		}
		label := ui.Presence(projectDisplayName(project), name(project))
		var rows [][]string
		var total float64

		sort.SliceStable(projectApps, func(i, j int) bool { return name(projectApps[i]) < name(projectApps[j]) })
		for _, app := range projectApps {
			cost, _ := list.ForApp(app)
			total += cost
			size := deploio.AppSize(app)
			if replicas := deploio.AppReplicas(app); replicas > 1 {
				size += " ×" + strconv.Itoa(replicas)
			}
			rows = append(rows, []string{label, ui.Presence(name(app), "-"), ui.Dim("app"), ui.Dim(size), price(cost)})
		}

		sort.SliceStable(projectServices, func(i, j int) bool {
			a, b := projectServices[i], projectServices[j]
			if deploio.Str(a, "_type") != deploio.Str(b, "_type") {
				return deploio.Str(a, "_type") < deploio.Str(b, "_type")
			}
			return name(a) < name(b)
		})
		for _, service := range projectServices {
			kind := deploio.Str(service, "_type")
			cost, _ := list.ForService(kind, service)
			total += cost
			rows = append(rows, []string{label, ui.Presence(name(service), "-"), ui.Dim(kind), ui.Dim(serviceSize(kind, service)), price(cost)})
		}

		rows = append(rows, []string{"", ui.Bold("Subtotal"), "", "", ui.Bold(price(total))})
		grandTotal += total
		groups = append(groups, rows)
	}

	if len(groups) == 0 {
		ui.Warning("No apps or services found")
		return nil
	}
	ui.GroupedTable(groups, []string{"PROJECT", "NAME", "TYPE", "SIZE", "PRICE"})
	ui.Line("")
	ui.Line(ui.Bold("Grand Total: ") + ui.Accent(ui.Bold("CHF "+prices.Number(grandTotal)+"/mo")))
	ui.Footer(plural(len(groups), "project"), plural(len(apps), "app"), plural(len(services), "service"))
	return nil
}

func serviceSize(kind string, service deploio.Obj) string {
	forProvider := deploio.Map(service, "spec", "forProvider")
	switch kind {
	case "postgres", "mysql":
		return deploio.First(deploio.Str(forProvider, "machineType"), deploio.Str(forProvider, "singleDBMachineType"), "-")
	case "keyvaluestore":
		return ui.Presence(deploio.Str(forProvider, "memorySize"), "-")
	}
	return "-"
}
