package main

import (
	"bufio"
	"bytes"
	"database/sql"
	"encoding/csv"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// Run another connection at a precise point in the UI, without relying on sleeps.
type onPrompt struct {
	dest   io.Writer
	prompt string
	action func()
}

func (w *onPrompt) Write(p []byte) (int, error) {
	if w.action != nil && strings.Contains(string(p), w.prompt) {
		w.action()
		w.action = nil
	}
	return w.dest.Write(p)
}

func TestConcurrentMenu(t *testing.T) {
	for _, tc := range []struct {
		action, prompt string
		lines          []string
	}{
		{"memberships", "Toggle numbers", []string{"3", "server", "extra", "s"}},
		{"delete", "Delete host", []string{"1", "d", "server", "yes"}},
		{"edit", "Save changes?", []string{"1", "e", "server", "", "", "", "", "edited", "", "", "", "", "yes"}},
		{"launch", "Connect to", []string{"4", "all", "yes"}},
		{"replace", "Replace all hosts", []string{"5", "FILE", "yes"}},
	} {
		t.Run(tc.action, func(t *testing.T) {
			f := setup(t)
			f.run("group", "add", "extra")
			f.run("group", "add", "maintenance", "--exclude-from-all")
			f.run("host", "add", "server")
			other, err := openDB(f.path)
			if err != nil {
				t.Fatal(err)
			}
			defer other.Close()
			hook := &onPrompt{f.output, tc.prompt, func() {
				b := app{db: other, out: io.Discard}
				if err := b.records([]string{"group", "include", "maintenance", "server"}); err != nil {
					t.Fatal(err)
				}
			}}
			f.out = hook
			if tc.action == "replace" {
				tc.lines[1] = filepath.Join(f.dir, "input.csv")
				testFile(t, tc.lines[1], "hostname\n@exclude_from_all\nnewhost\n", 0600)
			}
			got := f.menu(append(tc.lines, "q")...)
			if hook.action != nil || !strings.Contains(got, errStale.Error()) || strings.Contains(got, "arg=") {
				t.Fatal(got)
			}
			f.checkListed("", "-l", "--all")
			f.check("server\n", "--dry-run", "--maintenance")
		})
	}
}

func TestImportBackupWriterReservation(t *testing.T) {
	f := setup(t)
	f.run("host", "add", "original")
	file := filepath.Join(f.dir, "import.csv")
	testFile(t, file, "hostname\n@exclude_from_all\nreplacement\n", 0600)
	other, err := openDB(f.path)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if _, err = other.Exec("PRAGMA busy_timeout=0"); err != nil {
		t.Fatal(err)
	}
	hook := &onPrompt{f.output, "Saved ", func() {
		// The backup is complete and DELETE has not yet run.
		_, err := other.Exec("UPDATE hosts SET description='concurrent'")
		if err == nil || !strings.Contains(err.Error(), "SQLITE_BUSY") {
			t.Fatalf("writer not locked: %v", err)
		}
	}}
	f.out = hook
	f.menuOK("5", file, "yes")
	if hook.action != nil {
		t.Fatal("missed backup")
	}
	f.check("replacement\n", "--dry-run", "--all")
	paths, err := filepath.Glob(filepath.Join(f.dir, "cssh-*.db"))
	if err != nil || len(paths) != 1 {
		t.Fatal(paths, err)
	}
	inv, err := existingInventory(paths[0])
	if err != nil || len(inv.Hosts) != 1 || inv.Hosts[0].Name != "original" {
		t.Fatal(inv, err)
	}
}

func TestRejectForeignDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "unrelated.db")
	foreign, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = foreign.Exec("CREATE TABLE notes (body TEXT); INSERT INTO notes VALUES ('unchanged')"); err != nil {
		t.Fatal(err)
	}
	if err = foreign.Close(); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("CSSH_DB", path)
	t.Setenv("CSSH_RUNNER", "builtin")
	for _, args := range [][]string{nil, {"--help"}, {"-l"}, {"host", "add", "demo"}} {
		if err := run(args); err == nil {
			t.Fatalf("accepted foreign database for %v", args)
		}
		wantFile(t, path, string(before))
	}
	f := setup(t)
	if _, err := f.db.Exec("PRAGMA application_id=42"); err != nil {
		t.Fatal(err)
	}
	f.reject("host", "list")
	f.reject("host", "add", "new")
}

