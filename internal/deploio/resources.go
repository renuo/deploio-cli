package deploio

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"

	apps "github.com/ninech/apis/apps/v1alpha1"
	infrastructure "github.com/ninech/apis/infrastructure/v1alpha1"
	management "github.com/ninech/apis/management/v1alpha1"
	storage "github.com/ninech/apis/storage/v1alpha1"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	runtimeclient "sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/renuo/deploio-cli/internal/nctl/api"
)

// appNameLabel links builds and releases to their app.
const appNameLabel = "application.apps.nine.ch/name"

// ServiceTypes are the kinds of services listed by "deploio services".
var ServiceTypes = []string{
	"keyvaluestore", "postgres", "postgresdatabases", "mysql", "mysqldatabases", "opensearch", "bucket", "cloudvm",
}

type kind struct {
	name string
	list func() runtimeclient.ObjectList
}

var kinds = map[string]kind{
	"apps":              {apps.ApplicationKind, func() runtimeclient.ObjectList { return &apps.ApplicationList{} }},
	"builds":            {apps.BuildKind, func() runtimeclient.ObjectList { return &apps.BuildList{} }},
	"releases":          {apps.ReleaseKind, func() runtimeclient.ObjectList { return &apps.ReleaseList{} }},
	"postgres":          {storage.PostgresKind, func() runtimeclient.ObjectList { return &storage.PostgresList{} }},
	"postgresdatabases": {storage.PostgresDatabaseKind, func() runtimeclient.ObjectList { return &storage.PostgresDatabaseList{} }},
	"mysql":             {storage.MySQLKind, func() runtimeclient.ObjectList { return &storage.MySQLList{} }},
	"mysqldatabases":    {storage.MySQLDatabaseKind, func() runtimeclient.ObjectList { return &storage.MySQLDatabaseList{} }},
	"keyvaluestore":     {storage.KeyValueStoreKind, func() runtimeclient.ObjectList { return &storage.KeyValueStoreList{} }},
	"opensearch":        {storage.OpenSearchKind, func() runtimeclient.ObjectList { return &storage.OpenSearchList{} }},
	"bucket":            {storage.BucketKind, func() runtimeclient.ObjectList { return &storage.BucketList{} }},
	"cloudvm":           {infrastructure.CloudVirtualMachineKind, func() runtimeclient.ObjectList { return &infrastructure.CloudVirtualMachineList{} }},
	"bucketuser":        {storage.BucketUserKind, func() runtimeclient.ObjectList { return &storage.BucketUserList{} }},
}

func toObj(item runtime.Object, kind string) (Obj, error) {
	obj, err := runtime.DefaultUnstructuredConverter.ToUnstructured(item)
	if err != nil {
		return nil, err
	}
	obj["kind"] = kind
	return obj, nil
}

func toObjs(items []runtime.Object, kind string) ([]Obj, error) {
	out := make([]Obj, 0, len(items))
	for _, item := range items {
		obj, err := toObj(item, kind)
		if err != nil {
			return nil, err
		}
		out = append(out, obj)
	}
	return out, nil
}

// typed lists resources of a kind. An empty project means all projects.
func (c *Client) typed(name, project string, opts ...api.ListOpt) ([]runtime.Object, error) {
	client, err := c.in(project)
	if err != nil {
		return nil, err
	}
	if project == "" {
		opts = append(opts, api.AllProjects())
	}
	list := kinds[name].list()
	if err := client.ListObjects(context.Background(), list, opts...); err != nil {
		return nil, err
	}
	return extract(list)
}

func extract(list runtimeclient.ObjectList) ([]runtime.Object, error) { return meta.ExtractList(list) }

// list returns resources of a kind. An empty project means all projects;
// app limits builds and releases to one app.
func (c *Client) list(name, project, app string) ([]Obj, error) {
	var opts []api.ListOpt
	if app != "" {
		opts = append(opts, api.MatchLabel(appNameLabel, app))
	}
	items, err := c.typed(name, project, opts...)
	if err != nil {
		return nil, failed(err)
	}
	objs, err := toObjs(items, kinds[name].name)
	return objs, failed(err)
}

