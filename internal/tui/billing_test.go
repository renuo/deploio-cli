package tui

import (
	"strings"
	"testing"

	infrastructure "github.com/ninech/apis/infrastructure/v1alpha1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/renuo/deploio-cli/internal/deploio"
	"github.com/renuo/deploio-cli/internal/deploio/deploiotest"
	"github.com/renuo/deploio-cli/internal/prices"
)

// billingModel has the apps and services of serviceModel with prices: shop
// costs 37 a month, blog 8 and files 15. Shop and blog belong to the web team.
func billingModel(t *testing.T) Model {
	t.Helper()
	web := deploio.Obj{"metadata": map[string]any{"labels": map[string]any{"team": "web", "nine.ch/owner": "acme"}}}
	m := send(serviceModel(t), pricesMsg{prices.Build(nil)})
	m = send(m, projectsMsg{projects: map[string]deploio.Obj{"acme-shop": web, "acme-blog": web, "acme-files": {}}})
	return keys(m, "2")
}

func billTitles(m Model) []string {
	lines, _ := m.billLines()
	titles := make([]string, len(lines))
	for i, line := range lines {
		titles[i] = line.title
		if !line.group {
			titles[i] = m.billName(line.item)
		}
	}
	return titles
}

func TestBillingGroupsByProject(t *testing.T) {
	m := billingModel(t)
	view := m.View()
	want := []string{"Billing · CHF 60 / month · by project", "SHOP", "CHF 37", "postgres (shared)",
		"postgresdatabase-main-4da6727"}
	for _, text := range want {
		if !strings.Contains(view, text) {
			t.Errorf("view misses %q:\n%s", text, view)
		}
	}
	if service := keys(m, "j", "j", "j", "j", "enter"); service.dialog != dialogService ||
		!strings.Contains(service.View(), "files-cache") {
		t.Errorf("enter did not show the service:\n%s", service.View())
	}
	if m = keys(m, "j", "j", "enter"); m.page == nil || m.page.app.Namespace != "acme-blog" {
		t.Error("enter did not open the app")
	}
}

func TestBillingGroupsByLabel(t *testing.T) {
	m := keys(billingModel(t), "l", "d")
	want := []string{"team=web", "BLOG", "SHOP", "no team", "FILES"}
	if got := billTitles(m); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("label and project totals are %v, want %v", got, want)
	}
	if lines, _ := m.billLines(); lines[0].amount != 45 || lines[0].count != 6 {
		t.Errorf("team=web is %+v", lines[0])
	}

	m = keys(m, "p", "d")
	want = []string{"team=web", "shop-main", "blog-main", "shop-main", "blog-develop", "shop-uploads",
		"shop-postgresdatabase-main-4da6727", "no team", "files-cache"}
	if got := billTitles(m); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("rows by cost are %v, want %v", got, want)
	}
	if m = keys(m, "l"); m.bill.label != "" {
		t.Errorf("l after the last label must stop grouping by label, got %q", m.bill.label)
	}
}

func TestBillingFilterMatchesLabels(t *testing.T) {
	m := keys(billingModel(t), "/", "w", "e", "b", "enter")
	if _, total := m.billLines(); total != 45 {
		t.Errorf("total of team=web is %v, want 45", total)
	}
}

func TestCloudVMIsListedAndPriced(t *testing.T) {
	vm := &infrastructure.CloudVirtualMachine{ObjectMeta: metav1.ObjectMeta{Name: "cloudvm-x1", Namespace: "acme-shop"}}
	vm.Spec.ForProvider.Hostname = "runner"
	vm.Spec.ForProvider.MachineType = infrastructure.MachineTypeNineStandard1
	vm.Spec.ForProvider.OS = "ubuntu24.04"
	vm.Spec.ForProvider.Disks = []infrastructure.Disk{{Name: "data", Size: resource.MustParse("100Gi")}}
	vm.Status.AtProvider.IPAddress = "203.0.113.7"
	client := deploiotest.New(t, deploiotest.Setup{Objects: append(deploiotest.Projects("acme-shop"), vm)})

	m := send(testModel(t), loadServices(client)())
	m = send(m, pricesMsg{prices.Build([]prices.Product{{Name: "CloudVM nine-standard-1", ListPrice: 31.7}})})
	view := keys(m, "2").View()
	for _, text := range []string{"runner", "server", "nine-standard-1", "CHF 47.70"} {
		if !strings.Contains(view, text) {
			t.Errorf("billing misses %q:\n%s", text, view)
		}
	}
	view = keys(m, "G", "enter").View()
	for _, text := range []string{"cloud VM", "shop-runner", "cloudvm-x1", "203.0.113.7", "ubuntu24.04", "data 100Gi"} {
		if !strings.Contains(view, text) {
			t.Errorf("details miss %q:\n%s", text, view)
		}
	}
}
