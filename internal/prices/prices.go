// Package prices estimates monthly prices from the Deploio price list.
package prices

import (
	"encoding/json"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/renuo/deploio-cli/internal/cache"
	"github.com/renuo/deploio-cli/internal/deploio"
)

const apiURL = "https://calculator-api-production.2deb129.deploio.app/product"

type List struct {
	Postgres       map[string]float64 `json:"postgres"`
	MySQL          map[string]float64 `json:"mysql"`
	App            map[string]float64 `json:"app"`
	CloudVM        map[string]float64 `json:"cloudvm"`
	KeyValueStore  float64            `json:"keyvaluestore"`
	OpenSearch     float64            `json:"opensearch"`
	SingleDatabase float64            `json:"single_database"`
	StoragePerGiB  float64            `json:"storage_per_gib"`
	RAMPerGiB      float64            `json:"ram_per_gib"`
	DiskPer10GiB   float64            `json:"disk_per_10gib"`
}

type Product struct {
	Name      string   `json:"name"`
	ListPrice float64  `json:"list_price"`
	CategPath []string `json:"categ_path"`
}

// Fetch returns the price list from the cache (one day) or the API, and nil
// when neither is available.
func Fetch(store *cache.Store) *List {
	var list List
	if store.Get("prices", "v3", 24*time.Hour, &list) {
		return &list
	}
	client := http.Client{Timeout: 10 * time.Second}
	resp, err := client.Get(apiURL)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	var products []Product
	if json.NewDecoder(resp.Body).Decode(&products) != nil {
		return nil
	}
	built := Build(products)
	store.Set("prices", "v3", built)
	return built
}

var (
	postgresProduct = regexp.MustCompile(`^PostgreSQL - (nine-(?:db|single-db)-\S+)`)
	mysqlProduct    = regexp.MustCompile(`^MySQL - (nine-(?:db|single-db)-\S+)`)
	machineProduct  = regexp.MustCompile(`^CloudVM (nine-(?:standard|highmem|highcpu|small)-\d+)$`)
)

func Build(products []Product) *List {
	list := &List{
		Postgres:       map[string]float64{},
		MySQL:          map[string]float64{},
		App:            map[string]float64{"micro": 8, "mini": 16, "standard-1": 32, "standard-2": 58},
		CloudVM:        map[string]float64{},
		KeyValueStore:  15,
		OpenSearch:     60,
		SingleDatabase: 5,
		StoragePerGiB:  0.033,
		RAMPerGiB:      5,
		DiskPer10GiB:   1.6,
	}
	for _, p := range products {
		if m := postgresProduct.FindStringSubmatch(p.Name); m != nil {
			list.Postgres[m[1]] = p.ListPrice
			continue
		}
		if m := mysqlProduct.FindStringSubmatch(p.Name); m != nil {
			list.MySQL[m[1]] = p.ListPrice
			continue
		}
		if m := machineProduct.FindStringSubmatch(p.Name); m != nil {
			list.CloudVM[m[1]] = p.ListPrice
			continue
		}
		switch p.Name {
		case "Object Storage Space (GiB)":
			list.StoragePerGiB = p.ListPrice
		case "Block Storage (10GiB)":
			list.DiskPer10GiB = p.ListPrice
		case "Managed Service: Key-Value Store (Redis compatible)":
			list.KeyValueStore = p.ListPrice
		case "Managed Service: OpenSearch (Elasticsearch compatible)":
			list.OpenSearch = p.ListPrice
		case "Micro", "Mini", "Standard-1", "Standard-2":
			// Only use deplo.io app sizes
			if strings.Contains(strings.Join(p.CategPath, "/"), "deplo") {
				list.App[strings.ToLower(p.Name)] = p.ListPrice
			}
		}
	}
	return list
}

// ForApp is the price of the replicas of an app and of its worker jobs. It
// reports false when the price is unknown.
func (l *List) ForApp(app deploio.Obj) (float64, bool) {
	replicas := deploio.AppReplicas(app)
	if replicas == 0 {
		return 0, l != nil
	}
	return l.ForSizes(deploio.AppSize(app), replicas, deploio.WorkerSizes(app))
}

// ForSizes is the price of replicas of one size and of worker jobs.
func (l *List) ForSizes(size string, replicas int, workers []string) (float64, bool) {
	if l == nil {
		return 0, false
	}
	price, ok := l.App[strings.ToLower(size)]
	if !ok {
		return 0, false
	}
	total := price * float64(replicas)
	for _, worker := range workers {
		total += l.App[strings.ToLower(worker)]
	}
	return total, true
}

func cents(price float64) float64 { return math.Round(price*100) / 100 }

// includedDiskGiB is the disk that the price of a machine type covers.
const includedDiskGiB = 20

// ForService reports false when the price is unknown. kind is the service
// type stored in "_type", like "postgres".
func (l *List) ForService(kind string, service deploio.Obj) (float64, bool) {
	if l == nil {
		return 0, false
	}
	forProvider := deploio.Map(service, "spec", "forProvider")
	switch kind {
	case "postgres", "mysql":
		machine := deploio.First(deploio.Str(forProvider, "machineType"), deploio.Str(forProvider, "singleDBMachineType"))
		table := l.Postgres
		if kind == "mysql" {
			table = l.MySQL
		}
		price, ok := table[machine]
		return price, ok
	case "postgresdatabases", "mysqldatabases":
		return l.SingleDatabase, true
	case "keyvaluestore":
		memory := deploio.Str(forProvider, "memorySize")
		if memory == "" {
			return l.KeyValueStore, true
		}
		return math.Round(l.KeyValueStore + memoryGiB(memory)*l.RAMPerGiB), true
	case "opensearch":
		return l.OpenSearch, true
	case "bucket":
		used, _ := deploio.Int(service, "status", "atProvider", "bytesUsed")
		return cents(float64(used) / (1 << 30) * l.StoragePerGiB), true
	case "cloudvm":
		price, ok := l.CloudVM[deploio.Str(forProvider, "machineType")]
		if !ok {
			return 0, false
		}
		extra := max(0, memoryGiB(deploio.Str(forProvider, "bootDisk", "size"))-includedDiskGiB)
		for _, disk := range deploio.List(forProvider, "disks") {
			extra += memoryGiB(deploio.Str(disk, "size"))
		}
		return cents(price + extra/10*l.DiskPer10GiB), true
	}
	return 0, false
}

var memoryPattern = regexp.MustCompile(`^(\d+(?:\.\d+)?)(Ti|Gi|Mi|Ki)$`)

func memoryGiB(memory string) float64 {
	m := memoryPattern.FindStringSubmatch(memory)
	if m == nil {
		return 0
	}
	value, _ := strconv.ParseFloat(m[1], 64)
	switch m[2] {
	case "Ti":
		return value * 1024
	case "Mi":
		return value / 1024
	case "Ki":
		return value / (1024 * 1024)
	}
	return value
}

// Format prints a price, or "-" when it is unknown.
func Format(price float64, known bool) string {
	if !known {
		return "-"
	}
	return "CHF " + Number(price) + "/mo"
}

func Number(price float64) string {
	if price == math.Trunc(price) {
		return strconv.FormatFloat(price, 'f', 0, 64)
	}
	return strconv.FormatFloat(price, 'f', 2, 64)
}