// get returns nil when the resource does not exist.
func (c *Client) get(name, project, resource string) (Obj, error) {
	client, err := c.in(project)
	if err != nil {
		return nil, err
	}
	list := kinds[name].list()
	err = client.List(context.Background(), list,
		runtimeclient.InNamespace(project), runtimeclient.MatchingFields{"metadata.name": resource})
	if err != nil {
		return nil, failed(err)
	}
	items, err := extract(list)
	if err != nil || len(items) == 0 {
		return nil, failed(err)
	}
	obj, err := toObj(items[0], kinds[name].name)
	return obj, failed(err)
}

func newestFirst(items []Obj) []Obj {
	sort.SliceStable(items, func(i, j int) bool {
		return Str(items[i], "metadata", "creationTimestamp") > Str(items[j], "metadata", "creationTimestamp")
	})
	return items
}

// Apps

// AppSummary is the part of an app that is safe to keep in the disk cache.
// The full resource holds env vars, so it is never written to disk.
type AppSummary struct {
	Namespace     string   `json:"namespace"`
	Name          string   `json:"name"`
	Ready         bool     `json:"ready"`
	Size          string   `json:"size"`
	Replicas      int      `json:"replicas"`
	GitURL        string   `json:"git_url"`
	Revision      string   `json:"revision"`
	URL           string   `json:"url"`
	Hosts         []string `json:"hosts"`
	LatestBuild   string   `json:"latest_build"`
	LatestRelease string   `json:"latest_release"`
	Paused        bool     `json:"paused"`
	BasicAuth     bool     `json:"basic_auth"`
	WorkerJobs    int      `json:"worker_jobs"`
	WorkerSizes   []string `json:"worker_sizes"`
	ScheduledJobs int      `json:"scheduled_jobs"`
	Language      string   `json:"language"`
}

// GetAllApps returns every app of the current organization. The result is
// kept for the life of the process and a summary is saved to the disk cache.
func (c *Client) GetAllApps() ([]Obj, error) {
	c.mu.Lock()
	if c.appsSet {
		defer c.mu.Unlock()
		return c.apps, nil
	}
	c.mu.Unlock()

	stamp := ContextStamp()
	apps, err := c.list("apps", "", "")
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.apps, c.appsSet = apps, true
	c.mu.Unlock()
	if c.Cache != nil {
		c.Cache.Set("apps", stamp, Summaries(apps))
	}
	return apps, nil
}

// ForgetApps drops the in-memory and on-disk app lists.
func (c *Client) ForgetApps() {
	c.mu.Lock()
	c.apps, c.appsSet = nil, false
	c.mu.Unlock()
	if c.Cache != nil {
		c.Cache.Delete("apps")
	}
}

// RefreshApps reads the app list again even when it is already in memory.
func (c *Client) RefreshApps() ([]Obj, error) {
	c.mu.Lock()
	c.appsSet = false
	c.mu.Unlock()
	return c.GetAllApps()
}

// AppSummaries returns the app list from the disk cache when it is younger
// than maxAge, and from the API otherwise.
func (c *Client) AppSummaries(maxAge time.Duration) (apps []AppSummary, cached bool, err error) {
	c.mu.Lock()
	loaded := c.appsSet
	c.mu.Unlock()
	if !loaded && c.Cache != nil && c.Cache.Get("apps", ContextStamp(), maxAge, &apps) {
		return apps, true, nil
	}
	raw, err := c.GetAllApps()
	if err != nil {
		return nil, false, err
	}
	return Summaries(raw), false, nil
}

func Summaries(apps []Obj) []AppSummary {
	out := make([]AppSummary, 0, len(apps))
	for _, app := range apps {
		out = append(out, Summarize(app))
	}
	return out
}

