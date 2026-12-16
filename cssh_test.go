package main

import (
	"bufio"
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

type fixture struct {
	t *testing.T
	*app
	output *bytes.Buffer
	dir    string
}

func setup(t *testing.T) *fixture {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "test database.db")
	db, err := openDB(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	out := &bytes.Buffer{}
	launcher := filepath.Join(dir, "mock launcher")
	if err := os.WriteFile(launcher, []byte("#!/bin/sh\nprintf 'arg=%s\\n' \"$@\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	return &fixture{t, &app{db: db, path: path, launcher: launcher, out: out}, out, dir}
}

func (f *fixture) run(args ...string) string {
	f.t.Helper()
	f.output.Reset()
	if err := f.dispatch(args); err != nil {
		f.t.Fatalf("%v: %v", args, err)
	}
	return f.output.String()
}

func (f *fixture) reject(args ...string) {
	f.t.Helper()
	f.output.Reset()
	if err := f.dispatch(args); err == nil || strings.Contains(f.output.String(), "arg=") {
		f.t.Fatalf("did not reject %v: %s", args, f.output)
	}
}

func (f *fixture) check(want string, args ...string) {
	f.t.Helper()
	if got := f.run(args...); got != want {
		f.t.Fatalf("%v: got %q, want %q", args, got, want)
	}
}

// Check the host column of a filtered table independently of optional fields.
func (f *fixture) checkListed(want string, args ...string) {
	f.t.Helper()
	table := f.run(args...)
	heading, rest, _ := strings.Cut(table, "\n")
	if strings.Contains(heading, "excluded from -a / --all") {
		table = rest
	}
	if want == "" {
		if table != "(no hosts)\n" {
			f.t.Fatalf("%q: expected no hosts, got %s", args, table)
		}
		return
	}
	header, body, _ := strings.Cut(table, "\n")
	var names strings.Builder
	for _, line := range strings.Split(strings.TrimSuffix(body, "\n"), "\n") {
		name, _, _ := strings.Cut(line, " ")
		names.WriteString(name + "\n")
	}
	if !strings.HasPrefix(header, "HOST ") || names.String() != want {
		f.t.Fatalf("%q: wanted hosts %q in table\n%s", args, want, table)
	}
}

func (f *fixture) inventory() Inventory {
	f.t.Helper()
	inv, err := snapshot(f.db)
	if err != nil {
		f.t.Fatal(err)
	}
	return inv
}

func TestSelection(t *testing.T) {
	f := setup(t)
	f.run("group", "add", "alpha", "-s", "x", "--aliases", "first,one")
	f.run("group", "add", "beta", "--short", "b")
	f.run("group", "add", "router", "--exclude-from-all")
	f.run("host", "add", "shared", "--groups", "alpha,beta")
	f.run("host", "add", "second", "--groups", "beta,router")
	f.run("host", "add", "third", "--groups", "alpha")
	f.run("host", "add", "other")
	f.check("shared\n", "--dry-run", "--alpha", "--beta")
	f.checkListed("shared\n", "--list", "alpha_hosts", "beta")
	f.checkListed("shared\nthird\n", "--list=alpha_hosts")
	f.check("arg=shared\narg=second\narg=third\n", "--any", "--one", "-b", "--alpha", "--beta")
	f.check("arg=shared\narg=third\n", "-x", "--first", "--alpha")
	f.check("arg=shared\narg=third\narg=other\n", "--all")
	f.check("arg=second\n", "--router")
	f.check("arg=shared\n", "connect", "shared", "SHARED")
	f.check(`alpha_hosts
HOST    GROUPS       --all EXCLUSION
shared  alpha, beta  -
third   alpha        -

beta_hosts
HOST    GROUPS        --all EXCLUSION
shared  alpha, beta   -
second  beta, router  group router

router_hosts  [entire group excluded from -a / --all]
HOST    GROUPS        --all EXCLUSION
second  beta, router  group router

Ungrouped
HOST   GROUPS  --all EXCLUSION
other  -       -
`, "-l", "all")
	f.reject("--all", "-x")
	f.reject("--typo")
	f.reject("--router", "--one")
	f.reject("--any")
	f.reject("connect")
	f.reject("-b", "other")
	if !strings.Contains(f.run("--help"), "-x, --alpha, --first, --one") {
		t.Fatal("missing generated options")
	}
}

func TestHostListDetails(t *testing.T) {
	f := setup(t)
	f.check("Ungrouped\n(no hosts)\n", "-l")
	f.run("group", "add", "web", "--short", "w")
	f.run("group", "add", "lab", "--exclude-from-all")
	f.run("host", "add", "edge", "--groups", "web,lab", "--ip", "2001:db8::1",
		"--port", "2222", "--username", "ops", "--customer", "North Co", "--location", "Bay 2",
		"--description", "Backup\tserver\nweekly", "--exclude-from-all")
	f.run("host", "add", "staging", "--groups", "web")
	before := f.inventory()
	const table = `HOST     IP           USERNAME  PORT  GROUPS    --all EXCLUSION  CUSTOMER  LOCATION  DESCRIPTION
edge     2001:db8::1  ops       2222  web, lab  host, group lab  North Co  Bay 2     Backup server weekly
staging  -            -         -     web       -                -         -         -
`
	f.check(table, "-l", "web")
	f.check(table, "--list=web_hosts")
	f.check("Groups excluded from -a / --all   lab_hosts\n"+table, "--list", "--any", "--lab", "-w")
	f.checkListed("edge\n", "-l", "web", "lab")
	f.check("HOST     GROUPS  --all EXCLUSION\nstaging  web     -\n", "--list", "--all")
	f.check("ssh://ops@[2001:db8::1]:2222\nstaging\n", "-l", "web", "--dry-run")
	grouped := f.run("-l")
	if !strings.HasPrefix(grouped, "web_hosts\n"+table+"\nlab_hosts  [entire group excluded from -a / --all]\n") || strings.Count(grouped, "Backup server weekly") != 2 {
		t.Fatalf("missing details in grouped listing:\n%s", grouped)
	}
	f.check(grouped, "--list")
	f.check(grouped, "--list=all")
	if !reflect.DeepEqual(before, f.inventory()) {
		t.Fatal("listing changed stored host details")
	}
}

func TestListByLocation(t *testing.T) {
	f := setup(t)
	f.run("group", "add", "web", "-s", "w")
	f.run("group", "add", "lab", "--exclude-from-all")
	f.run("host", "add", "shared", "--groups", "web,lab", "--location", "North Office")
	f.run("host", "add", "web01", "--groups", "web", "--location", "NORTH OFFICE")
	f.run("host", "add", "laptop", "--location", " North Office ", "--exclude-from-all")
	f.run("host", "add", "spare", "--location", "North Office Annex", "--groups", "web")
	f.run("host", "add", "unknown", "--description", "North Office")
	before := f.inventory()

	f.checkListed("shared\nweb01\nlaptop\n", "-l", "--location", "North Office")
	f.checkListed("shared\nweb01\nlaptop\n", "--list", "--location= north office ")
	f.checkListed("shared\nweb01\n", "-l", "--location", "North Office", "-w")
	f.checkListed("shared\n", "-l", "web", "lab", "--location", "North Office")
	f.checkListed("shared\nweb01\n", "--list=web", "--any", "lab", "--location", "North Office")
	f.checkListed("web01\n", "-l", "--location", "North Office", "--all")
	f.checkListed("", "-l", "--location", "North")
	f.check("web01\n", "-l", "--all", "--location", "North Office", "--dry-run")
	if got := f.run("-l", "--location", "North Office"); !strings.Contains(got, "LOCATION") || !strings.Contains(got, "North Office") {
		t.Fatal(got)
	}
	for _, args := range [][]string{
		{"-l", "--location"}, {"--list", "--location", "--all"}, {"-l", "--location="},
		{"-l", "--location", "  "}, {"-l", "--location", "North", "--location", "South"},
	} {
		if err := f.dispatch(args); err == nil || !strings.Contains(err.Error(), "--location") {
			t.Errorf("%q: expected a location error, got %v", args, err)
		}
	}
	if !reflect.DeepEqual(before, f.inventory()) {
		t.Fatal("location filter changed the inventory")
	}
	f.run("host", "update", "web01", "--location", "South Office")
	f.checkListed("web01\n", "-l", "--location", "south office")
	f.checkListed("shared\nlaptop\n", "-l", "--location", "North Office")
}

func TestEditsAndRollback(t *testing.T) {
	f := setup(t)
	f.run("group", "add", "web", "-s", "w")
	f.run("group", "add", "database")
	f.run("host", "add", "test")
	f.run("group", "include", "web", "test", "test")
	f.run("group", "rename", "web", "frontend")
	f.run("group", "update", "frontend", "--aliases", "front", "--description", "Servers", "--short", "f")
	f.run("host", "rename", "test", "next")
	f.run("host", "update", "next", "--username", "user", "--ip", "192.0.2.4", "--port", "2200")
	f.check("arg=ssh://user@192.0.2.4:2200\n", "--front")
	f.check("ssh://user@192.0.2.4:2200\n", "--dry-run", "-f")
	f.run("host", "update", "next", "--port", "", "--ip", "")
	f.check("arg=user@next\n", "--frontend")
	before := f.inventory()
	f.reject("host", "add", "NEXT")
	f.reject("host", "add", "bad;name")
	f.reject("host", "add", "bad", "--user", "invalid user")
	f.reject("host", "update", "next", "--groups", "missing")
	f.reject("host", "update", "next", "--ip", "bad")
	f.reject("host", "update", "next", "--port", "65536")
	f.reject("group", "include", "database", "next", "missing")
	f.reject("group", "update", "database", "--aliases", "front")
	f.reject("group", "add", "list")
	f.reject("group", "add", "staging", "-s", "f")
	f.reject("group", "add", "staging", "-s", "a")
	if !reflect.DeepEqual(before, f.inventory()) {
		t.Fatal("failed commands changed data")
	}
	f.run("group", "exclude", "frontend", "next")
	f.checkListed("", "--list", "frontend")
	f.run("host", "update", "next", "--groups", "database,database,frontend")
	f.run("group", "delete", "frontend")
	f.checkListed("next\n", "--list", "database")
	if got := f.inventory().Hosts[0].Groups; !reflect.DeepEqual(got, []string{"database"}) {
		t.Fatalf("bad groups %v", got)
	}
	f.run("host", "delete", "next")
	f.checkListed("", "--list", "database")
	if len(f.inventory().Groups) != 1 || len(f.inventory().Hosts) != 0 {
		t.Fatal("delete failed")
	}
	var n int
	if err := f.db.QueryRow("SELECT count(*) FROM memberships").Scan(&n); err != nil || n != 0 {
		t.Fatal("orphaned memberships", n, err)
	}
}

func TestCSVAndBackup(t *testing.T) {
	f := setup(t)
	f.run("group", "add", "team", "-s", "t", "--aliases", "lab test", "--description", "A, B", "--exclude-from-all")
	f.run("host", "add", "alpha", "--ip", "2001:db8::1", "--username", "user", "--port", "2022", "--description", "Quoted \"note\", here", "--groups", "team", "--location", "New Zealand", "--customer", "Client", "--exclude-from-all")
	f.check("ssh://user@[2001:db8::1]:2022\n", "--dry-run", "-t")
	original := f.inventory()
	csvPath, dbPath := filepath.Join(f.dir, "export.csv"), filepath.Join(f.dir, "backup.db")
	f.run("export", csvPath)
	f.run("backup", dbPath)
	f.reject("backup", dbPath)
	f.reject("export", csvPath)
	f.reject("import", csvPath)
	f.run("host", "delete", "alpha")
	f.run("import", csvPath, "--replace")
	if !reflect.DeepEqual(original, f.inventory()) {
		t.Fatal("CSV round trip changed data")
	}
	db, err := openDB(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	inv, err := snapshot(db)
	if err != nil || !reflect.DeepEqual(original, inv) {
		t.Fatal("backup changed data", err)
	}
	invalid := filepath.Join(f.dir, "bad.csv")
	if err := os.WriteFile(invalid, []byte("hostname,z_hosts\n@exclude_from_all,\nh,y\nh,\n"), 0600); err != nil {
		t.Fatal(err)
	}
	f.reject("import", invalid, "--replace")
	if !reflect.DeepEqual(original, f.inventory()) {
		t.Fatal("failed replacement lost records")
	}
}

func TestDirectoryExport(t *testing.T) {
	f := setup(t)
	f.run("host", "add", "example")
	expected := &bytes.Buffer{}
	if err := writeCSV(expected, f.inventory()); err != nil {
		t.Fatal(err)
	}
	f.input = bufio.NewScanner(strings.NewReader("6\n" + f.dir + "\nq\n"))
	menu := f.run("manage")
	cli := f.run("export", f.dir+string(os.PathSeparator))
	paths, err := filepath.Glob(filepath.Join(f.dir, "cssh-*.csv"))
	if err != nil || len(paths) != 2 {
		t.Fatalf("expected two distinct exports, got %v (%v)\n%s\n%s", paths, err, menu, cli)
	}
	f.run("host", "add", "later")
	for _, path := range paths {
		if !strings.Contains(menu+cli, "Saved "+path) {
			t.Fatalf("missing saved path %s", path)
		}
		f.reject("export", path)
		got, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(got, expected.Bytes()) {
			t.Fatalf("unexpected CSV at %s: %q (%v)", path, got, err)
		}
	}
	missing := filepath.Join(f.dir, "missing")
	f.reject("export", missing+string(os.PathSeparator))
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatal("a missing directory became a file")
	}
}

func TestInteractive(t *testing.T) {
	f := setup(t)
	actions := []string{
		"2", "a", "blue", "b", "", "Blue group", "n", "y",
		"1", "a", "box", "", "", "", "", "", "", "", "", "y",
		"3", "box", "1", "s",
		"1", "e", "box", "", "", "ops", "", "", "", "", "", "", "y",
		"1", "v", "box",
		"2", "v", "1",
		"4", "blue", "y",
		"1", "d", "1", "n",
		"q",
	}
	f.input = bufio.NewScanner(strings.NewReader(strings.Join(actions, "\n")))
	got := f.run("manage")
	if strings.Contains(got, "Error:") || !strings.Contains(got, "arg=ops@box") || !strings.Contains(got, "Blue group") {
		t.Fatal(got)
	}
	f.checkListed("box\n", "--list", "blue")
	f.input = bufio.NewScanner(strings.NewReader("2\nd\nblue\ny\n1\nd\nbox\ny\nq\n"))
	f.run("manage")
	if inv := f.inventory(); len(inv.Hosts)+len(inv.Groups) != 0 {
		t.Fatal("menu delete failed")
	}
}
