package main

import (
	"bytes"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestCLIErrorExit(t *testing.T) {
	var stderr bytes.Buffer
	var codes []int
	runCLI([]string{"--db"}, &stderr, func(code int) { codes = append(codes, code) })
	if !reflect.DeepEqual(codes, []int{1}) || stderr.String() != "cssh: --db needs a path\n" {
		t.Fatalf("exit codes %v, stderr %q", codes, stderr.String())
	}
}

func TestDefaultPaths(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CSSH_DB", "")
	t.Setenv("CSSH_RUNNER", "")
	unavailable := errors.New("lookup failed")
	fail := func() (string, error) { return "", unavailable }
	exe := func() (string, error) { return filepath.Join(dir, "cssh"), nil }
	home := func() (string, error) { return dir, nil }

	if err := runWithPaths(nil, fail, home); !errors.Is(err, unavailable) || !strings.Contains(err.Error(), "database") {
		t.Fatalf("executable lookup error: %v", err)
	}
	if err := runWithPaths(nil, exe, fail); !errors.Is(err, unavailable) || !strings.Contains(err.Error(), "launcher") {
		t.Fatalf("home lookup error: %v", err)
	}
	path := filepath.Join(dir, "cssh.db")
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("failed startup created a database")
	}
	if err := runWithPaths([]string{"host", "add", "sample"}, exe, home); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("expected a database beside the executable: %v", err)
	}
	// Both paths are explicit. Even if the OS cannot find either default,
	// the existing inventory should still be accessible.
	args := []string{"--db", path, "--launcher", filepath.Join(dir, "unused"), "host", "show", "sample"}
	if err := runWithPaths(args, fail, fail); err != nil {
		t.Fatal(err)
	}
}

func TestMissingWorkingDirectory(t *testing.T) {
	// Reproduce starting a command after its working directory disappears.
	// Use a newly created empty directory and restore the process cwd on exit.
	original, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	f, _ := mockTmux(t)
	dir := filepath.Join(f.dir, "disappearing")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := os.Chdir(original); err != nil {
			t.Fatal(err)
		}
	}()
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	if db, err := openDB("relative.db"); err == nil {
		db.Close()
		t.Error("opened a relative database with no working directory")
	}
	if inv := completionInventory("relative.db", nil, nil); len(inv.Hosts) != 0 {
		t.Error("completed a relative database with no working directory")
	}
	if _, err := f.saveOutput("export", "relative.csv", time.Now()); err == nil {
		t.Error("created a relative export with no working directory")
	}
	// The executable is reachable via the parent, but tmux needs its
	// absolute path because the server may have another working directory.
	f.tmux.program = "../ssh"
	if err := f.launch([]Host{{Name: "test"}}); err == nil {
		t.Error("launched with an unresolved relative SSH program")
	}
}

func TestExportNameCollision(t *testing.T) {
	fixture := setup(t)
	dir := t.TempDir()
	now := time.Date(2026, 12, 16, 16, 45, 55, 0, time.UTC)
	for _, suffix := range []string{"", "-2", "-3"} {
		path, err := fixture.saveOutput("export", dir, now)
		if err != nil {
			t.Fatal(err)
		}
		if want := filepath.Join(dir, "cssh-20261216-164555"+suffix+".csv"); path != want {
			t.Fatalf("got %q, want %q", path, want)
		}
	}
}

func TestDatabaseStartupErrors(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	t.Run("close failure", func(t *testing.T) {
		closedFile := func(name string, flags int, mode os.FileMode) (*os.File, error) {
			f, err := os.OpenFile(name, flags, mode)
			if err != nil {
				t.Fatal(err)
			}
			if err = f.Close(); err != nil {
				t.Fatal(err)
			}
			return f, nil
		}
		db, err := openDBWith(path, closedFile, sql.Open)
		if db != nil || !errors.Is(err, os.ErrClosed) {
			t.Fatalf("wanted a file close error, got %v", err)
		}
	})
	t.Run("driver failure", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "driver.db")
		unavailable := errors.New("driver unavailable")
		fail := func(string, string) (*sql.DB, error) { return nil, unavailable }
		if db, err := openDBWith(path, os.OpenFile, fail); db != nil || !errors.Is(err, unavailable) {
			t.Fatalf("wanted driver error, got %v", err)
		}
	})
	t.Run("invalid database", func(t *testing.T) {
		data := bytes.Repeat([]byte("not a database"), 100)
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		if db, err := openDB(path); db != nil || err == nil {
			t.Fatal("accepted a non-SQLite file")
		}
		if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, data) {
			t.Fatal("failed schema creation changed the original file")
		}
	})
}

