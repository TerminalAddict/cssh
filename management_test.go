package main

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/iotest"
)

func (f *fixture) menu(lines ...string) string {
	f.t.Helper()
	f.input = bufio.NewScanner(strings.NewReader(strings.Join(lines, "\n") + "\n"))
	return f.run("manage")
}

func (f *fixture) menuOK(lines ...string) string {
	f.t.Helper()
	got := f.menu(append(lines, "q")...)
	if strings.Contains(got, "Error:") {
		f.t.Fatal(got)
	}
	return got
}

func TestCLIEntry(t *testing.T) {
	f := setup(t)
	f.run("host", "add", "demo", "--user", "ops")
	t.Setenv("HOME", f.dir)
	t.Setenv("CSSH_DB", f.path)
	t.Setenv("CSSH_RUNNER", f.launcher)
	originalArgs, stdout := os.Args, os.Stdout
	t.Cleanup(func() { os.Args = originalArgs; os.Stdout = stdout })
	log, err := os.Create(filepath.Join(f.dir, "cli.out"))
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	os.Stdout = log
	os.Args = []string{"cssh", "connect", "demo"}
	main()
	// Explicit paths must take precedence over the environment.
	t.Setenv("CSSH_DB", f.dir)
	t.Setenv("CSSH_RUNNER", filepath.Join(f.dir, "never-run"))
	if err := run([]string{"--db", f.path, "--launcher", f.launcher, "--all"}); err != nil {
		t.Fatal(err)
	}
	out, err := os.ReadFile(log.Name())
	if err != nil || string(out) != "arg=ops@demo\narg=ops@demo\n" {
		t.Fatalf("CLI output %q: %v", out, err)
	}
	for _, args := range [][]string{{"--db"}, {"--launcher", "--help"}, {"--db", ""}, {"--help"}} {
		if err := run(args); err == nil {
			t.Errorf("accepted %q", args)
		}
	}
	// Exercise default path handling with help and an explicit test database.
	t.Setenv("CSSH_DB", "")
	t.Setenv("CSSH_RUNNER", "")
	if err := run([]string{"--db", f.path, "--help"}); err != nil {
		t.Fatal(err)
	}
	out, err = os.ReadFile(log.Name())
	if err != nil || !strings.Contains(string(out), "Launcher   builtin") {
		t.Fatalf("expected default launcher in help: %q (%v)", out, err)
	}
}

func TestHelpDocumentsChecks(t *testing.T) {
	f := setup(t)
	help := f.run("--help")
	f.check(help, "-h")
	for _, entry := range []string{
		"cssh --version", "cssh --check-for-updates", "cssh --update", "cssh completion bash",
		"--current", "--session NAME", "--no-sync", "--ssh-arg", "--ssh-program", "--launcher builtin",
		`-l --location "NAME"`,
		"appear last under Ungrouped", "Includes ungrouped hosts unless excluded individually",
		"./test.sh", "127.0.0.1", "./cssh connect --dry-run HOST",
		"./cssh --launcher ./check-ssh.sh connect HOST", "without running a remote command",
	} {
		if !strings.Contains(help, entry) {
			t.Errorf("missing help entry %q", entry)
		}
	}
}

