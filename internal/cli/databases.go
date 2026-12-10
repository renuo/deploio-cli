package cli

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/renuo/deploio-cli/internal/backup"
	"github.com/renuo/deploio-cli/internal/deploio"
	"github.com/renuo/deploio-cli/internal/resolve"
	"github.com/renuo/deploio-cli/internal/ui"
)

// database describes one database engine for the pg and mysql commands.
type database struct {
	command string
	label   string
	hint    string
	backup  backup.Engine
	all     func(*deploio.Client) ([]deploio.Obj, error)
	get     func(c *deploio.Client, project, name string) (deploio.Obj, error)
}

var postgres = database{
	command: "pg",
	label:   "PostgreSQL",
	hint:    "Run 'deploio pg' to see available Postgres databases.",
	backup:  backup.Postgres,
	all:     (*deploio.Client).GetAllPgDatabases,
	get:     (*deploio.Client).GetPgDatabase,
}

var mysql = database{
	command: "mysql",
	label:   "MySQL",
	hint:    "Run 'deploio mysql' to see available MySQL databases.",
	backup:  backup.MySQL,
	all:     (*deploio.Client).GetAllMysqlDatabases,
	get:     (*deploio.Client).GetMysqlDatabase,
}

func newDatabase(e *env, db database) *cobra.Command {
	complete := completeFirstArg(completeDatabases(db))

	list := &cobra.Command{
		Use:   "list",
		Short: "List all " + db.label + " databases",
		Args:  cobra.NoArgs,
		RunE:  func(*cobra.Command, []string) error { return e.listDatabases(db) },
	}
	cmd := group(db.command, db.label+" database management commands", list, nil)
	cmd.PersistentFlags().BoolVar(&e.json, "json", false, "Output as JSON")

	cmd.AddCommand(&cobra.Command{
		Use:               "info NAME",
		Short:             "Show " + db.label + " database details",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: complete,
		RunE:              func(_ *cobra.Command, args []string) error { return e.databaseInfo(db, args[0]) },
	})

	backups := &cobra.Command{Use: "backups", Short: "Manage " + db.label + " database backups"}
	var output, dbName string
	download := &cobra.Command{
		Use:               "download NAME",
		Short:             "Download the latest backup for the specified " + db.label + " database instance",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: complete,
		RunE: func(_ *cobra.Command, args []string) error {
			service, err := e.backupService(db, args[0])
			if err != nil {
				return failBackup(err)
			}
			destination := output
			if destination == "" {
				destination = service.DefaultDestination()
			}
			entry, err := service.Download(destination, dbName)
			if err != nil {
				return failBackup(err)
			}
			// Only the economy tier knows when its backup was taken.
			if entry != nil {
				ui.Success("Downloaded backup from " + localTime(entry.ModTime) + " to " + destination)
			} else {
				ui.Success("Downloaded backup to " + destination)
			}
			return nil
		},
	}
	download.Flags().StringVar(&output, "output", "", "Output file path (defaults to current directory with auto-generated name)")
	download.Flags().StringVar(&dbName, "db_name", "", "If there are multiple DBs, specify which one to download the backup for")

	backups.AddCommand(
		&cobra.Command{
			Use:               "capture NAME",
			Short:             "Capture a new backup for the specified " + db.label + " database",
			Args:              cobra.ExactArgs(1),
			ValidArgsFunction: complete,
			RunE: func(_ *cobra.Command, args []string) error {
				service, err := e.backupService(db, args[0])
				if err == nil {
					err = service.Capture()
				}
				return failBackup(err)
			},
		},
		&cobra.Command{
			Use:               "list NAME",
			Short:             "List the available backups for the specified " + db.label + " database",
			Args:              cobra.ExactArgs(1),
			ValidArgsFunction: complete,
			RunE: func(_ *cobra.Command, args []string) error {
				service, err := e.backupService(db, args[0])
				if err != nil {
					return failBackup(err)
				}
				entries, err := service.Backups()
				if err != nil {
					return failBackup(err)
				}
				if len(entries) == 0 {
					ui.Warning("No backups found for '" + args[0] + "'")
					return nil
				}
				rows := make([][]string, len(entries))
				for i, entry := range entries {
					rows[i] = []string{localTime(entry.ModTime), formatSize(entry.Size), entry.Name}
				}
				ui.Table(rows, []string{"DATE", "SIZE", "NAME"})
				ui.Footer(plural(len(entries), "backup"), "newest first")
				return nil
			},
		},
		download,
	)
	cmd.AddCommand(backups)
	return cmd
}

func failBackup(err error) error {
	if err == nil {
		return nil
	}
	return fail(backup.Message(err))
}