// Temporary views shadow the fixture tables on its one SQLite connection.
// This models malformed rows without altering any stored inventory data.
func TestUnreadableInventory(t *testing.T) {
	for _, tc := range []struct{ name, view, want string }{
		{"missing column", "hosts AS SELECT id FROM main.hosts", "no such column"},
		{"invalid host", "hosts AS SELECT id,name,ip,username,'bad' AS port,description,customer,location FROM main.hosts", "port"},
		{"invalid group", "groups AS SELECT id,name,shortcut,aliases,description,'bad' AS exclude_all FROM main.groups", "exclude_all"},
		{"invalid membership", "memberships AS SELECT 'bad' AS host_id,group_id FROM main.memberships", "host_id"},
		{"missing host", "memberships AS SELECT 999 AS host_id,group_id FROM main.memberships", "missing host ID 999"},
		{"missing group", "memberships AS SELECT host_id,999 AS group_id FROM main.memberships", "reading membership"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setup(t)
			f.run("group", "add", "blue")
			f.run("host", "add", "example", "--groups", "blue")
			if _, err := f.db.Exec("CREATE TEMP VIEW " + tc.view); err != nil {
				t.Fatal(err)
			}
			// A read failure must block both launching and writes.
			for _, args := range [][]string{{"--all"}, {"host", "add", "other"}} {
				f.output.Reset()
				err := f.dispatch(args)
				if err == nil || !strings.Contains(err.Error(), tc.want) || f.output.Len() != 0 {
					t.Fatalf("%q: error %v, output %q", args, err, f.output.String())
				}
			}
			var count int
			if err := f.db.QueryRow("SELECT count(*) FROM main.hosts").Scan(&count); err != nil || count != 1 {
				t.Fatalf("original table has %d hosts, error %v", count, err)
			}
		})
	}
}

func TestIgnoredHostInsert(t *testing.T) {
	f := setup(t)
	f.run("group", "add", "green")
	f.run("host", "add", "original")
	before := f.inventory()
	if _, err := f.db.Exec("CREATE TEMP TRIGGER ignore_host BEFORE INSERT ON hosts BEGIN SELECT RAISE(IGNORE); END"); err != nil {
		t.Fatal(err)
	}
	err := f.dispatch([]string{"host", "add", "newhost", "--groups", "green"})
	if !errors.Is(err, sql.ErrNoRows) || !reflect.DeepEqual(f.inventory(), before) {
		t.Fatalf("ignored insert should leave the original host unchanged, error %v", err)
	}
}

func TestGroupImportRollback(t *testing.T) {
	f := setup(t)
	f.run("group", "add", "blue")
	f.run("host", "add", "existing", "--groups", "blue")
	before := f.inventory()
	path := filepath.Join(f.dir, "replacement.csv")
	if err := os.WriteFile(path, []byte("hostname,red,green\n@exclude_from_all,,\nother,y,y\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec("CREATE TEMP TRIGGER reject_group BEFORE INSERT ON groups WHEN NEW.name='green' BEGIN SELECT RAISE(ABORT,'test group failure'); END"); err != nil {
		t.Fatal(err)
	}
	err := f.dispatch([]string{"import", path, "--replace"})
	if err == nil || !strings.Contains(err.Error(), "test group failure") {
		t.Fatalf("expected group insertion failure, got %v", err)
	}
	if !reflect.DeepEqual(before, f.inventory()) {
		t.Fatal("failed group import changed the previous hosts, groups or memberships")
	}
}
