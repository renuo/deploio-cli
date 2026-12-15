package cli

import (
	apps "github.com/ninech/apis/apps/v1alpha1"
	meta "github.com/ninech/apis/meta/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"bytes"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/renuo/deploio-cli/internal/deploio"
	"github.com/renuo/deploio-cli/internal/deploio/deploiotest"
	"github.com/renuo/deploio-cli/internal/ui"
)

// run executes the CLI against the fake API of deploiotest.
func run(t *testing.T, setup deploiotest.Setup, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	var out, errOut bytes.Buffer
	oldOut, oldErr, oldClient := ui.Out, ui.Err, newClient
	ui.Out, ui.Err = &out, &errOut
	client := deploiotest.New(t, setup)
	newClient = func(dryRun bool) *deploio.Client {
		client.DryRun = dryRun
		return client
	}
	defer func() { ui.Out, ui.Err, newClient = oldOut, oldErr, oldClient }()

	root, _ := newRoot()
	root.SetArgs(args)
	root.SetOut(&out)
	root.SetErr(&errOut)
	err = root.Execute()
	return out.String(), errOut.String(), err
}

func shop() deploiotest.Setup {
	app := &apps.Application{ObjectMeta: metav1.ObjectMeta{Name: "main", Namespace: "acme-shop"}}
	app.Spec.ForProvider.Config.Size = "mini"
	app.Status.AtProvider.BasicAuthSecret = &meta.LocalReference{Name: "main-basic-auth"}
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "main-basic-auth", Namespace: "acme-shop"},
		Data:       map[string][]byte{"basicAuthUsername": []byte("main"), "basicAuthPassword": []byte("s3cret")},
	}
	return deploiotest.Setup{Objects: append(deploiotest.Projects("acme-shop"), app, secret)}
}

func TestOutputOfCommands(t *testing.T) {
	cases := map[string][]string{
		"shop-main":                      {"apps"},
		"1 app":                          {"apps", "list", "-p", "shop"},
		"No builds found":                {"builds", "list"},
		"2 projects":                     {"projects"},
		"No services found in project":   {"services", "-p", "shop"},
		"No PostgreSQL databases found":  {"pg"},
		"acme  current":                  {"orgs"},
		"dev@acme.test  account":         {"whoami"},
		"Dry run: would tag acme-shop":   {"projects", "tag", "shop", "web", "--dry-run"},
		"Dry run: would switch":          {"orgs", "set", "other", "--dry-run"},
		"Tagged acme-shop with web":      {"projects", "tag", "shop", "web"},
		"Removed web from acme-shop":     {"projects", "untag", "shop", "web"},
		"Switched to organization other": {"orgs", "set", "other"},
		"Dry run: would enable basic auth for acme-shop-main": {"apps", "basic-auth", "enable", "-a", "shop-main", "--dry-run"},
		"Basic auth enabled for acme-shop-main":               {"apps", "basic-auth", "enable", "-a", "shop-main"},
		"Basic auth disabled for acme-shop-main":              {"apps", "basic-auth", "disable", "-a", "shop-main"},
		"s3cret":                                              {"apps", "basic-auth", "-a", "shop-main"},
	}
	for want, args := range cases {
		stdout, stderr, err := run(t, shop(), args...)
		if err != nil {
			t.Errorf("%v: %v (%s)", args, err, stderr)
		}
		if !strings.Contains(stdout, want) {
			t.Errorf("%v: output does not contain %q:\n%s", args, want, stdout)
		}
	}
}

func TestProjectLabels(t *testing.T) {
	setup := shop()
	setup.Objects = append(setup.Objects, deploiotest.TaggedProject("acme-blog", map[string]string{"team": "web"}))

	cases := []struct {
		args    []string
		want    []string
		without []string
	}{
		{[]string{"projects"}, []string{"acme-blog"}, []string{"LABELS", "team=web"}},
		{[]string{"projects", "--with-labels"}, []string{"LABELS", "team=web"}, nil},
		{[]string{"projects", "--group-by", "team"}, []string{"TEAM", "web", "(none)", "acme-shop"}, []string{"PRICE", "CHF"}},
		{[]string{"projects", "--group-by", "team", "--chf"}, []string{"TEAM", "PRICE", "Subtotal", "Grand Total"}, []string{"acme-blog"}},
	}
	for _, c := range cases {
		stdout, stderr, err := run(t, setup, c.args...)
		if err != nil {
			t.Errorf("%v: %v (%s)", c.args, err, stderr)
		}
		for _, want := range c.want {
			if !strings.Contains(stdout, want) {
				t.Errorf("%v: output does not contain %q:\n%s", c.args, want, stdout)
			}
		}
		for _, without := range c.without {
			if strings.Contains(stdout, without) {
				t.Errorf("%v: output contains %q:\n%s", c.args, without, stdout)
			}
		}
	}
}

