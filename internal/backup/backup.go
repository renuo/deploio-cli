// Package backup captures, lists and downloads database backups.
//
// Nine has two tiers and the naming is confusing, but it follows the API
// resources: the dedicated tier (kind Postgres / MySQL) is a whole server we
// reach over SSH, the economy tier (kind PostgresDatabase / MySQLDatabase)
// is a database on a shared server whose backups land in a bucket.
package backup

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strings"

	"github.com/renuo/deploio-cli/internal/deploio"
	"github.com/renuo/deploio-cli/internal/rclone"
	"github.com/renuo/deploio-cli/internal/resolve"
)

// Engine holds what differs between PostgreSQL and MySQL.
type Engine struct {
	Label         string // "PostgreSQL"
	Command       string // "pg"
	DedicatedKind string
	EconomyKind   string
	// CaptureCommand runs on the database server.
	CaptureCommand []string
	// RemotePath is the rsync source for a database on the server.
	RemotePath func(db string) string
	// DedicatedExtension is added to the default download destination.
	DedicatedExtension string
	// FailOnDownloadError stops when rsync fails.
	FailOnDownloadError bool
}

var Postgres = Engine{
	Label:              "PostgreSQL",
	Command:            "pg",
	DedicatedKind:      "Postgres",
	EconomyKind:        "PostgresDatabase",
	CaptureCommand:     []string{"sudo nine-postgresql-backup"},
	RemotePath:         func(db string) string { return "~/backup/postgresql/latest/customer/" + db + "/" + db + ".zst" },
	DedicatedExtension: ".zst",
}

var MySQL = Engine{
	Label:               "MySQL",
	Command:             "mysql",
	DedicatedKind:       "MySQL",
	EconomyKind:         "MySQLDatabase",
	CaptureCommand:      []string{"sudo", "nine-mysql-backup"},
	RemotePath:          func(db string) string { return "~/backup/mysql/latest/customer/" + db + "/" },
	FailOnDownloadError: true,
}

var ErrUnsupported = errors.New("unsupported backup operation")

func unsupported(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrUnsupported}, args...)...)
}

// Message returns the text of an error without the "unsupported" prefix.
func Message(err error) string {
	return strings.TrimPrefix(err.Error(), ErrUnsupported.Error()+": ")
}

type Service interface {
	DefaultDestination() string
	Backups() ([]rclone.Entry, error)
	Capture() error
	// Download returns the backup it fetched when that is known.
	Download(destination, dbName string) (*rclone.Entry, error)
}

// Lister is the part of the API client the economy tier needs.
type Lister interface {
	GetServicesByType(kind, project string) []deploio.Obj
	GetBucketUserAccessKey(name, project string) (string, error)
	GetBucketUserSecretKey(name, project string) (string, error)
}

// Bucket lists and downloads objects; rclone.Client in production.
type Bucket interface {
	List(bucket string) ([]rclone.Entry, error)
	Download(bucket, object, destination string) error
}

type Options struct {
	Engine Engine
	Ref    resolve.Ref
	Data   deploio.Obj
	// Name is what the user typed, used for hints in messages.
	Name   string
	DryRun bool
	Echo   func(cmd string)
	Client Lister
	// NewBucket overrides how the bucket client is built, for tests.
	NewBucket func() (Bucket, error)
}

// For picks the service for the kind of database in opts.Data.
func For(opts Options) (Service, error) {
	switch deploio.Str(opts.Data, "kind") {
	case opts.Engine.DedicatedKind:
		return &dedicated{opts}, nil
	case opts.Engine.EconomyKind:
		return &economy{Options: opts}, nil
	}
	return nil, unsupported("Backups are not supported for databases of kind '%s'.", deploio.Str(opts.Data, "kind"))
}

// Dedicated tier

type dedicated struct{ Options }

func (d *dedicated) DefaultDestination() string {
	return "./" + d.Name + "-latest-backup" + d.Engine.DedicatedExtension
}

func (d *dedicated) Backups() ([]rclone.Entry, error) {
	return nil, unsupported(
		"Listing backups is not yet supported for dedicated %s instances; Feel free to implement it!\n"+
			"Use 'deploio %s backups download %s' to fetch it.", d.Engine.Label, d.Engine.Command, d.Name)
}

func (d *dedicated) Capture() error {
	fqdn, err := d.fqdn()
	if err != nil {
		return err
	}
	d.run(append([]string{"ssh", "dbadmin@" + fqdn}, d.Engine.CaptureCommand...))
	return nil
}

func (d *dedicated) Download(destination, dbName string) (*rclone.Entry, error) {
	name, err := d.databaseName(dbName)
	if err != nil {
		return nil, err
	}
	fqdn, err := d.fqdn()
	if err != nil {
		return nil, err
	}
	ok := d.run([]string{"rsync", "-av", "dbadmin@" + fqdn + ":" + d.Engine.RemotePath(name), destination})
	if !ok && d.Engine.FailOnDownloadError {
		return nil, fmt.Errorf("Failed to download %s backup for database '%s'.", d.Engine.Label, name)
	}
	return nil, nil
}

func (d *dedicated) run(cmd []string) bool {
	d.Echo(strings.Join(cmd, " "))
	if d.DryRun {
		return true
	}
	c := exec.Command(cmd[0], cmd[1:]...)
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	return c.Run() == nil
}

