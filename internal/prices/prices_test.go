package prices

import (
	"testing"

	"github.com/renuo/deploio-cli/internal/deploio"
)

var list = Build([]Product{
	{Name: "PostgreSQL - nine-db-s - 20GB", ListPrice: 80},
	{Name: "MySQL - nine-single-db-l - 10GB", ListPrice: 45.5},
	{Name: "Managed Service: Key-Value Store (Redis compatible)", ListPrice: 20},
	{Name: "Mini", ListPrice: 18, CategPath: []string{"Products", "deplo.io"}},
	{Name: "Micro", ListPrice: 99, CategPath: []string{"Products", "Other"}},
	{Name: "CloudVM nine-standard-1", ListPrice: 31.7},
	{Name: "Block Storage (10GiB)", ListPrice: 2},
})

func spec(forProvider deploio.Obj) deploio.Obj {
	return deploio.Obj{"spec": deploio.Obj{"forProvider": forProvider}}
}

func TestAppPriceCountsReplicas(t *testing.T) {
	app := deploio.Obj{
		"spec":   deploio.Obj{"forProvider": deploio.Obj{"config": deploio.Obj{"size": "Mini"}}},
		"status": deploio.Obj{"atProvider": deploio.Obj{"replicas": float64(3)}},
	}
	if price, ok := list.ForApp(app); !ok || price != 54 {
		t.Errorf("price = %v, %v; want 54", price, ok)
	}
	app["spec"].(deploio.Obj)["forProvider"].(deploio.Obj)["config"].(deploio.Obj)["workerJobs"] = []any{
		deploio.Obj{"name": "sidekiq", "size": "mini"}, deploio.Obj{"name": "mailer"},
	}
	if price, _ := list.ForApp(app); price != 80 {
		t.Errorf("price with a mini and a micro worker = %v, want 80", price)
	}
	// Sizes outside the deplo.io category keep the built-in price.
	if price, _ := list.ForApp(deploio.Obj{}); price != 8 {
		t.Errorf("default micro price = %v, want 8", price)
	}
}

func TestServicePrices(t *testing.T) {
	cases := []struct {
		kind    string
		service deploio.Obj
		want    string
	}{
		{"postgres", spec(deploio.Obj{"machineType": "nine-db-s"}), "CHF 80/mo"},
		{"mysql", spec(deploio.Obj{"singleDBMachineType": "nine-single-db-l"}), "CHF 45.50/mo"},
		{"postgres", spec(deploio.Obj{"machineType": "unknown"}), "-"},
		{"postgresdatabases", spec(nil), "CHF 5/mo"},
		{"cloudvm", spec(deploio.Obj{"machineType": "nine-standard-1", "bootDisk": deploio.Obj{"size": "30Gi"},
			"disks": []any{deploio.Obj{"name": "data", "size": "100Gi"}}}), "CHF 53.70/mo"},
		{"cloudvm", spec(deploio.Obj{"machineType": "nine-custom-1-2"}), "-"},
		{"keyvaluestore", spec(deploio.Obj{"memorySize": "512Mi"}), "CHF 23/mo"},
		{"keyvaluestore", spec(nil), "CHF 20/mo"},
		{"opensearch", spec(nil), "CHF 60/mo"},
		{"bucket", spec(nil), "CHF 0/mo"},
		{"bucket", deploio.Obj{"status": deploio.Obj{"atProvider": deploio.Obj{"bytesUsed": float64(100 << 30)}}},
			"CHF 3.30/mo"},
		{"something", spec(nil), "-"},
	}
	for _, c := range cases {
		if got := Format(list.ForService(c.kind, c.service)); got != c.want {
			t.Errorf("%s: got %q, want %q", c.kind, got, c.want)
		}
	}
}

func TestNoPriceListMeansUnknown(t *testing.T) {
	var none *List
	if got := Format(none.ForApp(deploio.Obj{})); got != "-" {
		t.Errorf("got %q", got)
	}
}
