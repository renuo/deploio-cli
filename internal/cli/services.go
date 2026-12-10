package cli

import (
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/spf13/cobra"

	"github.com/renuo/deploio-cli/internal/deploio"
	"github.com/renuo/deploio-cli/internal/prices"
	"github.com/renuo/deploio-cli/internal/resolve"
	"github.com/renuo/deploio-cli/internal/ui"
)

type servicesOptions struct {
	project       string
	url           bool
	connectedApps bool
	chf           bool
}

func newServices(e *env) *cobra.Command {
	var opts servicesOptions
	list := &cobra.Command{
		Use:   "list",
		Short: "List services (all or filtered by project)",
		Args:  cobra.NoArgs,
		RunE:  func(*cobra.Command, []string) error { return e.listServices(opts) },
	}
	cmd := group("services", "Service management commands", list, func(c *cobra.Command) {
		c.Flags().StringVarP(&opts.project, "project", "p", "", "Filter by project name")
		c.Flags().BoolVarP(&opts.url, "url", "u", false, "Show connection URL for each service (requires --project)")
		c.Flags().BoolVarP(&opts.connectedApps, "connected-apps", "c", false,
			"Show apps connected to each service (requires --project)")
		c.Flags().BoolVar(&opts.chf, "chf", false, "Show estimated price (CHF) for each service")
		_ = c.RegisterFlagCompletionFunc("project", completeProjects)
	})
	cmd.PersistentFlags().BoolVar(&e.json, "json", false, "Output as JSON")
	return cmd
}

func (e *env) listServices(opts servicesOptions) error {
	if err := e.setup(); err != nil {
		return err
	}

	var needProject []string
	if opts.url {
		needProject = append(needProject, "--url")
	}
	if opts.connectedApps {
		needProject = append(needProject, "--connected-apps")
	}
	if len(needProject) > 0 && opts.project == "" {
		ui.Error("The " + strings.Join(needProject, " and ") + " option(s) require --project to be specified")
		ui.Info("Fetching this data for all services is too slow. Please filter by project first.")
		ui.Info("Example: deploio services -p myproject " + needProject[0])
		return errSilent
	}

	project := ""
	if opts.project != "" {
		project = e.resolveProject(opts.project)
	}
	services, _ := load("Loading services", func() ([]deploio.Obj, error) { return e.client.GetAllServices(project), nil })
	if e.json {
		return printJSONList(services)
	}
	if len(services) == 0 {
		if project != "" {
			ui.Warning("No services found in project " + opts.project)
		} else {
			ui.Warning("No services found")
		}
		return nil
	}

	org := e.client.CurrentOrg()
	var list *prices.List
	if opts.chf {
		list = prices.Fetch(e.client.Cache)
	}

	urls := make([]string, len(services))
	appsByProject := map[string][]deploio.Obj{}
	if opts.url || opts.connectedApps {
		// Each URL takes a few API calls, so they run side by side.
		var wg sync.WaitGroup
		slots := make(chan struct{}, 8)
		for i, service := range services {
			wg.Add(1)
			go func() {
				defer wg.Done()
				slots <- struct{}{}
				defer func() { <-slots }()
				urls[i] = e.client.GetServiceConnectionString(deploio.Str(service, "_type"),
					deploio.Str(service, "metadata", "name"), deploio.Str(service, "metadata", "namespace"))
			}()
		}
		if opts.connectedApps {
			for _, service := range services {
				namespace := deploio.Str(service, "metadata", "namespace")
				if _, ok := appsByProject[namespace]; !ok {
					appsByProject[namespace], _ = e.client.GetAppsByProject(namespace)
				}
			}
		}
		wg.Wait()
	}

	grouped := map[string][][]string{}
	for i, service := range services {
		namespace := deploio.Str(service, "metadata", "namespace")
		kind := ui.Presence(deploio.Str(service, "_type"), "-")
		projectName := resolve.ProjectFromNamespace(org, namespace)

		row := []string{
			projectName + "-" + deploio.Str(service, "metadata", "name"),
			ui.Dim(projectName),
			kind,
			ready(service),
		}
		if opts.chf {
			row = append(row, prices.Format(list.ForService(kind, service)))
		}
		if opts.url {
			row = append(row, ui.Presence(urls[i], "-"))
		}
		if opts.connectedApps {
			connected := connectedApps(appsByProject[namespace], urls[i])
			row = append(row, ui.Presence(strings.Join(connected, ", "), "-"))
		}
		grouped[projectName] = append(grouped[projectName], row)
	}

	names := make([]string, 0, len(grouped))
	for name := range grouped {
		names = append(names, name)
	}
	sort.Strings(names)
	groups := make([][][]string, len(names))
	for i, name := range names {
		groups[i] = grouped[name]
	}

	headers := []string{"SERVICE", "PROJECT", "TYPE", "STATUS"}
	if opts.chf {
		headers = append(headers, "PRICE")
	}
	if opts.url {
		headers = append(headers, "URL")
	}
	if opts.connectedApps {
		headers = append(headers, "CONNECTED APPS")
	}
	ui.GroupedTable(groups, headers)
	ui.Footer(plural(len(services), "service"), plural(len(names), "project"))
	return nil
}

// hostInURL finds the host in URLs like postgres://user:pass@host.example.com/db
var hostInURL = regexp.MustCompile(`://[^/]*@([^/:]+)`)

// connectedApps returns the apps with an env var that holds the service URL
// or its host.
func connectedApps(apps []deploio.Obj, serviceURL string) []string {
	if serviceURL == "" {
		return nil
	}
	host := ""
	if m := hostInURL.FindStringSubmatch(serviceURL); m != nil {
		host = m[1]
	}
	var connected []string
	for _, app := range apps {
		for _, variable := range deploio.List(app, "spec", "forProvider", "config", "env") {
			value := deploio.Str(variable, "value")
			if value == "" {
				continue
			}
			if strings.Contains(value, serviceURL) || (host != "" && strings.Contains(value, host)) {
				connected = append(connected, deploio.Str(app, "metadata", "name"))
				break
			}
		}
	}
	return connected
}
