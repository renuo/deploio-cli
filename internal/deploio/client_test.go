package deploio_test

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	xpv1 "github.com/crossplane/crossplane-runtime/apis/common/v1"
	apps "github.com/ninech/apis/apps/v1alpha1"
	management "github.com/ninech/apis/management/v1alpha1"
	meta "github.com/ninech/apis/meta/v1alpha1"
	storage "github.com/ninech/apis/storage/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	runtimeclient "sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/renuo/deploio-cli/internal/deploio"
	"github.com/renuo/deploio-cli/internal/deploio/deploiotest"
)

func app(project, name string) *apps.Application {
	return &apps.Application{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: project}}
}

func objects(extra ...runtimeclient.Object) []runtimeclient.Object {
	return append(deploiotest.Projects("acme-shop", "acme-blog"), extra...)
}

func TestAppsOfAllProjects(t *testing.T) {
	shop := app("acme-shop", "main")
	shop.Spec.ForProvider.Config.Size = "mini"
	shop.Spec.ForProvider.Paused = true
	client := deploiotest.New(t, deploiotest.Setup{Objects: objects(shop, app("acme-blog", "main"))})

	all, err := client.GetAllApps()
	if err != nil || len(all) != 2 {
		t.Fatalf("got %d apps, err %v", len(all), err)
	}
	summary := deploio.Summarize(all[1])
	if summary.Namespace != "acme-shop" || summary.Size != "mini" || !summary.Paused {
		t.Errorf("summary is %+v", summary)
	}
	inShop, _ := client.GetAppsByProject("acme-shop")
	if len(inShop) != 1 {
		t.Errorf("got %d apps in acme-shop", len(inShop))
	}
}

func TestOrganizationsOfTheLogin(t *testing.T) {
	client := deploiotest.New(t, deploiotest.Setup{})
	orgs, err := client.GetOrgs()
	if err != nil {
		t.Fatal(err)
	}
	want := []deploio.Org{{Name: "acme", Current: true}, {Name: "other"}}
	if len(orgs) != 2 || orgs[0] != want[0] || orgs[1] != want[1] {
		t.Errorf("orgs = %v", orgs)
	}
	user, err := client.Whoami()
	if err != nil || user.Email != deploiotest.Email || user.Organization != "acme" {
		t.Errorf("user = %+v, err %v", user, err)
	}
}

func TestBuildsAndReleasesOfAnApp(t *testing.T) {
	build := func(name string, created time.Time, app string) *apps.Build {
		return &apps.Build{ObjectMeta: metav1.ObjectMeta{
			Name: name, Namespace: "acme-shop", CreationTimestamp: metav1.NewTime(created),
			Labels: map[string]string{"application.apps.nine.ch/name": app},
		}}
	}
	now := time.Now()
	client := deploiotest.New(t, deploiotest.Setup{Objects: objects(
		build("main-build-1", now.Add(-time.Hour), "main"),
		build("main-build-2", now, "main"),
		build("other-build-1", now, "other"),
	)})

	builds, err := client.GetBuilds("acme-shop", "main")
	if err != nil {
		t.Fatal(err)
	}
	if len(builds) != 2 || deploio.Str(builds[0], "metadata", "name") != "main-build-2" {
		t.Errorf("builds are not the two of main, newest first: %v", builds)
	}
	if deploio.Str(builds[0], "kind") != apps.BuildKind {
		t.Errorf("kind is %q", deploio.Str(builds[0], "kind"))
	}
}

func TestProjectTags(t *testing.T) {
	client := deploiotest.New(t, deploiotest.Setup{Objects: []runtimeclient.Object{
		deploiotest.TaggedProject("acme", nil),
		deploiotest.TaggedProject("acme-shop", map[string]string{"customer": "", "nine.ch/internal": "x"}),
		deploiotest.TaggedProject("acme-blog", nil),
	}})

	tagged, err := client.GetProjects("customer")
	if err != nil || len(tagged) != 1 {
		t.Fatalf("got %d projects, err %v", len(tagged), err)
	}
	if tags := deploio.ProjectTags(tagged[0]); len(tags) != 1 || tags[0] != "customer" {
		t.Errorf("tags = %v", tags)
	}

	if err := client.TagProject("acme-blog", []string{"internal", "team=web"}); err != nil {
		t.Fatal(err)
	}
	if err := client.UntagProject("acme-shop", []string{"customer"}); err != nil {
		t.Fatal(err)
	}
	blog, shop := &management.Project{}, &management.Project{}
	_ = client.API.Get(context.Background(), types.NamespacedName{Name: "acme-blog", Namespace: "acme"}, blog)
	_ = client.API.Get(context.Background(), types.NamespacedName{Name: "acme-shop", Namespace: "acme"}, shop)
	if blog.Labels["internal"] != "" || blog.Labels["team"] != "web" || len(blog.Labels) != 2 {
		t.Errorf("acme-blog labels = %v", blog.Labels)
	}
	if _, ok := shop.Labels["customer"]; ok || shop.Labels["nine.ch/internal"] != "x" {
		t.Errorf("acme-shop labels = %v", shop.Labels)
	}
}