func TestHelpListingExamples(t *testing.T) {
	f := setup(t)
	f.run("group", "add", "ubuntu")
	f.run("group", "add", "nx", "--exclude-from-all")
	f.run("host", "add", "both", "--location", "North Office", "--groups", "ubuntu,nx")
	f.run("host", "add", "linux", "--location", "North Office", "--groups", "ubuntu")
	f.run("host", "add", "camera", "--location", "North Office", "--groups", "nx")
	f.run("host", "add", "spare", "--location", "North Office", "--exclude-from-all")
	f.run("host", "add", "remote", "--location", "South Office", "--groups", "ubuntu,nx")

	help := f.run("-h")
	f.check(help, "--help")
	for _, tc := range []struct {
		args               []string
		explanation, hosts string
	}{
		{[]string{"-l", "ubuntu", "nx"}, "both Ubuntu and NX", "both\nremote\n"},
		{[]string{"-l", "--any", "ubuntu", "nx"}, "Ubuntu, NX or both", "both\nlinux\ncamera\nremote\n"},
		{[]string{"-l", "--location", "North Office"}, "All hosts at this location", "both\nlinux\ncamera\nspare\n"},
		{[]string{"-l", "--location", "North Office", "ubuntu"}, "Ubuntu hosts there", "both\nlinux\n"},
		{[]string{"-l", "--location", "North Office", "ubuntu", "nx"}, "there in both groups", "both\n"},
		{[]string{"-l", "--location", "North Office", "--all"}, "there after exclusions", "linux\n"},
	} {
		cmd := "./cssh " + strings.ReplaceAll(strings.Join(tc.args, " "), "North Office", `"North Office"`)
		_, rest, found := strings.Cut(help, cmd+"  ")
		line, _, _ := strings.Cut(rest, "\n")
		if !found || !strings.Contains(line, tc.explanation) {
			t.Errorf("help must explain %q with %q", cmd, tc.explanation)
		}
		f.checkListed(tc.hosts, tc.args...)
	}
}

func TestHostAndGroupCommands(t *testing.T) {
	f := setup(t)
	f.run("group", "add", "blue", "-s", "b", "--aliases", "ocean,sea", "--exclude-from-all")
	f.run("group", "add", "green")
	f.run("host", "add", "web", "--ip", "192.0.2.3", "--username", "ops", "--port", "2222", "--description", "Test box", "--customer", "Acme", "--location", "Auckland", "--groups", "sea,green")
	f.run("host", "add", "other")
	f.check("other\n", "--dry-run", "--all")
	for _, tc := range []struct{ args, values []string }{
		{nil, []string{"cssh manage", "--blue", "--green"}},
		{[]string{"host", "-h"}, []string{"host add", "host update", "--username", "--exclude-from-all"}},
		{[]string{"group", "--help"}, []string{"group include", "group exclude", "--exclude-from-all"}},
		{[]string{"host", "list"}, []string{"web", "ssh://ops@192.0.2.3:2222", "blue, green", "other"}},
		{[]string{"host", "show", "WEB"}, []string{"192.0.2.3", "ops", "2222", "Test box", "Acme", "Auckland", "blue, green"}},
		{[]string{"group", "list"}, []string{"-b, --blue, --ocean, --sea", "green", "true"}},
		{[]string{"group", "show", "ocean"}, []string{"Members", "web", "true", "--blue"}},
	} {
		got := f.run(tc.args...)
		for _, v := range tc.values {
			if !strings.Contains(got, v) {
				t.Errorf("%q: missing %q in %s", tc.args, v, got)
			}
		}
	}
	f.run("group", "include", "blue", "web", "other")
	f.run("group", "exclude", "green", "web", "other")
	f.checkListed("web\nother\n", "-l", "blue")
	f.checkListed("", "-l", "green")
	f.run("group", "update", "blue", "--exclude-from-all=false", "--short", "", "--aliases", "")
	f.reject("-b")
	f.reject("--ocean")
	f.run("host", "update", "web", "--username", "", "--ip", "", "--port", "", "--customer", "", "--location", "", "--description", "", "--groups", "")
	f.check("web\nother\n", "--dry-run", "--all")
	f.checkListed("other\n", "--list", "blue")
	h := f.inventory().Hosts[0]
	if !reflect.DeepEqual(h, Host{ID: h.ID, Name: "web"}) {
		t.Fatalf("fields not cleared: %+v", h)
	}
}