func TestLegacyReservedOptions(t *testing.T) {
	f := setup(t)
	f.run("group", "add", "old")
	f.run("host", "add", "server", "--groups", "old")
	if _, err := f.db.Exec("PRAGMA application_id=0; UPDATE groups SET name='update',aliases='version'"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(f.run("-h"), "--update_hosts, --version_hosts") {
		t.Fatal("missing safe spellings")
	}
	f.checkListed("server\n", "-l", "update")
	f.check("server\n", "--dry-run", "--version_hosts")
	f.run("host", "add", "other")
	f.run("group", "rename", "update", "upgrades")
	f.run("group", "update", "upgrades", "--aliases", "")
	f.reject("group", "add", "update")
	f.reject("group", "update", "upgrades", "--aliases", "version")
	f.check("server\n", "--dry-run", "--upgrades")
}

func TestNumericPicker(t *testing.T) {
	f := setup(t)
	for _, kind := range []string{"group", "host"} {
		f.run(kind, "add", "first")
		f.run(kind, "add", "1")
		inv := f.inventory()
		for _, in := range []string{"1", "#99"} {
			if _, err := pick(inv, kind, in); err == nil {
				t.Fatal(kind, in)
			}
		}
		for key, want := range map[string]string{"=1": "1", "#1": "first", "2": "1"} {
			if got, err := pick(inv, kind, key); err != nil || got != want {
				t.Fatal(kind, key, got, err)
			}
		}
	}
	if got := f.menuOK("4", "h", "=1", "y"); !strings.Contains(got, "arg=1\n") {
		t.Fatal(got)
	}
	if got := f.menu("1", "d", "1", "q"); !strings.Contains(got, "ambiguous host") {
		t.Fatal(got)
	}
	f.check("first\n1\n", "--dry-run", "--all")
}

func TestFreeTextDisplayAndCSV(t *testing.T) {
	f := setup(t)
	text := "summary\nsecond\tcolumn\x1b\u202ehidden\u2028end"
	file := filepath.Join(f.dir, "data.csv")
	testFile(t, file, "hostname,blue,@description,@customer,@location\n@description,\""+text+"\",,,\n@exclude_from_all,,,,\nbox,y,\""+text+"\",\""+text+"\",\""+text+"\"\n", 0600)
	f.run("import", file)
	for _, got := range []string{f.run("--help"), f.run("group", "list"), f.run("group", "show", "blue"), f.run("host", "show", "box"), f.run("-l"), f.menu("1", "e", "box", "", "", "", "", "!", "q")} {
		if !strings.Contains(got, "summary second column  hidden end") || strings.ContainsAny(got, "\x1b\u202e\u2028") {
			t.Fatalf("unsafe display %q", got)
		}
	}
	for _, value := range []string{"=1", "+1", "-1", "@value", " \t=1", "＝1", "＋1", "－1", "＠value", "\\original"} {
		input := Inventory{Groups: []Group{{Name: "g", Description: value}}, Hosts: []Host{{Name: "a", Description: value, Location: value, Customer: value}}}
		var output bytes.Buffer
		if err := writeCSV(&output, input); err != nil {
			t.Fatal(err)
		}
		rows, err := csv.NewReader(bytes.NewReader(output.Bytes())).ReadAll()
		if err != nil {
			t.Fatal(err)
		}
		if rows[1][0] != "@text_escaped" || rows[4][1] != "\\"+value {
			t.Fatal(rows)
		}
		for _, cell := range rows[len(rows)-1][6:] {
			if cell != "\\"+value {
				t.Fatalf("unescaped cell %q", cell)
			}
		}
		got, err := readCSV(&output)
		if err != nil || !reflect.DeepEqual(input, got) {
			t.Fatal(value, err, got)
		}
	}
}

func TestRejectTruncatedExclusions(t *testing.T) {
	f := setup(t)
	f.run("host", "add", "original", "--exclude-from-all")
	file := filepath.Join(f.dir, "input.csv")
	for _, data := range []string{
		"hostname,@exclude_from_all\n@exclude_from_all,\noriginal\n",
		"hostname,one,two\n@exclude_from_all,y\noriginal,y,\n",
		"hostname,one,two\n@exclude_from_all,,y\noriginal,y\n",
	} {
		testFile(t, file, data, 0600)
		f.reject("import", file, "--replace")
		f.checkListed("", "-l", "--all")
		f.check("original\n", "--dry-run", "original")
	}
}

func TestCSVLimitsAndErrors(t *testing.T) {
	for _, input := range []string{
		"hostname," + strings.Repeat("column,", 4096),
		"hostname,team\n@exclude_from_all,,\n",
		"hostname,team\n@exclude_from_all,\n@exclude_from_all,\n",
		"hostname,team\n@exclude_from_all,bad\n",
		"hostname,team\n@exclude_from_all,\nserver,unexpected\n",
	} {
		if _, err := readCSV(strings.NewReader(input)); err == nil {
			t.Fatal("accepted invalid CSV")
		}
	}
	// Exercise the byte ceiling with blank lines, without buffering a huge field.
	padding := strings.NewReader(strings.Repeat("\n", 1<<20))
	var parts []io.Reader
	for range 32 {
		parts = append(parts, io.NewSectionReader(padding, 0, padding.Size()))
	}
	if _, err := readCSV(io.MultiReader(append([]io.Reader{strings.NewReader("hostname\n@exclude_from_all\n")}, parts...)...)); err == nil || !strings.Contains(err.Error(), "32 MiB") {
		t.Fatal(err)
	}
}

func TestMoreStorageFailures(t *testing.T) {
	f := setup(t)
	if _, err := lockBin(filepath.Join(f.dir, "missing")); err == nil {
		t.Fatal("locked missing directory")
	}
	if err := (Inventory{Hosts: []Host{{Name: "valid", Port: 65536}}}).validate(nil); err == nil {
		t.Fatal("invalid port")
	}
	f.run("host", "add", "test")
	f.reject("backup", filepath.Join(f.dir, "missing", "backup.db"))
	if err := f.writeExport(f.path); !errors.Is(err, os.ErrExist) {
		t.Fatal(err)
	}
	if err := f.db.Close(); err != nil {
		t.Fatal(err)
	}
	f.reject("import", filepath.Join(f.dir, "missing"))
	f.reject("export", f.dir)
	f.reject("backup", filepath.Join(f.dir, "backup.db"))
	f.input = bufio.NewScanner(strings.NewReader("all\ny\n"))
	if err := f.connectMenu(Inventory{Hosts: []Host{{Name: "local"}}}); err == nil {
		t.Fatal("launched after db closed")
	}
	fail := func() (string, error) { return "", io.ErrUnexpectedEOF }
	if err := runWithPaths([]string{"completion", "bash"}, fail, fail); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal(err)
	}
}