func TestUpdateApp(t *testing.T) {
	client := deploiotest.New(t, deploiotest.Setup{Objects: objects(app("acme-shop", "main"))})
	err := client.UpdateApp("acme-shop", "main", deploio.AppChange{
		RetryBuild: true, Pause: new(true), Replicas: new(int32(3)), Size: "standard-1", BasicAuth: new(true),
	})
	if err != nil {
		t.Fatal(err)
	}
	updated := &apps.Application{}
	_ = client.API.Get(context.Background(), types.NamespacedName{Name: "main", Namespace: "acme-shop"}, updated)
	forProvider := updated.Spec.ForProvider
	if len(forProvider.BuildEnv) != 1 || forProvider.BuildEnv[0].Name != "BUILD_TRIGGER" {
		t.Errorf("build env = %v", forProvider.BuildEnv)
	}
	if !forProvider.Paused || *forProvider.Config.Replicas != 3 || forProvider.Config.Size != "standard-1" {
		t.Errorf("app = %+v", forProvider)
	}
	if basicAuth := forProvider.Config.EnableBasicAuth; basicAuth == nil || !*basicAuth {
		t.Error("basic auth is not on")
	}
}

func TestUpdateAppEnv(t *testing.T) {
	shop := app("acme-shop", "main")
	shop.Spec.ForProvider.Config.Env = apps.EnvVars{{Name: "OLD", Value: "1"}, {Name: "KEEP", Value: "1"}}
	client := deploiotest.New(t, deploiotest.Setup{Objects: objects(shop)})
	err := client.UpdateApp("acme-shop", "main", deploio.AppChange{Env: []deploio.EnvChange{
		{Name: "KEEP", Value: "2"},
		{Name: "NEW", Value: "3"},
		{Name: "OLD", Remove: true},
		{Name: "NODE_ENV", Value: "production", Build: true},
	}})
	if err != nil {
		t.Fatal(err)
	}
	updated := &apps.Application{}
	_ = client.API.Get(context.Background(), types.NamespacedName{Name: "main", Namespace: "acme-shop"}, updated)
	forProvider := updated.Spec.ForProvider
	want := apps.EnvVars{{Name: "KEEP", Value: "2"}, {Name: "NEW", Value: "3"}}
	if !reflect.DeepEqual(forProvider.Config.Env, want) {
		t.Errorf("env = %v", forProvider.Config.Env)
	}
	if !reflect.DeepEqual(forProvider.BuildEnv, apps.EnvVars{{Name: "NODE_ENV", Value: "production"}}) {
		t.Errorf("build env = %v", forProvider.BuildEnv)
	}
}

