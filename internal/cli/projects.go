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
	var options projectList

	list := &cobra.Command{
		Use:   "list",
		Short: "List all projects",
		Args:  cobra.NoArgs,
		RunE:  func(*cobra.Command, []string) error { return e.listProjects(options) },
	}
	cmd := group("projects", "Project management commands", list, func(c *cobra.Command) {
		c.Flags().BoolVar(&options.chf, "chf", false, "Show estimated total price (CHF) for each project with breakdown")
		c.Flags().StringVar(&options.tag, "tag", "", "Only show projects with this tag")
		c.Flags().StringVar(&options.groupBy, "group-by", "", "Group projects by the value of a label (with --chf: price per group)")
		c.Flags().BoolVar(&options.withLabels, "with-labels", false, "Show the labels of each project")
		_ = c.RegisterFlagCompletionFunc("group-by", completeLabels)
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

type projectList struct {
	chf        bool
	tag        string
	groupBy    string
	withLabels bool
}

func (e *env) listProjects(options projectList) error {
	if err := e.setup(); err != nil {
		return err
	}
	projects, err := load("Loading projects", func() ([]deploio.Obj, error) { return e.client.GetProjects(options.tag) })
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
	switch {
	case options.groupBy != "" && options.chf:
		return e.pricesByLabel(projects, options.groupBy)
	case options.groupBy != "":
		projectsByLabel(projects, options.groupBy)
		return nil
	case options.chf:
		return e.projectsWithPrices(projects)
	}

	headers := []string{"PROJECT", "DISPLAY NAME", "ORGANIZATION"}
	if options.withLabels {
		headers = append(headers, "LABELS")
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
		}
		if options.withLabels {
			rows[i] = append(rows[i], ui.Accent(strings.Join(deploio.ProjectTags(project), ", ")))
		}
	}
	ui.Table(rows, headers)
	ui.Footer(plural(len(projects), "project"))
	return nil
}

const noLabel = "(none)"

func labelValue(project deploio.Obj, label string) string {
	return ui.Presence(deploio.Str(deploio.Map(project, "metadata", "labels"), label), noLabel)
}

func projectsByLabel(projects []deploio.Obj, label string) {
	names := map[string][]string{}
	for _, project := range projects {
		value := labelValue(project, label)
		names[value] = append(names[value], deploio.Str(project, "metadata", "name"))
	}
	values := make([]string, 0, len(names))
	for value := range names {
		values = append(values, value)
	}
	sort.Strings(values)

	groups := make([][][]string, len(values))
	for i, value := range values {
		sort.Strings(names[value])
		for _, name := range names[value] {
			groups[i] = append(groups[i], []string{ui.Accent(value), name})
		}
	}
	ui.GroupedTable(groups, []string{strings.ToUpper(label), "PROJECT"})
	ui.Footer(plural(len(projects), "project"), plural(len(values), "value"))
}

func (e *env) pricesByLabel(projects []deploio.Obj, label string) error {
	priced, err := e.loadPriced()
	if err != nil {
		return err
	}

	type line struct {
		name  string
		total float64
	}
	lines := map[string][]line{}
	subtotals := map[string]float64{}
	var grandTotal float64
	count := 0
	for _, project := range projects {
		name := deploio.Str(project, "metadata", "name")
		if len(priced.apps[name]) == 0 && len(priced.services[name]) == 0 {
			continue
		}
		total := priced.total(name)
		value := labelValue(project, label)
		lines[value] = append(lines[value], line{name, total})
		subtotals[value] += total
		grandTotal += total
		count++
	}
	if count == 0 {
		ui.Warning("No apps or services found")
		return nil
	}

	values := make([]string, 0, len(lines))
	for value := range lines {
		values = append(values, value)
	}
	sort.Slice(values, func(i, j int) bool {
		if subtotals[values[i]] != subtotals[values[j]] {
			return subtotals[values[i]] > subtotals[values[j]]
		}
		return values[i] < values[j]
	})

	groups := make([][][]string, len(values))
	for i, value := range values {
		sort.Slice(lines[value], func(a, b int) bool { return lines[value][a].name < lines[value][b].name })
		for _, l := range lines[value] {
			groups[i] = append(groups[i], []string{ui.Accent(value), l.name, monthlyPrice(l.total)})
		}
		groups[i] = append(groups[i], []string{"", ui.Bold("Subtotal"), ui.Bold(monthlyPrice(subtotals[value]))})
	}
	ui.GroupedTable(groups, []string{strings.ToUpper(label), "PROJECT", "PRICE"})
	ui.Line("")
	ui.Line(ui.Bold("Grand Total: ") + ui.Accent(ui.Bold("CHF "+prices.Number(grandTotal)+"/mo")))
	ui.Footer(plural(count, "project"), plural(len(values), "value"))
	return nil
}

func monthlyPrice(value float64) string {
	if value > 0 {
		return "CHF " + prices.Number(value) + "/mo"
	}
	return "-"
}

type pricedResources struct {
	list         *prices.List
	apps         map[string][]deploio.Obj
	services     map[string][]deploio.Obj
	appCount     int
	serviceCount int
}

func (p *pricedResources) total(project string) float64 {
	var total float64
	for _, app := range p.apps[project] {
		cost, _ := p.list.ForApp(app)
		total += cost
	}
	for _, service := range p.services[project] {
		cost, _ := p.list.ForService(deploio.Str(service, "_type"), service)
		total += cost
	}
	return total
}

// loadPriced loads the price list and all apps and services, by project.
func (e *env) loadPriced() (*pricedResources, error) {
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
		return nil, appsErr
	}

	byProject := func(items []deploio.Obj) map[string][]deploio.Obj {
		grouped := map[string][]deploio.Obj{}
		for _, item := range items {
			namespace := deploio.Str(item, "metadata", "namespace")
			grouped[namespace] = append(grouped[namespace], item)
		}
		return grouped
	}
	return &pricedResources{list, byProject(apps), byProject(services), len(apps), len(services)}, nil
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
	priced, err := e.loadPriced()
	if err != nil {
		return err
	}
	list, appsByProject, servicesByProject := priced.list, priced.apps, priced.services
	name := func(o deploio.Obj) string { return deploio.Str(o, "metadata", "name") }
	price := monthlyPrice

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
	ui.Footer(plural(len(groups), "project"), plural(priced.appCount, "app"), plural(priced.serviceCount, "service"))
	return nil
}

func serviceSize(kind string, service deploio.Obj) string {
	forProvider := deploio.Map(service, "spec", "forProvider")
	switch kind {
	case "postgres", "mysql", "cloudvm":
		return deploio.First(deploio.Str(forProvider, "machineType"), deploio.Str(forProvider, "singleDBMachineType"), "-")
	case "keyvaluestore":
		return ui.Presence(deploio.Str(forProvider, "memorySize"), "-")
	}
	return "-"
}