func (e *env) databaseIndex(db database) (resolve.Index, []deploio.Obj, error) {
	databases, err := load("Loading databases", func() ([]deploio.Obj, error) { return db.all(e.client) })
	if err != nil {
		return nil, nil, err
	}
	items := make([]resolve.Item, len(databases))
	for i, d := range databases {
		items[i] = resolve.Item{Namespace: deploio.Str(d, "metadata", "namespace"), Name: deploio.Str(d, "metadata", "name")}
	}
	return resolve.NewIndex(e.client.CurrentOrg(), items), databases, nil
}

func (e *env) resolveDatabase(db database, name string) (resolve.Ref, deploio.Obj, error) {
	index, _, err := e.databaseIndex(db)
	if err != nil {
		return resolve.Ref{}, nil, err
	}
	ref, err := index.Lookup(name, "Database", db.hint)
	if err != nil {
		return resolve.Ref{}, nil, err
	}
	data, err := db.get(e.client, ref.Project, ref.Name)
	if err != nil {
		return resolve.Ref{}, nil, err
	}
	if data == nil {
		return resolve.Ref{}, nil, fmt.Errorf("Could not read database '%s'.", ref.FullName())
	}
	return ref, data, nil
}

func (e *env) backupService(db database, name string) (backup.Service, error) {
	if err := e.setup(); err != nil {
		return nil, err
	}
	ref, data, err := e.resolveDatabase(db, name)
	if err != nil {
		return nil, err
	}
	return backup.For(backup.Options{
		Engine: db.backup,
		Ref:    ref,
		Data:   data,
		Name:   name,
		DryRun: e.dryRun,
		Echo:   ui.Command,
		Client: e.client,
	})
}

func (e *env) listDatabases(db database) error {
	if err := e.setup(); err != nil {
		return err
	}
	databases, err := load("Loading databases", func() ([]deploio.Obj, error) { return db.all(e.client) })
	if err != nil {
		return err
	}
	if e.json {
		return printJSONList(databases)
	}
	if len(databases) == 0 {
		ui.Warning("No " + db.label + " databases found")
		return nil
	}
	org := e.client.CurrentOrg()
	rows := make([][]string, len(databases))
	for i, d := range databases {
		namespace := deploio.Str(d, "metadata", "namespace")
		rows[i] = []string{
			resolve.ShortName(org, namespace, deploio.Str(d, "metadata", "name")),
			ui.Dim(resolve.ProjectFromNamespace(org, namespace)),
			ui.Presence(deploio.Str(d, "kind"), "-"),
			ui.Presence(deploio.Str(d, "spec", "forProvider", "version"), "?"),
			ready(d),
		}
	}
	ui.Table(rows, []string{"NAME", "PROJECT", "KIND", "VERSION", "STATUS"})
	ui.Footer(plural(len(databases), "database"))
	return nil
}

func (e *env) databaseInfo(db database, name string) error {
	if err := e.setup(); err != nil {
		return err
	}
	ref, data, err := e.resolveDatabase(db, name)
	if err != nil {
		return err
	}
	if e.json {
		return printJSON(data)
	}

	forProvider := deploio.Map(data, "spec", "forProvider")
	atProvider := deploio.Map(data, "status", "atProvider")
	dash := func(value string) string { return ui.Presence(value, "-") }

	ui.Title(ref.FullName(), db.label+" database")

	ui.Header("General")
	ui.Table([][]string{
		{"Name", dash(deploio.Str(data, "metadata", "name"))},
		{"Project", dash(deploio.Str(data, "metadata", "namespace"))},
		{"Kind", dash(deploio.Str(data, "kind"))},
		{"Version", ui.Presence(deploio.Str(forProvider, "version"), "?")},
		{"FQDN", dash(deploio.Str(atProvider, "fqdn"))},
		{"Size", dash(deploio.Str(atProvider, "size"))},
	}, nil)

	ui.Header("Status")
	ui.Table([][]string{
		{"Ready", condition(data, "Ready")},
		{"Synced", condition(data, "Synced")},
	}, nil)

	if _, ok := forProvider["allowedCIDRs"].([]any); ok {
		ui.Header("Access")
		ui.Table([][]string{{"Allowed CIDRs", strings.Join(deploio.Strings(forProvider, "allowedCIDRs"), ", ")}}, nil)
		ui.Header("SSH Keys")
		for _, key := range deploio.Strings(forProvider, "sshKeys") {
			ui.Line("  " + ui.Truncate(key, 100))
		}
	}
	return nil
}

func formatSize(bytes int64) string {
	units := []string{"B", "KiB", "MiB", "GiB", "TiB"}
	size := float64(bytes)
	unit := 0
	for size >= 1024 && unit < len(units)-1 {
		size /= 1024
		unit++
	}
	if unit == 0 {
		return strconv.FormatInt(bytes, 10) + " B"
	}
	return fmt.Sprintf("%.1f %s", size, units[unit])
}

func localTime(value string) string {
	t, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return value
	}
	return t.Local().Format("2006-01-02 15:04")
}