func TestUpdateAppJobSizes(t *testing.T) {
	shop := app("acme-shop", "main")
	shop.Spec.ForProvider.Config.WorkerJobs = []apps.WorkerJob{{Job: apps.Job{Name: "sidekiq"}}, {Job: apps.Job{Name: "mailer"}}}
	shop.Spec.ForProvider.Config.ScheduledJobs = []apps.ScheduledJob{{Job: apps.Job{Name: "cleanup"}}}
	client := deploiotest.New(t, deploiotest.Setup{Objects: objects(shop)})
	err := client.UpdateApp("acme-shop", "main", deploio.AppChange{
		WorkerSizes: map[string]string{"sidekiq": "mini"}, ScheduledSizes: map[string]string{"cleanup": "standard-1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	updated := &apps.Application{}
	_ = client.API.Get(context.Background(), types.NamespacedName{Name: "main", Namespace: "acme-shop"}, updated)
	config := updated.Spec.ForProvider.Config
	if size := config.WorkerJobs[0].Size; size == nil || *size != "mini" || config.WorkerJobs[1].Size != nil {
		t.Errorf("worker jobs = %+v", config.WorkerJobs)
	}
	if size := config.ScheduledJobs[0].Size; size == nil || *size != "standard-1" {
		t.Errorf("scheduled jobs = %+v", config.ScheduledJobs)
	}
}

func TestDryRunChangesNothing(t *testing.T) {
	client := deploiotest.New(t, deploiotest.Setup{
		DryRun:  true,
		Objects: objects(app("acme-shop", "main")),
	})
	if err := client.UpdateApp("acme-shop", "main", deploio.AppChange{Pause: new(true)}); err != nil {
		t.Fatal(err)
	}
	if err := client.TagProject("acme-shop", []string{"x"}); err != nil {
		t.Fatal(err)
	}
	unchanged := &apps.Application{}
	_ = client.API.Get(context.Background(), types.NamespacedName{Name: "main", Namespace: "acme-shop"}, unchanged)
	if unchanged.Spec.ForProvider.Paused {
		t.Error("the app was paused in a dry run")
	}
}

func TestDatabaseOnASharedServer(t *testing.T) {
	db := &storage.PostgresDatabase{ObjectMeta: metav1.ObjectMeta{Name: "main", Namespace: "acme-shop"}}
	db.Spec.WriteConnectionSecretToReference = &xpv1.SecretReference{Name: "main-db", Namespace: "acme-shop"}
	db.Status.AtProvider.FQDN = "db.example.com"
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "main-db", Namespace: "acme-shop"},
		Data:       map[string][]byte{"shop_main": []byte("s3cret")},
	}
	client := deploiotest.New(t, deploiotest.Setup{Objects: objects(db, secret)})

	found, err := client.GetPgDatabase("acme-shop", "main")
	if err != nil || deploio.Str(found, "kind") != storage.PostgresDatabaseKind {
		t.Fatalf("found %v, err %v", found, err)
	}
	url := client.GetServiceConnectionString("postgresdatabases", "main", "acme-shop")
	if url != "postgresql://shop_main:s3cret@db.example.com:5432/shop_main?sslmode=require" {
		t.Errorf("url = %q", url)
	}
	if missing, _ := client.GetPgDatabase("acme-shop", "nope"); missing != nil {
		t.Errorf("found a database that does not exist: %v", missing)
	}
}

func TestServicesOfAProject(t *testing.T) {
	kvs := &storage.KeyValueStore{ObjectMeta: metav1.ObjectMeta{Name: "cache", Namespace: "acme-shop"}}
	bucket := &storage.Bucket{ObjectMeta: metav1.ObjectMeta{Name: "files", Namespace: "acme-blog"}}
	client := deploiotest.New(t, deploiotest.Setup{Objects: objects(kvs, bucket)})

	services := client.GetAllServices("acme-shop")
	if len(services) != 1 || deploio.Str(services[0], "_type") != "keyvaluestore" {
		t.Errorf("services = %v", services)
	}
	if all := client.GetAllServices(""); len(all) != 2 {
		t.Errorf("got %d services in all projects", len(all))
	}
}

func TestMissingLoginExplainsWhatToDo(t *testing.T) {
	t.Setenv("KUBECONFIG", t.TempDir()+"/missing")
	_, err := deploio.New(false).GetAllApps()
	if err == nil || !strings.Contains(err.Error(), "deploio login") {
		t.Errorf("err = %v", err)
	}
}

func TestBasicAuth(t *testing.T) {
	shop := app("acme-shop", "main")
	shop.Status.AtProvider.BasicAuthSecret = &meta.LocalReference{Name: "main-basic-auth"}
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "main-basic-auth", Namespace: "acme-shop"},
		Data:       map[string][]byte{"basicAuthUsername": []byte("main"), "basicAuthPassword": []byte("s3cret")},
	}
	client := deploiotest.New(t, deploiotest.Setup{Objects: objects(shop, secret, app("acme-blog", "main"))})

	user, password, err := client.BasicAuth("acme-shop", "main")
	if err != nil || user != "main" || password != "s3cret" {
		t.Errorf("user = %q, password = %q, err = %v", user, password, err)
	}
	if _, _, err := client.BasicAuth("acme-blog", "main"); err != deploio.ErrNoBasicAuth {
		t.Errorf("err = %v", err)
	}
}
