package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	storage "github.com/ninech/apis/storage/v1alpha1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/renuo/deploio-cli/internal/deploio/deploiotest"
)

// servicesLoaded is what the fake API answers with a bucket and a database
// in shop, and a key-value store in files, a project without apps.
func servicesLoaded(t *testing.T) tea.Msg {
	t.Helper()
	bucket := &storage.Bucket{ObjectMeta: metav1.ObjectMeta{Name: "uploads", Namespace: "acme-shop"}}
	bucket.Spec.ForProvider.Location = "nine-es34"
	bucket.Status.AtProvider.BytesUsed = 3 << 20
	bucket.Status.AtProvider.ObjectCount = 12
	database := &storage.PostgresDatabase{ObjectMeta: metav1.ObjectMeta{Name: "main", Namespace: "acme-shop"}}
	backups := &storage.Bucket{ObjectMeta: metav1.ObjectMeta{
		Name: "postgresdatabase-main-4da6727", Namespace: "acme-shop",
		Labels: map[string]string{"nine.ch/controllerKind": "DatabaseBackupSchedule"},
	}}
	store := &storage.KeyValueStore{ObjectMeta: metav1.ObjectMeta{Name: "cache", Namespace: "acme-files"}}

	client := deploiotest.New(t, deploiotest.Setup{
		Objects: append(deploiotest.Projects("acme-shop", "acme-blog", "acme-files"), bucket, database, backups, store),
	})
	return loadServices(client)()
}

func serviceModel(t *testing.T) Model {
	t.Helper()
	return send(testModel(t), servicesLoaded(t))
}

func TestServicesAreListedUnderTheirProject(t *testing.T) {
	m := serviceModel(t)
	items := m.visibleItems()
	want := []string{"develop", "main", "cache", "main", "main", "uploads"}
	if len(items) != len(want) {
		t.Fatalf("got %d rows, want %d", len(items), len(want))
	}
	for i, it := range items {
		if it.name() != want[i] {
			t.Errorf("row %d is %s, want %s", i, it.name(), want[i])
		}
	}
	if items[3].service != nil || items[4].service == nil {
		t.Error("the apps of a project must come before its services")
	}

	view := m.View()
	for _, text := range []string{"Apps (3) · Services (3)", "FILES", "uploads", "bucket", "postgres (shared)", "3 services"} {
		if !strings.Contains(view, text) {
			t.Errorf("view misses %q:\n%s", text, view)
		}
	}
}

func TestCursorStaysOnItsRowWhenServicesArrive(t *testing.T) {
	m := keys(testModel(t), "j", "j")
	before, _ := m.selectedApp()
	m = send(m, servicesLoaded(t))
	if after, ok := m.selectedApp(); !ok || appKey(after) != appKey(before) {
		t.Errorf("cursor moved from %s to %s", appKey(before), appKey(after))
	}
}

func TestSelectedServiceShowsItsDetails(t *testing.T) {
	m := keys(serviceModel(t), "G")
	if _, ok := m.selectedApp(); ok {
		t.Fatal("a service is selected, not an app")
	}
	view := m.View()
	for _, text := range []string{"shop-uploads", "nine-es34", "3.0 MiB in 12 objects"} {
		if !strings.Contains(view, text) {
			t.Errorf("preview misses %q:\n%s", text, view)
		}
	}
	if m = keys(m, "B"); m.dialog != dialogNone {
		t.Error("app actions must not run on a service")
	}
	if m = keys(m, "enter"); m.dialog != dialogService || m.page != nil {
		t.Error("enter did not show the service")
	}
	if m = keys(m, "esc"); m.dialog != dialogNone {
		t.Error("esc did not close the service")
	}
}

func TestFilterKeepsServices(t *testing.T) {
	m := keys(serviceModel(t), "/", "b", "u", "c", "k", "e", "t", "enter")
	if items := m.visibleItems(); len(items) != 1 || items[0].name() != "uploads" {
		t.Errorf("filter kept %d rows", len(items))
	}
}

func TestBackupBucketIsShownWithItsDatabase(t *testing.T) {
	m := keys(serviceModel(t), "G", "k")
	for _, it := range m.visibleItems() {
		if strings.HasPrefix(it.name(), "postgresdatabase-") {
			t.Errorf("%s must not be a row of its own", it.name())
		}
	}
	if view := m.View(); !strings.Contains(view, "Backups") || !strings.Contains(view, "postgresdatabase-main-4da6727") {
		t.Errorf("the database does not show its backup bucket:\n%s", view)
	}
}

func TestServiceIsListedBelowTheAppThatUsesIt(t *testing.T) {
	m := send(serviceModel(t), connectionsMsg{apps: map[string][]string{"bucket/acme-shop/uploads": {"main"}}})
	items := m.visibleItems()
	last := items[len(items)-3:]
	if last[0].service != nil || last[1].name() != "uploads" || !last[1].nested || last[2].nested {
		t.Fatalf("shop must list its app, the bucket it uses and then the database:\n%s", m.View())
	}

	m = keys(m, "G", "k")
	if view := m.View(); !strings.Contains(view, "Used by") {
		t.Errorf("the details of the bucket miss the app that uses it:\n%s", view)
	}
}