func Summarize(app Obj) AppSummary {
	forProvider := Map(app, "spec", "forProvider")
	atProvider := Map(app, "status", "atProvider")
	paused, _ := forProvider["paused"].(bool)
	basicAuth, _ := Dig(forProvider, "config", "enableBasicAuth").(bool)
	return AppSummary{
		Namespace:     Str(app, "metadata", "namespace"),
		Name:          Str(app, "metadata", "name"),
		Ready:         Condition(app, "Ready") == "True",
		Size:          AppSize(app),
		Replicas:      AppReplicas(app),
		GitURL:        Str(forProvider, "git", "url"),
		Revision:      Str(forProvider, "git", "revision"),
		URL:           AppURL(app),
		Hosts:         Strings(forProvider, "hosts"),
		LatestBuild:   Str(atProvider, "latestBuild"),
		LatestRelease: Str(atProvider, "latestRelease"),
		Paused:        paused,
		BasicAuth:     basicAuth,
		WorkerJobs:    len(List(forProvider, "config", "workerJobs")),
		WorkerSizes:   WorkerSizes(app),
		ScheduledJobs: len(List(forProvider, "config", "scheduledJobs")),
		Language:      Str(forProvider, "language"),
	}
}

// WorkerSizes are the sizes of the worker jobs of an app. Each one runs all
// the time, like a replica.
func WorkerSizes(app Obj) []string {
	var sizes []string
	for _, job := range List(app, "spec", "forProvider", "config", "workerJobs") {
		sizes = append(sizes, First(Str(job, "size"), "micro"))
	}
	return sizes
}

func AppSize(app Obj) string {
	return First(Str(app, "spec", "forProvider", "config", "size"), Str(app, "status", "atProvider", "size"), "micro")
}

// AppReplicas prefers the running replica count over the configured one.
func AppReplicas(app Obj) int {
	for _, path := range [][]string{
		{"status", "atProvider", "replicas"},
		{"spec", "forProvider", "config", "replicas"},
		{"spec", "forProvider", "replicas"},
	} {
		if n, ok := Int(app, path...); ok {
			return n
		}
	}
	return 1
}

func AppURL(app Obj) string {
	atProvider := Map(app, "status", "atProvider")
	if urls := Strings(atProvider, "defaultURLs"); len(urls) > 0 {
		return urls[0]
	}
	return Str(atProvider, "defaultURL")
}

func AppEnv(app Obj, name string) string {
	for _, variable := range List(app, "spec", "forProvider", "config", "env") {
		if Str(variable, "name") == name {
			return Str(variable, "value")
		}
	}
	return ""
}

// GetApp returns an empty Obj when the app does not exist.
func (c *Client) GetApp(project, app string) (Obj, error) {
	obj, err := c.get("apps", project, app)
	if obj == nil {
		obj = Obj{}
	}
	return obj, err
}

func (c *Client) GetAppsByProject(project string) ([]Obj, error) {
	return c.list("apps", project, "")
}

// Builds and releases

func (c *Client) GetAllBuilds() ([]Obj, error) {
	builds, err := c.list("builds", "", "")
	return newestFirst(builds), err
}

func (c *Client) GetBuilds(project, app string) ([]Obj, error) {
	builds, err := c.list("builds", project, app)
	return newestFirst(builds), err
}

// GetReleases returns the releases of an app, newest first.
func (c *Client) GetReleases(project, app string) ([]Obj, error) {
	releases, err := c.list("releases", project, app)
	return newestFirst(releases), err
}

// latestRelease prefers the newest available release, like nctl does.
func (c *Client) latestRelease(ctx context.Context, client *api.Client, project, app string) (*apps.Release, error) {
	releases := &apps.ReleaseList{}
	err := client.List(ctx, releases, runtimeclient.InNamespace(project), runtimeclient.MatchingLabels{appNameLabel: app})
	if err != nil {
		return nil, err
	}
	if len(releases.Items) == 0 {
		return nil, errors.New("no releases found for app " + app)
	}
	sort.SliceStable(releases.Items, func(i, j int) bool {
		return releases.Items[j].CreationTimestamp.Before(&releases.Items[i].CreationTimestamp)
	})
	for i := range releases.Items {
		if releases.Items[i].Status.AtProvider.ReleaseStatus == apps.ReleaseProcessStatusAvailable {
			return &releases.Items[i], nil
		}
	}
	return &releases.Items[0], nil
}