func TestOptionsThatNeedAProject(t *testing.T) {
	_, stderr, err := run(t, shop(), "services", "--url")
	if err == nil || !strings.Contains(stderr, "The --url option(s) require --project to be specified") {
		t.Fatalf("err = %v, stderr = %q", err, stderr)
	}
}

func TestTagNeedsATag(t *testing.T) {
	_, stderr, err := run(t, shop(), "projects", "tag", "shop")
	if err == nil || !strings.Contains(stderr, "No tag given") {
		t.Fatalf("err = %v, stderr = %q", err, stderr)
	}
}

func TestUnknownAppExplainsWhatToDo(t *testing.T) {
	_, _, err := run(t, shop(), "logs", "--app", "shop-nope")
	if err == nil || !strings.Contains(err.Error(), "App not found: 'shop-nope'") {
		t.Fatalf("err = %v", err)
	}
}

func TestSizesAndTimes(t *testing.T) {
	for bytes, want := range map[int64]string{512: "512 B", 2048: "2.0 KiB", 5 * 1024 * 1024 * 1024: "5.0 GiB"} {
		if got := formatSize(bytes); got != want {
			t.Errorf("formatSize(%d) = %q, want %q", bytes, got, want)
		}
	}
	if got := formatTimestamp("2026-12-08T14:08:00Z"); got != "2026-12-08 14:08" {
		t.Errorf("formatTimestamp = %q", got)
	}
	if got := formatTimestamp(""); got != "-" {
		t.Errorf("formatTimestamp(\"\") = %q", got)
	}
}

func shopWithDatabase(url string) deploiotest.Setup {
	setup := shop()
	for _, object := range setup.Objects {
		if app, ok := object.(*apps.Application); ok {
			app.Spec.ForProvider.Config.Env = apps.EnvVars{{Name: "DATABASE_URL", Value: url}}
		}
	}
	return setup
}

func TestDBConsole(t *testing.T) {
	bin := t.TempDir()
	script := "#!/bin/sh\necho \"$PGPASSWORD $*\" > \"" + bin + "/call\"\nexit 3\n"
	if err := os.WriteFile(filepath.Join(bin, "psql"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":/bin:/usr/bin")
	server, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	address := server.Addr().String()
	setup := shopWithDatabase("postgres://main:s3cret@" + address + "/main?pool=5")

	stdout, _, err := run(t, setup, "dbconsole", "-a", "shop-main", "--local", "--dry-run")
	if want := "Dry run: would open " + address + "/main of acme-shop-main in psql"; err != nil || !strings.Contains(stdout, want) {
		t.Errorf("dry run: %v\n%s", err, stdout)
	}
	if _, err := os.Stat(filepath.Join(bin, "call")); err == nil {
		t.Error("the dry run started psql")
	}

	_, _, err = run(t, setup, "dbconsole", "--app", "shop-main", "--local", "--", "-c", "select 1")
	if code, ok := err.(deploio.ExitCode); !ok || code != 3 {
		t.Errorf("err = %v, want the exit code of psql", err)
	}
	call, _ := os.ReadFile(filepath.Join(bin, "call"))
	if want := "s3cret --dbname=postgresql://main@" + address + "/main?sslmode=require -c select 1\n"; string(call) != want {
		t.Errorf("psql call = %q, want %q", call, want)
	}
}

func TestDBConsoleErrors(t *testing.T) {
	stdout, _, err := run(t, shop(), "dbconsole", "-a", "shop-main", "--dry-run", "--", "--db", "animals")
	if want := "Dry run: would run bin/rails dbconsole --include-password --db animals in acme-shop-main"; err != nil || !strings.Contains(stdout, want) {
		t.Errorf("dry run: %v\n%s", err, stdout)
	}
	_, stderr, err := run(t, shop(), "dbconsole", "-a", "shop-main", "--local")
	if err == nil || !strings.Contains(stderr, "No DATABASE_URL found in the env variables of acme-shop-main") {
		t.Errorf("err = %v, stderr = %q", err, stderr)
	}
	_, _, err = run(t, shop(), "dbconsole", "shop-main")
	if err == nil || !strings.Contains(err.Error(), "Unexpected argument 'shop-main'") {
		t.Errorf("err = %v", err)
	}
}
