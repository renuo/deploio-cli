package dbconsole

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"
)

const connectTimeout = 5 * time.Second

type Database struct {
	Client   string
	Host     string
	Port     string
	User     string
	Password string
	Name     string
}

func Parse(databaseURL string) (Database, error) {
	u, err := url.Parse(databaseURL)
	if err != nil || u.Hostname() == "" {
		return Database{}, errors.New("DATABASE_URL is not a valid database URL.")
	}
	db := Database{Host: u.Hostname(), Port: u.Port(), User: u.User.Username(), Name: strings.TrimPrefix(u.Path, "/")}
	db.Password, _ = u.User.Password()

	port := ""
	switch u.Scheme {
	case "postgres", "postgresql", "postgis":
		db.Client, port = "psql", "5432"
	case "mysql", "mysql2", "trilogy":
		db.Client, port = "mysql", "3306"
	default:
		return Database{}, fmt.Errorf("Databases of type '%s' are not supported, only PostgreSQL and MySQL.", u.Scheme)
	}
	if db.Port == "" {
		db.Port = port
	}
	return db, nil
}

func (db Database) address() string { return net.JoinHostPort(db.Host, db.Port) }

func (db Database) String() string { return db.address() + "/" + db.Name }

func (db Database) CheckRequirements() error {
	if _, err := exec.LookPath(db.Client); err != nil {
		install := map[string]string{"psql": "brew install postgresql", "mysql": "brew install mysql"}
		return fmt.Errorf("%s not found. Please install it: %s", db.Client, install[db.Client])
	}
	return nil
}

func (db Database) CheckReachable() error {
	conn, err := net.DialTimeout("tcp", db.address(), connectTimeout)
	if err != nil {
		return fmt.Errorf("Cannot reach the database server %s.\n"+
			"A dedicated database only accepts connections from its allowed CIDRs. Check that your IP is one of them.",
			db.address())
	}
	return conn.Close()
}

func (db Database) Command(args []string) (cmd *exec.Cmd, cleanup func(), err error) {
	if db.Client == "mysql" {
		return db.mysql(args)
	}
	uri := url.URL{Scheme: "postgresql", Host: db.address(), Path: "/" + db.Name, RawQuery: "sslmode=require"}
	if db.User != "" {
		uri.User = url.User(db.User)
	}
	cmd = exec.Command(db.Client, append([]string{"--dbname=" + uri.String()}, args...)...)
	cmd.Env = append(os.Environ(), "PGPASSWORD="+db.Password)
	return cmd, func() {}, nil
}

func (db Database) mysql(args []string) (*exec.Cmd, func(), error) {
	file, err := os.CreateTemp("", "deploio-*.cnf")
	if err != nil {
		return nil, nil, err
	}
	cleanup := func() { _ = os.Remove(file.Name()) }
	_, err = fmt.Fprintf(file, "[client]\nuser=%s\npassword=%s\n", quote(db.User), quote(db.Password))
	if err := errors.Join(err, file.Close()); err != nil {
		cleanup()
		return nil, nil, err
	}
	options := []string{"--defaults-extra-file=" + file.Name(), "--host=" + db.Host, "--port=" + db.Port, "--ssl-mode=REQUIRED"}
	if db.Name != "" {
		options = append(options, "--database="+db.Name)
	}
	return exec.Command(db.Client, append(options, args...)...), cleanup, nil
}

func quote(value string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(value) + `"`
}