// Databases

func (c *Client) GetAllPgDatabases() ([]Obj, error) {
	return c.listAll("postgres", "postgresdatabases")
}

func (c *Client) GetAllMysqlDatabases() ([]Obj, error) {
	return c.listAll("mysql", "mysqldatabases")
}

// listAll fetches several kinds at the same time and joins them in the
// order given.
func (c *Client) listAll(names ...string) ([]Obj, error) {
	results := make([][]Obj, len(names))
	errs := make([]error, len(names))
	var wg sync.WaitGroup
	for i, name := range names {
		wg.Go(func() { results[i], errs[i] = c.list(name, "", "") })
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	var all []Obj
	for _, items := range results {
		all = append(all, items...)
	}
	return all, nil
}

func (c *Client) GetPgDatabase(project, name string) (Obj, error) {
	return c.getDatabase("postgres", "postgresdatabases", project, name)
}

func (c *Client) GetMysqlDatabase(project, name string) (Obj, error) {
	return c.getDatabase("mysql", "mysqldatabases", project, name)
}

// getDatabase looks for a dedicated instance first and falls back to a
// database on a shared server.
func (c *Client) getDatabase(dedicated, shared, project, name string) (Obj, error) {
	if db, err := c.get(dedicated, project, name); err == nil && db != nil {
		return db, nil
	}
	return c.get(shared, project, name)
}

// Services

// GetAllServices lists every service kind at once. Each item gets a "_type"
// key with its kind. project may be empty for all projects.
func (c *Client) GetAllServices(project string) []Obj {
	results := make([][]Obj, len(ServiceTypes))
	var wg sync.WaitGroup
	for i, name := range ServiceTypes {
		wg.Go(func() { results[i] = c.GetServicesByType(name, project) })
	}
	wg.Wait()
	var all []Obj
	for i, services := range results {
		for _, service := range services {
			service["_type"] = ServiceTypes[i]
			all = append(all, service)
		}
	}
	return all
}

// GetServicesByType returns nothing when the call fails, because not every
// organization may list every kind.
func (c *Client) GetServicesByType(name, project string) []Obj {
	items, err := c.list(name, project, "")
	if err != nil {
		return nil
	}
	return items
}

func (c *Client) GetService(name, resource, project string) Obj {
	obj, _ := c.get(name, project, resource)
	return obj
}

// Projects

// GetProjects lists projects, optionally only those with a tag.
func (c *Client) GetProjects(tag string) ([]Obj, error) {
	client, err := c.api()
	if err != nil {
		return nil, err
	}
	var opts []runtimeclient.ListOption
	if tag != "" {
		selector, err := labels.Parse(tag)
		if err != nil {
			return nil, &Error{"Invalid tag: " + err.Error()}
		}
		opts = append(opts, runtimeclient.MatchingLabelsSelector{Selector: selector})
	}
	projects, err := client.Projects(context.Background(), "", opts...)
	if err != nil {
		return nil, failed(err)
	}
	sort.Slice(projects, func(i, j int) bool { return projects[i].Name < projects[j].Name })
	out := make([]Obj, 0, len(projects))
	for i := range projects {
		obj, err := toObj(&projects[i], management.ProjectKind)
		if err != nil {
			return nil, failed(err)
		}
		out = append(out, obj)
	}
	return out, nil
}

func ProjectTags(project Obj) []string {
	labels := Map(project, "metadata", "labels")
	keys := make([]string, 0, len(labels))
	for key := range labels {
		if !strings.HasPrefix(key, "nine.ch/") {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	tags := make([]string, len(keys))
	for i, key := range keys {
		tags[i] = key
		if value := Str(labels, key); value != "" {
			tags[i] = key + "=" + value
		}
	}
	return tags
}
