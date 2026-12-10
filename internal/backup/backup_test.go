package backup

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/renuo/deploio-cli/internal/deploio"
	"github.com/renuo/deploio-cli/internal/rclone"
	"github.com/renuo/deploio-cli/internal/resolve"
)

type fakeClient struct{ buckets []deploio.Obj }

func (f fakeClient) GetServicesByType(string, string) []deploio.Obj        { return f.buckets }
func (f fakeClient) GetBucketUserAccessKey(string, string) (string, error) { return "key", nil }
func (f fakeClient) GetBucketUserSecretKey(string, string) (string, error) { return "secret", nil }

type fakeBucket struct {
	entries    []rclone.Entry
	downloaded []string
}

func (f *fakeBucket) List(string) ([]rclone.Entry, error) { return f.entries, nil }
func (f *fakeBucket) Download(bucket, object, destination string) error {
	f.downloaded = []string{bucket, object, destination}
	return nil
}

func backupBucket(name string) deploio.Obj {
	return deploio.Obj{"metadata": deploio.Obj{
		"name":   name,
		"labels": deploio.Obj{"nine.ch/controllerKind": "DatabaseBackupSchedule"},
	}}
}

func dedicatedData(kind string, databases ...string) deploio.Obj {
	dbs := deploio.Obj{}
	for _, db := range databases {
		dbs[db] = deploio.Obj{}
	}
	return deploio.Obj{"kind": kind, "status": deploio.Obj{"atProvider": deploio.Obj{"fqdn": "db.example.com", "databases": dbs}}}
}

func dryRun(engine Engine, data deploio.Obj, echoed *[]string) Options {
	return Options{
		Engine: engine, Data: data, Name: "shop-main", DryRun: true,
		Ref:  resolve.Ref{Project: "acme-shop", Name: "main"},
		Echo: func(cmd string) { *echoed = append(*echoed, cmd) },
	}
}

func TestDedicatedPostgres(t *testing.T) {
	var echoed []string
	service, err := For(dryRun(Postgres, dedicatedData("Postgres", "shop"), &echoed))
	if err != nil {
		t.Fatal(err)
	}
	if got := service.DefaultDestination(); got != "./shop-main-latest-backup.zst" {
		t.Errorf("destination = %q", got)
	}
	if err := service.Capture(); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Download("out.zst", ""); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"ssh dbadmin@db.example.com sudo nine-postgresql-backup",
		"rsync -av dbadmin@db.example.com:~/backup/postgresql/latest/customer/shop/shop.zst out.zst",
	}
	if !reflect.DeepEqual(echoed, want) {
		t.Errorf("commands = %q\nwant       %q", echoed, want)
	}
	if _, err := service.Backups(); !errors.Is(err, ErrUnsupported) {
		t.Errorf("listing err = %v, want unsupported", err)
	}
}

func TestDedicatedMysqlNeedsADatabaseNameWhenThereAreSeveral(t *testing.T) {
	var echoed []string
	service, _ := For(dryRun(MySQL, dedicatedData("MySQL", "shop", "blog"), &echoed))

	_, err := service.Download("out", "")
	if err == nil || !strings.Contains(err.Error(), "Databases: blog, shop") {
		t.Fatalf("err = %v, want the list of databases", err)
	}
	if _, err := service.Download("out", "blog"); err != nil {
		t.Fatal(err)
	}
	if want := "rsync -av dbadmin@db.example.com:~/backup/mysql/latest/customer/blog/ out"; echoed[0] != want {
		t.Errorf("command = %q, want %q", echoed[0], want)
	}
}

func TestEconomyListsOwnBackupsNewestFirst(t *testing.T) {
	bucket := &fakeBucket{entries: []rclone.Entry{
		{Name: "PostgresDatabase-abc123-old.sql.zst", ModTime: "2026-01-01T00:00:00Z"},
		{Name: "PostgresDatabase-abc123-new.sql.zst", ModTime: "2026-02-01T00:00:00Z"},
		{Name: "PostgresDatabase-other-new.sql.zst", ModTime: "2026-03-01T00:00:00Z"},
	}}
	service, err := For(Options{
		Engine: Postgres, Name: "shop-main",
		Ref:  resolve.Ref{Project: "acme-shop", Name: "main"},
		Data: deploio.Obj{"kind": "PostgresDatabase", "status": deploio.Obj{"atProvider": deploio.Obj{"name": "abc123"}}},
		Client: fakeClient{buckets: []deploio.Obj{
			backupBucket("postgresdatabase-main-zzzzzzz"),
			backupBucket("postgresdatabase-other-0a1b2c3"),
			backupBucket("postgresdatabase-main-0a1b2c3"),
		}},
		NewBucket: func() (Bucket, error) { return bucket, nil },
	})
	if err != nil {
		t.Fatal(err)
	}

	entry, err := service.Download("out.sql.zst", "")
	if err != nil {
		t.Fatal(err)
	}
	if entry.Name != "PostgresDatabase-abc123-new.sql.zst" {
		t.Errorf("downloaded %q", entry.Name)
	}
	want := []string{"postgresdatabase-main-0a1b2c3", "PostgresDatabase-abc123-new.sql.zst", "out.sql.zst"}
	if !reflect.DeepEqual(bucket.downloaded, want) {
		t.Errorf("download = %v, want %v", bucket.downloaded, want)
	}
	if err := service.Capture(); !errors.Is(err, ErrUnsupported) || !strings.Contains(Message(err), "economy-tier") {
		t.Errorf("capture err = %v", err)
	}
}

func TestEconomyWithoutBucket(t *testing.T) {
	service, _ := For(Options{
		Engine: MySQL, Name: "shop-main", Ref: resolve.Ref{Project: "acme-shop", Name: "main"},
		Data: deploio.Obj{"kind": "MySQLDatabase"}, Client: fakeClient{},
	})
	if _, err := service.Backups(); err == nil || !strings.Contains(err.Error(), "No backup bucket found for 'acme-shop-main'") {
		t.Fatalf("err = %v", err)
	}
}

func TestUnknownKind(t *testing.T) {
	_, err := For(Options{Engine: Postgres, Data: deploio.Obj{"kind": "Redis"}})
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("err = %v", err)
	}
}