func TestInvalidCommandsNeverChangeInventory(t *testing.T) {
	f := setup(t)
	f.run("group", "add", "team")
	f.run("host", "add", "one", "--groups", "team")
	f.run("host", "add", "two")
	before := f.inventory()
	for _, args := range [][]string{
		{"unknown"}, {"manage", "extra"}, {"host", "delete"}, {"host", "show", "missing"},
		{"host", "delete", "missing"}, {"host", "update", "missing", "--user", "x"},
		{"host", "update", "one", "--bad"}, {"host", "update", "one", "--port", "0"},
		{"host", "update", "one", "--exclude-from-all=maybe"},
		{"host", "update", "one", "--port", "abc"}, {"host", "update", "one", "stray"},
		{"host", "rename", "one", "two"}, {"group", "add", "team"}, {"group", "add", "new", "-s", "xy"},
		{"group", "add", "bad name"}, {"group", "add", "team_hosts"}, {"group", "add", "new", "--aliases", "all"},
		{"group", "update", "missing", "--short", "q"}, {"group", "show", "missing"}, {"group", "delete", "missing"},
		{"group", "include", "missing", "one"}, {"group", "exclude", "team", "one", "missing"},
		{"group", "include", "team"}, {"group", "rename", "team"}, {"group", "add", "new", "--bogus"},
		{"host", "delete", "one", "two"}, {"import"}, {"backup", "a", "b"}, {"export"},
		{"import", filepath.Join(f.dir, "does-not-exist.csv")}, {"connect", "missing"}, {"--dry-run"}, {"--all", "--any"},
	} {
		f.reject(args...)
	}
	if !reflect.DeepEqual(before, f.inventory()) {
		t.Fatal("failed operation changed inventory")
	}
}

func TestGroupAliases(t *testing.T) {
	f := setup(t)
	// The group name already supplies the long option, even without aliases.
	f.menuOK("2", "A", "ssl", "s", "ssl", "SSL Hosts", "", "y")
	if g := f.inventory().Groups[0]; g.Aliases != "" || g.Description != "SSL Hosts" {
		t.Fatalf("unexpected saved group: %+v", g)
	}
	if help := f.run("-h"); !strings.Contains(help, "-s, --ssl") || strings.Count(help, "--ssl") != 1 {
		t.Fatalf("expected one --ssl option in help: %s", help)
	}
	f.run("host", "add", "demo", "--groups", "ssl")
	for _, opt := range []string{"-s", "--ssl"} {
		f.check("demo\n", "--dry-run", opt)
	}

	f.run("group", "update", "ssl", "--aliases", "tls,ssl,certs,tls")
	if got := f.inventory().Groups[0].Aliases; got != "tls certs" {
		t.Fatalf("expected distinct aliases in input order, got %q", got)
	}
	f.run("group", "rename", "ssl", "tls")
	if got := f.inventory().Groups[0].Aliases; got != "certs" {
		t.Fatalf("kept the new group name as an alias: %q", got)
	}
	f.check("demo\n", "--dry-run", "--certs")
	f.run("group", "add", "other", "--aliases", "other,extra,extra")
	before := f.inventory()
	for _, tc := range []struct{ alias, reason string }{
		{"tls", `--tls is used by both groups "tls" and "other"`},
		{"certs", `--certs is used by both groups "tls" and "other"`},
		{"all", "--all is reserved by cssh"},
		{"update", "--update is reserved by cssh"},
	} {
		err := f.dispatch([]string{"group", "update", "other", "--aliases", "other," + tc.alias})
		if err == nil || !strings.Contains(err.Error(), tc.reason) {
			t.Errorf("alias %q: expected %q, got %v", tc.alias, tc.reason, err)
		}
	}
	if !reflect.DeepEqual(before, f.inventory()) {
		t.Fatal("real alias conflicts must still roll back")
	}
}