func TestStagingAndLocks(t *testing.T) {
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	if err := os.Mkdir(bin, 0700); err != nil {
		t.Fatal(err)
	}
	guard, err := lockBin(bin)
	if err != nil {
		t.Fatal(err)
	}
	if other, err := lockBin(bin); err == nil {
		other.Close()
		t.Fatal("double lock")
	}
	guard.Close()
	if err := os.Chmod(bin, 0777); err != nil {
		t.Fatal(err)
	}
	if other, err := lockBin(bin); err == nil {
		other.Close()
		t.Fatal("unsafe directory")
	}
	dest := filepath.Join(root, "backup.db")
	var batch fileBatch
	defer batch.clean()
	if err := batch.addFile(dest, strings.NewReader("snapshot"), 0600); err != nil {
		t.Fatal(err)
	}
	absent(t, dest)
	testFile(t, dest, "other writer", 0600)
	if err := batch.publish(); !errors.Is(err, os.ErrExist) {
		t.Fatal(err)
	}
	wantFile(t, dest, "other writer")
	if err := os.Rename(batch[0].src, batch[0].src+".moved"); err != nil {
		t.Fatal(err)
	}
	testFile(t, batch[0].src, "different", 0600)
	if err := batch.publish(); err == nil || !strings.Contains(err.Error(), "staged file changed") {
		t.Fatal(err)
	}
	wantFile(t, dest, "other writer")
	if err := batch.add(dest, func(string) error { return nil }); err == nil {
		t.Fatal("accepted missing staged file")
	}
	batch.clean()
	wantFile(t, batch[0].src, "different")
}

func TestInstallDetectsDatabaseReplacement(t *testing.T) {
	f := setup(t)
	bin := filepath.Join(f.dir, "bin")
	f.input = bufio.NewScanner(strings.NewReader(bin + "\n" + f.path + "\n\nn\ny\n"))
	p, err := f.planInstall(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(f.path, f.path+".old"); err != nil {
		t.Fatal(err)
	}
	other, err := openDB(f.path)
	if err != nil {
		t.Fatal(err)
	}
	other.Close()
	if err := f.copyInstall(f.launcher, p); err == nil {
		t.Fatal("replacement accepted")
	}
	absent(t, p.binary, p.settings)
}