func (d *dedicated) databaseName(dbName string) (string, error) {
	var databases []string
	for name := range deploio.Map(d.Data, "status", "atProvider", "databases") {
		if strings.TrimSpace(name) != "" {
			databases = append(databases, name)
		}
	}
	sort.Strings(databases)

	switch {
	case len(databases) == 0:
		return "", fmt.Errorf("No databases found in %s instance; cannot download backup.", d.Engine.Label)
	case dbName != "":
		return dbName, nil
	case len(databases) > 1:
		return "", fmt.Errorf("Multiple databases found in %s instance\nDatabases: %s\n"+
			"Please specify the database name using the --db_name option.",
			d.Engine.Label, strings.Join(databases, ", "))
	}
	return databases[0], nil
}

func (d *dedicated) fqdn() (string, error) {
	fqdn := deploio.Str(d.Data, "status", "atProvider", "fqdn")
	if fqdn == "" {
		return "", errors.New("Database FQDN not found; cannot reach the database server.")
	}
	return fqdn, nil
}

// Economy tier

type economy struct {
	Options
	bucket  deploio.Obj
	client  Bucket
	backups []rclone.Entry
	listed  bool
}

func (e *economy) DefaultDestination() string {
	return "./" + e.Name + "-latest-backup.sql.zst"
}

// Nine takes these backups on a schedule and there is no way to trigger one.
func (e *economy) Capture() error {
	return unsupported("'%s' is an economy-tier database. Those are backed up automatically "+
		"on their configured schedule and cannot be captured manually.\n"+
		"Use 'deploio %s backups list %s' to see the available backups.",
		e.Ref.FullName(), e.Engine.Command, e.Name)
}

// Backups returns the backups of this database, newest first.
func (e *economy) Backups() ([]rclone.Entry, error) {
	if e.listed {
		return e.backups, nil
	}
	bucket, err := e.findBucket()
	if err != nil {
		return nil, err
	}
	client, err := e.bucketClient()
	if err != nil {
		return nil, err
	}
	entries, err := client.List(deploio.Str(bucket, "metadata", "name"))
	if err != nil {
		return nil, err
	}

	instance := deploio.Str(e.Data, "status", "atProvider", "name")
	prefix := e.Engine.EconomyKind + "-" + instance + "-"
	var own []rclone.Entry
	for _, entry := range entries {
		if instance == "" || strings.HasPrefix(entry.Name, prefix) {
			own = append(own, entry)
		}
	}
	sort.SliceStable(own, func(i, j int) bool { return own[i].ModTime > own[j].ModTime })
	e.backups, e.listed = own, true
	return own, nil
}

func (e *economy) Download(destination, _ string) (*rclone.Entry, error) {
	backups, err := e.Backups()
	if err != nil {
		return nil, err
	}
	bucketName := deploio.Str(e.bucket, "metadata", "name")
	if len(backups) == 0 {
		return nil, fmt.Errorf("No backups found for '%s' in bucket '%s'.", e.Ref.FullName(), bucketName)
	}
	if err := e.client.Download(bucketName, backups[0].Name, destination); err != nil {
		return nil, err
	}
	return &backups[0], nil
}

// The database resource holds no reference to its backup bucket, so the
// bucket is matched by name.
func (e *economy) findBucket() (deploio.Obj, error) {
	if e.bucket != nil {
		return e.bucket, nil
	}
	pattern := regexp.MustCompile(
		"^" + strings.ToLower(e.Engine.EconomyKind) + "-" + regexp.QuoteMeta(e.Ref.Name) + "-[0-9a-f]{7}$")
	for _, bucket := range e.Client.GetServicesByType("bucket", e.Ref.Project) {
		if deploio.Str(bucket, "metadata", "labels", "nine.ch/controllerKind") == "DatabaseBackupSchedule" &&
			pattern.MatchString(deploio.Str(bucket, "metadata", "name")) {
			e.bucket = bucket
			return bucket, nil
		}
	}
	return nil, fmt.Errorf("No backup bucket found for '%s'. Check that backups are enabled for this database "+
		"(spec.forProvider.backupSchedule).", e.Ref.FullName())
}

func (e *economy) bucketClient() (Bucket, error) {
	if e.client != nil {
		return e.client, nil
	}
	build := e.NewBucket
	if build == nil {
		build = e.rcloneClient
	}
	client, err := build()
	if err != nil {
		return nil, err
	}
	e.client = client
	return client, nil
}

func (e *economy) rcloneClient() (Bucket, error) {
	bucketName := deploio.Str(e.bucket, "metadata", "name")
	endpoint := deploio.Str(e.bucket, "status", "atProvider", "endpoint")
	if endpoint == "" {
		return nil, fmt.Errorf("Backup bucket '%s' has no endpoint; cannot access backups.", bucketName)
	}
	accessKey, err := e.Client.GetBucketUserAccessKey(bucketName, e.Ref.Project)
	if err != nil {
		return nil, err
	}
	secretKey, err := e.Client.GetBucketUserSecretKey(bucketName, e.Ref.Project)
	if err != nil {
		return nil, err
	}
	client := &rclone.Client{
		Endpoint:  "https://" + endpoint,
		AccessKey: accessKey,
		SecretKey: secretKey,
		DryRun:    e.DryRun,
		Echo:      e.Echo,
	}
	if !e.DryRun {
		if err := client.CheckRequirements(); err != nil {
			return nil, err
		}
	}
	return client, nil
}
