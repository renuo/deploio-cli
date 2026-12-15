package dbconsole

import (
	"os"
	"slices"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	for url, want := range map[string]Database{
		"postgres://main:p%40ss@db.example.com/main?pool=5": {"psql", "db.example.com", "5432", "main", "p@ss", "main"},
		"postgresql://u:pw@db.example.com:6432/app":         {"psql", "db.example.com", "6432", "u", "pw", "app"},
		"mysql2://u:pw@db.example.com/app":                  {"mysql", "db.example.com", "3306", "u", "pw", "app"},
	} {
		got, err := Parse(url)
		if err != nil || got != want {
			t.Errorf("Parse(%q) = %+v, %v, want %+v", url, got, err, want)
		}
	}
}

func TestParseErrorsHideThePassword(t *testing.T) {
	for url, want := range map[string]string{
		"postgres://u:s3cret%zz@db.example.com/app": "not a valid database URL",
		"s3cret":                            "not a valid database URL",
		"redis://:s3cret@cache.example.com": "'redis' are not supported",
	} {
		_, err := Parse(url)
		if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "s3cret") {
			t.Errorf("Parse(%q): %v", url, err)
		}
	}
}

func TestPostgresCommand(t *testing.T) {
	db := Database{"psql", "db.example.com", "5432", "main", "s3cret", "main"}
	cmd, cleanup, err := db.Command([]string{"-c", "select 1"})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	want := []string{"psql", "--dbname=postgresql://main@db.example.com:5432/main?sslmode=require", "-c", "select 1"}
	if !slices.Equal(cmd.Args, want) {
		t.Errorf("args = %q, want %q", cmd.Args, want)
	}
	if !slices.Contains(cmd.Env, "PGPASSWORD=s3cret") {
		t.Error("PGPASSWORD is not set")
	}
}

func TestMySQLCommand(t *testing.T) {
	db := Database{"mysql", "db.example.com", "3306", "main", `s3"cr\et`, "main"}
	cmd, cleanup, err := db.Command([]string{"--batch"})
	if err != nil {
		t.Fatal(err)
	}
	path, ok := strings.CutPrefix(cmd.Args[1], "--defaults-extra-file=")
	if !ok {
		t.Fatalf("args = %q", cmd.Args)
	}
	want := []string{"--host=db.example.com", "--port=3306", "--ssl-mode=REQUIRED", "--database=main", "--batch"}
	if !slices.Equal(cmd.Args[2:], want) {
		t.Errorf("args = %q, want %q", cmd.Args[2:], want)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(content), "[client]\nuser=\"main\"\npassword=\"s3\\\"cr\\\\et\"\n"; got != want {
		t.Errorf("option file = %q, want %q", got, want)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v", info.Mode())
	}
	cleanup()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Error("the option file is still there")
	}
}