func TestCSVGroupAliases(t *testing.T) {
	data := "hostname,ssl_hosts\n@aliases,\"ssl,tls,ssl,certs,tls\"\n@exclude_from_all,\ndemo,y\n"
	inv, err := readCSV(strings.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if got := inv.Groups[0].Aliases; got != "tls certs" {
		t.Fatalf("unexpected imported aliases: %q", got)
	}
}

func TestShortcutConflicts(t *testing.T) {
	f := setup(t)
	// Updating an earlier group must identify the actual owner, even when
	// that owner comes later in the database.
	f.run("group", "add", "test", "-s", "-t")
	f.run("group", "add", "debian", "--short", "d")
	f.run("host", "add", "demo", "--groups", "test")
	before := f.inventory()
	for _, tc := range []struct{ value, reason string }{
		{"d", `-d is already in use by group "debian"`},
		{"h", "-h is reserved for --help"},
		{"a", "-a is reserved for --all"},
		{"l", "-l is reserved for --list"},
	} {
		for _, value := range []string{tc.value, "-" + tc.value} {
			for _, args := range [][]string{
				{"group", "add", "another", "--short", value},
				{"group", "update", "test", "-s", value, "--name", "renamed"},
			} {
				err := f.dispatch(args)
				if err == nil || !strings.Contains(err.Error(), tc.reason) {
					t.Errorf("%q: expected %q, got %v", args, tc.reason, err)
				}
			}
		}
	}
	if !reflect.DeepEqual(before, f.inventory()) {
		t.Fatal("shortcut conflict changed the inventory")
	}
	f.check("demo\n", "--dry-run", "-t")
}

func TestMenuRetryShortcut(t *testing.T) {
	f := setup(t)
	f.run("group", "add", "debian", "-s", "d")
	got := f.menu("2", "a", "test", "-h", "a", "-l", "d", "xx", "-t", "trial", "Test hosts", "n", "y", "q")
	for _, msg := range []string{
		"-h is reserved for --help", "-a is reserved for --all", "-l is reserved for --list",
		`-d is already in use by group "debian"`, "single letter or digit", "Enter to skip",
	} {
		if !strings.Contains(got, msg) {
			t.Errorf("missing %q in %s", msg, got)
		}
	}
	if strings.Count(got, "Group name [") != 1 || strings.Count(got, "Save changes?") != 1 {
		t.Fatal("shortcut retry restarted the form or prompted to save an invalid shortcut")
	}
	test := f.inventory().Groups
	if len(test) != 2 || test[1].Name != "test" || test[1].Short != "t" || test[1].Aliases != "trial" || test[1].Description != "Test hosts" {
		t.Fatalf("lost answers during shortcut retry: %+v", test)
	}
	before := f.inventory()
	got = f.menu("2", "e", "test", "renamed", "-d", "!", "q")
	if !strings.Contains(got, "Enter to keep -t") || strings.Contains(got, "Save changes?") || !reflect.DeepEqual(before, f.inventory()) {
		t.Fatalf("cancelling a retry changed the group or missed its existing shortcut: %s", got)
	}
	f.menuOK("2", "e", "test", "renamed", "-t", "", "", "", "y")
	f.menuOK("2", "e", "renamed", "", "-h", "", "", "Updated", "", "y")
	f.menuOK("2", "a", "extra", "d", "", "", "", "", "y")
	groups := f.inventory().Groups
	if len(groups) != 3 || groups[1].Name != "renamed" || groups[1].Short != "t" || groups[1].Description != "Updated" || groups[2].Short != "" {
		t.Fatalf("keeping or skipping a shortcut failed: %+v", groups)
	}
}

func TestCSVShortcutConflicts(t *testing.T) {
	for _, tc := range []struct{ value, reason string }{
		{"-h", "-h is reserved for --help"},
		{"-d", `-d is already in use by group "debian"`},
		{"ab", "single letter or digit"},
	} {
		csv := "hostname,debian,test\n@short,d," + tc.value + "\n@exclude_from_all,,\n"
		_, err := readCSV(strings.NewReader(csv))
		if err == nil || !strings.Contains(err.Error(), tc.reason) || !strings.Contains(err.Error(), `group "test"`) {
			t.Errorf("CSV shortcut %q: expected conflict for test with %q, got %v", tc.value, tc.reason, err)
		}
	}
}

func TestMenuEditGroupsAndMemberships(t *testing.T) {
	f := setup(t)
	f.run("group", "add", "red")
	f.run("group", "add", "green")
	f.run("host", "add", "box", "--groups", "red")
	f.menuOK("2", "e", "red", "blue", "b", "azure", "Blue team", "y", "yes")
	f.checkListed("box\n", "--list", "azure")
	f.reject("--all")
	f.menuOK("2", "e", "1", "", "-", "-", "-", "no", "y")
	f.check("box\n", "--dry-run", "-a")
	f.reject("--azure")
	f.menuOK("3", "box", "1,2", "s")
	f.checkListed("box\n", "-l", "green")
	f.checkListed("", "-l", "blue")
	f.menuOK("1", "e", "1", "node", "192.0.2.1", "operator", "2200", "Server", "Acme", "Auckland", "green,blue", "", "y")
	f.check("ssh://operator@192.0.2.1:2200\n", "--dry-run", "--blue", "--green")
	f.menuOK("1", "e", "node", "", "-", "-", "-", "-", "-", "-", "-", "", "y")
	f.check("node\n", "--dry-run", "--all")
	f.checkListed("", "--list", "green")
}

func TestMenuCancelAndInvalidInput(t *testing.T) {
	f := setup(t)
	f.run("group", "add", "team")
	f.run("host", "add", "box")
	before := f.inventory()
	for _, steps := range [][]string{
		{"1", "a", "temp", "!"}, {"2", "v", "!"}, {"1", "d", "1", "n"}, {"2", "d", "1", "!"},
		{"2", "a", "newgroup", "", "", "", "", "n"},
		{"3", "box", "team", "!"}, {"3", "!"}, {"4", "!"}, {"4", "h", "!"}, {"5", ""}, {"6", "!"}, {"1", ""}, {"2", "!"},
	} {
		f.menuOK(steps...)
	}
	for _, steps := range [][]string{
		{"invalid"}, {"2", "e", "999"}, {"1", "v", "missing"}, {"3", "unknown"}, {"3", "box", "unknown"},
		{"4", "999"}, {"4", "h", "missing"}, {"4", "team,team", "invalid"}, {"2", "a", "", "", "", "", "", ""},
		{"4", "team"},
	} {
		if got := f.menu(steps...); !strings.Contains(got, "Error:") {
			t.Errorf("accepted %q: %s", steps, got)
		}
	}
	f.menu("1", "a", "unfinished") // EOF in an edit
	if !reflect.DeepEqual(before, f.inventory()) {
		t.Fatal("cancelled interaction changed inventory")
	}
}

func TestMenuImportBackupAndExport(t *testing.T) {
	f := setup(t)
	csv := filepath.Join(f.dir, "sheet.csv")
	data := []byte("hostname,blue_hosts\r\n@short,b\r\n@exclude_from_all,\r\nnewhost,y\r\n")
	if err := os.WriteFile(csv, data, 0600); err != nil {
		t.Fatal(err)
	}
	f.menuOK("5", csv)
	f.checkListed("newhost\n", "-l", "blue")
	f.run("host", "add", "local")
	f.menuOK("5", csv, "n")
	f.check("newhost\nlocal\n", "--dry-run", "--all")
	f.menuOK("5", csv, "y")
	f.check("newhost\n", "--dry-run", "--all")
	paths, err := filepath.Glob(filepath.Join(f.dir, "cssh-*.db"))
	if err != nil || len(paths) != 1 {
		t.Fatalf("expected automatic backup: %v %v", paths, err)
	}
	backup, err := openDB(paths[0])
	if err != nil {
		t.Fatal(err)
	}
	defer backup.Close()
	old, err := snapshot(backup)
	if err != nil || len(old.Hosts) != 2 || old.Hosts[1].Name != "local" {
		t.Fatalf("backup missing old inventory: %+v %v", old, err)
	}
	dest := filepath.Join(f.dir, "new file.csv")
	f.menuOK("6", dest)
	f.run("import", dest, "--replace")
	f.checkListed("newhost\n", "-l", "blue")
	fresh := setup(t)
	got := fresh.menuOK("7")
	if !strings.Contains(got, "Saved "+fresh.dir) {
		t.Fatal(got)
	}
}

func TestCSVRejectMalformedData(t *testing.T) {
	for _, data := range []string{
		"", "bad,x\n", "hostname,x\n@short,x\n", "hostname,@ip,@ip\n@exclude_from_all\n",
		"hostname,x\n@exclude_from_all\n@short,a,b\n", "hostname,x\n@unknown\n",
		"hostname,x\n@exclude_from_all\n@exclude_from_all\n", "hostname,x\n@exclude_from_all\nh,maybe\n",
		"hostname,@port\n@exclude_from_all\nh,99999\n", "hostname,x\n\"bad\n",
	} {
		if _, err := readCSV(strings.NewReader(data)); err == nil {
			t.Errorf("accepted %q", data)
		}
	}
	// Quoted descriptions, BOM, CRLF, omitted trailing cells and mixed-case marks.
	raw := "\ufeffhostname,blue_hosts,green\r\n@description,\"Blue, team\"\r\n@exclude_from_all,,Y\r\nh,Y,n\r\nother,,"
	inv, err := readCSV(strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	var csv bytes.Buffer
	if err = writeCSV(&csv, inv); err != nil {
		t.Fatal(err)
	}
	back, err := readCSV(&csv)
	if err != nil || !reflect.DeepEqual(inv, back) {
		t.Fatalf("round trip failed: %v %+v", err, back)
	}
}

func TestManagerFailures(t *testing.T) {
	f := setup(t)
	f.run("host", "add", "original")
	f.input = bufio.NewScanner(iotest.ErrReader(io.ErrUnexpectedEOF))
	if _, err := f.ask("input"); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("scanner error lost: %v", err)
	}

	path := filepath.Join(f.dir, "replacement.csv")
	if err := os.WriteFile(path, []byte("hostname,office\n@exclude_from_all,\nnewhost,y\n"), 0600); err != nil {
		t.Fatal(err)
	}
	// A missing backup directory must prevent the replacement.
	f.path = filepath.Join(f.dir, "missing", "inventory.db")
	if got := f.menu("5", path, "y", "q"); !strings.Contains(got, "Error:") {
		t.Fatal(got)
	}
	f.check("original\n", "--dry-run", "--all")

	if err := f.db.Close(); err != nil {
		t.Fatal(err)
	}
	f.reject("manage")
	f.reject("host", "list")
	f.reject("host", "add", "closed")
	f.reject("--all")
	failed := filepath.Join(f.dir, "incomplete.csv")
	f.reject("export", failed)
	if _, err := os.Stat(failed); !os.IsNotExist(err) {
		t.Fatal("partial export left on disk")
	}
}

// Force errors halfway through writes on a disposable SQLite fixture. Validation
// alone would not catch a command accidentally committing its first few writes.
func TestDatabaseRollback(t *testing.T) {
	f := setup(t)
	f.run("group", "add", "blue")
	f.run("group", "add", "red")
	f.run("host", "add", "original", "--groups", "blue")
	before := f.inventory()
	if _, err := f.db.Exec("CREATE TRIGGER block_insert BEFORE INSERT ON memberships BEGIN SELECT RAISE(ABORT,'test failure'); END"); err != nil {
		t.Fatal(err)
	}
	f.reject("host", "update", "original", "--groups", "red", "--name", "renamed")
	f.reject("host", "add", "newhost", "--groups", "blue")
	f.reject("group", "include", "red", "original")
	if _, err := f.db.Exec("CREATE TRIGGER block_delete BEFORE DELETE ON memberships BEGIN SELECT RAISE(ABORT,'test failure'); END"); err != nil {
		t.Fatal(err)
	}
	f.reject("host", "update", "original", "--location", "new office")
	csv := filepath.Join(f.dir, "replacement.csv")
	if err := os.WriteFile(csv, []byte("hostname,blue\n@exclude_from_all,\nnew,y\n"), 0600); err != nil {
		t.Fatal(err)
	}
	f.reject("import", csv, "--replace")
	if err := os.WriteFile(csv, []byte("not a valid spreadsheet"), 0600); err != nil {
		t.Fatal(err)
	}
	f.reject("import", csv, "--replace")
	if !reflect.DeepEqual(before, f.inventory()) {
		t.Fatal("partial change after database error")
	}
}
