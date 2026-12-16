package main

import (
	"bufio"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/iotest"
)

func testFile(t *testing.T, path, data string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), mode); err != nil {
		t.Fatal(err)
	}
}

func wantFile(t *testing.T, path, expected string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil || string(got) != expected {
		t.Fatalf("file %s: %q, %v", path, got, err)
	}
}

func absent(t *testing.T, paths ...string) {
	t.Helper()
	for _, path := range paths {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("expected %s to be absent, got %v", path, err)
		}
	}
}

func TestInstallDefaults(t *testing.T) {
	f := setup(t)
	f.run("group", "add", "blue", "--short", "b")
	f.run("host", "add", "sample", "--groups", "blue", "--username", "ops")
	f.reject("group", "add", "install")
	f.reject("group", "add", "settings-path")
	help := f.run("-h")
	for _, entry := range []string{"--install", "--settings-path", "~/.cluster-ssh-<id>.env"} {
		if !strings.Contains(help, entry) {
			t.Errorf("missing installation help for %s", entry)
		}
	}
	home := filepath.Join(f.dir, "home")
	bin := filepath.Join(home, "bin")
	if err := os.MkdirAll(bin, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	t.Setenv("CSSH_DB", "")
	t.Setenv("CSSH_RUNNER", "")
	// Exercise the CLI with a temporary executable and a read-only source.
	source := filepath.Join(f.dir, "source")
	testFile(t, source, "test executable", 0700)
	exe := func() (string, error) { return source, nil }
	userHome := func() (string, error) { return home, nil }
	input := filepath.Join(f.dir, "answers")
	testFile(t, input, "\n\n\n\n\ny\n", 0600)
	in, err := os.Open(input)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	saved := os.Stdin
	os.Stdin = in
	defer func() { os.Stdin = saved }()
	if err = runWithPaths([]string{"--db", f.path, "--install"}, exe, userHome); err != nil {
		t.Fatal(err)
	}
	target, copyDB := filepath.Join(bin, "cssh"), filepath.Join(bin, "cssh.db")
	env := settingsPath(home, target)
	absent(t, filepath.Join(bin, "cssh.env"), filepath.Join(home, ".cssh.env"))
	wantFile(t, target, "test executable")
	wantFile(t, filepath.Join(home, ".local", "share", "bash-completion", "completions", "cssh"), completionScript(target))
	wantFile(t, env, "CSSH_DB="+copyDB+"\nCSSH_RUNNER=builtin\n")
	for path, mode := range map[string]os.FileMode{target: 0755, copyDB: 0600, env: 0600} {
		st, err := os.Stat(path)
		if err != nil || st.Mode().Perm() & ^mode != 0 || st.Mode().Perm()&mode&0700 != mode&0700 {
			t.Fatalf("wrong permissions: %v %v", st, err)
		}
	}
	db, err := openDB(copyDB)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	inv, err := snapshot(db)
	if err != nil || !reflect.DeepEqual(inv, f.inventory()) {
		t.Fatalf("bad snapshot: %+v %v", inv, err)
	}
	installed := func() (string, error) { return target, nil }
	if err = runWithPaths([]string{"host", "add", "installed-only"}, installed, userHome); err != nil {
		t.Fatal(err)
	}
	inv, err = snapshot(db)
	if err != nil || len(inv.Hosts) != 2 || len(f.inventory().Hosts) != 1 {
		t.Fatalf("source and installed inventories were not independent: %v", err)
	}
	if err = runWithPaths([]string{"--install", "extra"}, exe, userHome); err == nil {
		t.Fatal("extra arguments accepted")
	}
}

func TestCustomInstall(t *testing.T) {
	f := setup(t)
	home := filepath.Join(f.dir, "home")
	bin := filepath.Join(home, "my tools")
	data := filepath.Join(home, "my data", "cssh.db")
	search := filepath.Join(home, "other")
	runner := filepath.Join(search, "tmux-cssh")
	testFile(t, runner, "test launcher", 0700)
	f.launcher = filepath.Join(home, "missing")
	t.Setenv("PATH", search)
	f.input = bufio.NewScanner(strings.NewReader("~/my tools\n$HOME/my data\ncopy\nmissing-launcher\ntmux-cssh\nn\nyes\n"))
	if err := f.install(runner, home); err != nil {
		t.Fatal(err)
	}
	for _, msg := range []string{"[builtin]", "Cannot use", "outside PATH"} {
		if !strings.Contains(f.output.String(), msg) {
			t.Fatalf("missing %q in %s", msg, f.output)
		}
	}
	settings := settingsPath(home, filepath.Join(bin, "cssh"))
	absent(t, filepath.Join(home, ".local", "share", "bash-completion", "completions", "cssh"))
	gotDB, gotRunner, err := installedPaths(settings, "", "", false)
	if err != nil || gotDB != data || gotRunner != runner {
		t.Fatalf("%q %q %v", gotDB, gotRunner, err)
	}
	// Explicit settings and environment values can override either field alone.
	for _, tc := range []struct{ db, run, wantDB, wantRun string }{
		{"custom.db", "", "custom.db", runner},
		{"", "custom-runner", data, "custom-runner"},
	} {
		d, r, err := installedPaths(settings, tc.db, tc.run, false)
		if err != nil || d != tc.wantDB || r != tc.wantRun {
			t.Fatalf("overrides: %q %q %v", d, r, err)
		}
	}
	f.input = bufio.NewScanner(strings.NewReader("~/my tools\n$HOME/my data\n\nn\ny\n"))
	if err := f.install(runner, home); !errors.Is(err, os.ErrExist) {
		t.Fatalf("reinstall should protect inventory: %v", err)
	}
}

func TestInstallPathAndCancellation(t *testing.T) {
	f := setup(t)
	home := filepath.Join(f.dir, "home")
	system := filepath.Join(f.dir, "outside")
	bin := filepath.Join(home, "first")
	second := filepath.Join(home, "second")
	for _, dir := range []string{system, bin, second} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", strings.Join([]string{".", f.launcher, system, bin, second}, string(os.PathListSeparator)))
	if d, ok := suggestBin(home); !ok || d != bin {
		t.Fatal("unexpected suggestion", d)
	}
	t.Setenv("PATH", system)
	if d, ok := suggestBin(home); !ok || d != system {
		t.Fatal("no writable PATH fallback", d)
	}
	t.Setenv("PATH", "")
	fallback := filepath.Join(home, ".local", "bin")
	if d, ok := suggestBin(home); ok || d != fallback {
		t.Fatal("unexpected fallback", d)
	}
	for _, answers := range []string{"", "!\n", "\n!\n", "\n\n!\n", "\n\n\n!\n", "\n\n\n\nn\n", "\n\nb\n\n!\n"} {
		f.input = bufio.NewScanner(strings.NewReader(answers))
		if err := f.install(f.launcher, home); err != nil {
			t.Fatal(err)
		}
		absent(t, fallback)
	}
	f.input = bufio.NewScanner(iotest.ErrReader(io.ErrUnexpectedEOF))
	if err := f.install(f.launcher, home); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal(err)
	}
	f.input = bufio.NewScanner(strings.NewReader("\n" + f.path + "\n\n\ny\n"))
	if err := f.install(f.launcher, home); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(f.output.String(), "used in place") {
		t.Fatal(f.output)
	}
	absent(t, filepath.Join(fallback, "cssh.db"))
	wantFile(t, settingsPath(home, filepath.Join(fallback, "cssh")), "CSSH_DB="+f.path+"\nCSSH_RUNNER="+f.launcher+"\n")
	f.input = bufio.NewScanner(strings.NewReader("~/other-bin\n~/custom.sqlite\nc\n\ny\n"))
	plan, err := f.planInstall(home)
	if err != nil || plan.database != filepath.Join(home, "custom.sqlite") {
		t.Fatalf("%+v: %v", plan, err)
	}
	f.input = bufio.NewScanner(strings.NewReader("\n\n\n\n"))
	if _, err := f.planInstall(home + "\ninvalid"); err == nil || !strings.Contains(err.Error(), "line breaks") {
		t.Fatalf("accepted invalid settings: %v", err)
	}
}

func TestInstallFailureCleanup(t *testing.T) {
	f := setup(t)
	bin := filepath.Join(f.dir, "bin")
	p := installPlan{binary: filepath.Join(bin, "cssh"), database: filepath.Join(bin, "cssh.db"), settings: settingsPath(f.dir, filepath.Join(bin, "cssh")), launcher: f.launcher, action: copyInventory}
	if err := f.copyInstall(filepath.Join(f.dir, "missing"), p); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	absent(t, bin)
	bad := p
	bad.binary = filepath.Join(f.launcher, "cssh")
	if err := f.copyInstall(f.launcher, bad); err == nil {
		t.Fatal("accepted a regular file as directory")
	}
	testFile(t, p.binary, "original binary", 0700)
	if err := f.copyInstall(f.launcher, p); !errors.Is(err, os.ErrExist) {
		t.Fatal(err)
	}
	wantFile(t, p.binary, "original binary")
	absent(t, p.settings, p.database)
	testFile(t, p.settings, "original settings", 0600)
	if err := f.copyInstall(f.launcher, p); !errors.Is(err, os.ErrExist) {
		t.Fatal(err)
	}
	wantFile(t, p.settings, "original settings")
	absent(t, p.database)
	if err := writeNew(p.database, iotest.ErrReader(io.ErrUnexpectedEOF), 0600); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal(err)
	}
	absent(t, p.database)
}

func TestInvalidInstalledSettings(t *testing.T) {
	dir := t.TempDir()
	env := settingsPath(dir, filepath.Join(dir, "cssh"))
	t.Setenv("HOME", dir)
	db := filepath.Join(dir, "absent.db")
	t.Setenv("CSSH_DB", "")
	t.Setenv("CSSH_RUNNER", "")
	exe := func() (string, error) { return filepath.Join(dir, "cssh"), nil }
	for _, s := range []string{
		"# empty\n", "CSSH_DB=relative.db\nCSSH_RUNNER=/runner\n",
		"CSSH_DB=/one\nCSSH_DB=/two\nCSSH_RUNNER=/runner\n",
		"CSSH_DB=" + db + "\nCSSH_RUNNER=/runner\n",
	} {
		testFile(t, env, s, 0600)
		if err := runWithPaths([]string{"--help"}, exe, os.UserHomeDir); err == nil {
			t.Errorf("accepted %q", s)
		}
	}
	absent(t, db)
	if err := os.Remove(env); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(env, 0700); err != nil {
		t.Fatal(err)
	}
	if _, _, err := installedPaths(env, "", "", false); err == nil {
		t.Fatal("read a settings directory as a file")
	}
}

func checkBlankInventory(t *testing.T, path string) {
	t.Helper()
	// Inspect in read-only mode before any normal startup can create tables.
	st, err := os.Stat(path)
	if err != nil || st.Mode().Perm() != 0600 {
		t.Fatalf("blank database permissions: %v %v", st, err)
	}
	inv, err := existingInventory(path)
	if err != nil || len(inv.Hosts) != 0 || len(inv.Groups) != 0 {
		t.Fatalf("expected a valid, empty database: %+v %v", inv, err)
	}
	db, err := openDB(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a := app{db: db, out: io.Discard}
	for _, args := range [][]string{{"group", "add", "first"}, {"host", "add", "sample", "--groups", "first"}} {
		if err := a.dispatch(args); err != nil {
			t.Fatal(err)
		}
	}
	inv, err = snapshot(db)
	if err != nil || len(inv.Hosts) != 1 || len(inv.Groups) != 1 || !reflect.DeepEqual(inv.Hosts[0].Groups, []string{"first"}) {
		t.Fatalf("could not populate new inventory: %+v %v", inv, err)
	}
}

func TestInstallWithoutSource(t *testing.T) {
	for _, configured := range []bool{false, true} {
		name := "standalone"
		if configured {
			name = "missing configured database"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			home := filepath.Join(dir, "home")
			bin := filepath.Join(home, "bin")
			exe := filepath.Join(dir, "cssh")
			runner := filepath.Join(bin, "tmux-cssh")
			testFile(t, exe, "executable", 0700)
			testFile(t, runner, "unused", 0700)
			t.Setenv("PATH", bin)
			t.Setenv("CSSH_DB", "")
			t.Setenv("CSSH_RUNNER", "")
			path := filepath.Join(dir, "cssh.db")
			if configured {
				path = filepath.Join(dir, "configured.db")
				testFile(t, settingsPath(home, exe), "CSSH_DB="+path+"\nCSSH_RUNNER="+runner+"\n", 0600)
			}
			input := filepath.Join(dir, "answers")
			testFile(t, input, "\n\n\n\ny\n", 0600)
			in, err := os.Open(input)
			if err != nil {
				t.Fatal(err)
			}
			defer in.Close()
			saved := os.Stdin
			os.Stdin = in
			defer func() { os.Stdin = saved }()
			if err := runWithPaths([]string{"--install"}, func() (string, error) { return exe, nil }, func() (string, error) { return home, nil }); err != nil {
				t.Fatal(err)
			}
			absent(t, path)
			checkBlankInventory(t, filepath.Join(bin, "cssh.db"))
		})
	}
}

func TestInstallBlankInsteadOfCopy(t *testing.T) {
	f := setup(t)
	f.run("group", "add", "old")
	f.run("host", "add", "original", "--groups", "old")
	before := f.inventory()
	t.Setenv("PATH", "")
	bin := filepath.Join(f.dir, "install")
	path := filepath.Join(f.dir, "new", "empty.sqlite3")
	f.input = bufio.NewScanner(strings.NewReader(bin + "\n" + path + "\ninvalid\nblank\n\n\ny\n"))
	if err := f.install(f.launcher, f.dir); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(f.output.String(), "Enter C") || !strings.Contains(f.output.String(), "0 hosts, 0 groups") {
		t.Fatal(f.output)
	}
	wantFile(t, settingsPath(f.dir, filepath.Join(bin, "cssh")), "CSSH_DB="+path+"\nCSSH_RUNNER="+f.launcher+"\n")
	checkBlankInventory(t, path)
	if !reflect.DeepEqual(before, f.inventory()) {
		t.Fatal("blank install modified the source")
	}
}

func TestInstallReuseDifferentDatabase(t *testing.T) {
	f := setup(t)
	other := setup(t)
	other.run("host", "add", "existing")
	before, err := os.ReadFile(other.path)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", "")
	bin := filepath.Join(f.dir, "install")
	f.input = bufio.NewScanner(strings.NewReader(bin + "\n" + other.path + "\n\n\ny\n"))
	if err := f.install(f.launcher, f.dir); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(f.output.String(), "used in place") {
		t.Fatal(f.output)
	}
	wantFile(t, other.path, string(before))
	wantFile(t, settingsPath(f.dir, filepath.Join(bin, "cssh")), "CSSH_DB="+other.path+"\nCSSH_RUNNER="+f.launcher+"\n")
	absent(t, filepath.Join(bin, "cssh.db"))
}

func TestDatabaseInstallSafety(t *testing.T) {
	f := setup(t)
	t.Setenv("PATH", "")
	bin := filepath.Join(f.dir, "bin")
	dest := filepath.Join(f.dir, "existing.db")
	testFile(t, dest, "unrelated file", 0600)
	f.input = bufio.NewScanner(strings.NewReader(bin + "\n" + dest + "\n"))
	if err := f.install(f.launcher, f.dir); err == nil {
		t.Fatal("accepted an unrelated file")
	}
	absent(t, bin)
	p := installPlan{binary: filepath.Join(bin, "cssh"), settings: settingsPath(f.dir, filepath.Join(bin, "cssh")), launcher: f.launcher, database: dest}
	if err := f.copyInstall(f.launcher, p); err == nil {
		t.Fatal("accepted an unspecified action")
	}
	// Simulate another process creating the target during the final prompt.
	for _, action := range []databaseAction{blankInventory, copyInventory} {
		p.action = action
		if err := f.copyInstall(f.launcher, p); !errors.Is(err, os.ErrExist) {
			t.Fatalf("overwriting existing file: %v", err)
		}
		wantFile(t, dest, "unrelated file")
	}
	p.database = filepath.Join(bin, "cssh.db")
	p.action = useInventory
	if err := f.copyInstall(f.launcher, p); err == nil {
		t.Fatal("reused a missing inventory")
	}
	absent(t, p.database, p.binary, p.settings)
	// A settings conflict must roll back only a newly created database.
	testFile(t, p.settings, "existing settings", 0600)
	p.action = blankInventory
	if err := f.copyInstall(f.launcher, p); !errors.Is(err, os.ErrExist) {
		t.Fatal(err)
	}
	absent(t, p.database, p.binary)
	p.action = useInventory
	p.database = f.path
	if err := f.copyInstall(f.launcher, p); !errors.Is(err, os.ErrExist) {
		t.Fatal(err)
	}
	f.inventory()
	wantFile(t, p.settings, "existing settings")
	if err := f.db.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := f.chooseDatabase(filepath.Join(f.dir, "new.db")); err == nil {
		t.Fatal("expected an unreadable source error")
	}
}

func TestSettingsIdentity(t *testing.T) {
	home := t.TempDir()
	other := t.TempDir()
	target := filepath.Join(home, "tools", "bin", "cssh")
	// Install via a symlink to a parent before the bin directory exists.
	alias := filepath.Join(home, "link")
	if err := os.Mkdir(filepath.Join(home, "tools"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(home, "tools"), alias); err != nil {
		t.Fatal(err)
	}
	planned := settingsPath(home, filepath.Join(alias, "bin", "cssh"))
	testFile(t, target, "first build", 0700)
	if got := settingsPath(home, target); got != planned {
		t.Fatalf("settings changed after install: %s vs %s", got, planned)
	}
	testFile(t, target, "new build", 0700)
	if got := settingsPath(home, target); got != planned {
		t.Fatal("a rebuild changed the settings path")
	}
	if filepath.Base(settingsPath(other, target)) == filepath.Base(planned) {
		t.Fatal("different home directories have the same installation ID")
	}
	if resolvedPath(".") != "." {
		t.Fatal("unexpected relative path root")
	}
}

func TestDotfilesForTwoInstallations(t *testing.T) {
	home := t.TempDir()
	t.Setenv("PATH", "")
	t.Setenv("CSSH_DB", "")
	t.Setenv("CSSH_RUNNER", "")
	generic := filepath.Join(home, ".cssh.env")
	testFile(t, generic, "belongs to another program", 0600)
	for _, name := range []string{"personal", "work"} {
		f := setup(t)
		f.run("host", "add", name)
		bin := filepath.Join(home, name, "bin")
		sidecar := filepath.Join(bin, "cssh.env")
		testFile(t, sidecar, "unrelated file", 0600)
		exe := filepath.Join(bin, "cssh")
		database := filepath.Join(home, name, "data", "inventory.db")
		f.input = bufio.NewScanner(strings.NewReader(bin + "\n" + database + "\nc\n\nn\ny\n"))
		if err := f.install(f.launcher, home); err != nil {
			t.Fatal(err)
		}
		wantFile(t, sidecar, "unrelated file")
		env := settingsPath(home, exe)
		if filepath.Dir(env) != home || !strings.HasPrefix(filepath.Base(env), ".cluster-ssh-") || !strings.HasSuffix(env, ".env") {
			t.Fatalf("unexpected dotfile location %s", env)
		}
		if !strings.Contains(f.output.String(), env) {
			t.Fatal("installer did not show the dotfile path")
		}
		wantFile(t, env, "CSSH_DB="+database+"\nCSSH_RUNNER="+f.launcher+"\n")
	}
	files, err := filepath.Glob(filepath.Join(home, ".cluster-ssh-*.env"))
	if err != nil || len(files) != 2 {
		t.Fatalf("expected two private settings files: %v %v", files, err)
	}
	for _, name := range []string{"personal", "work"} {
		exe := filepath.Join(home, name, "bin", "cssh")
		if err := runWithPaths([]string{"host", "show", name}, func() (string, error) { return exe, nil }, func() (string, error) { return home, nil }); err != nil {
			t.Fatal(err)
		}
		absent(t, filepath.Join(filepath.Dir(exe), "cssh.db"))
	}
	wantFile(t, generic, "belongs to another program")
}

func TestSettingsPathCommand(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "bin", "cssh")
	home := func() (string, error) { return dir, nil }
	exe := func() (string, error) { return path, nil }
	settings := settingsPath(dir, path)
	testFile(t, settings, "malformed settings", 0600)
	t.Setenv("CSSH_DB", "")
	t.Setenv("CSSH_RUNNER", "")
	log, err := os.Create(filepath.Join(dir, "stdout"))
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	saved := os.Stdout
	os.Stdout = log
	defer func() { os.Stdout = saved }()
	if err = runWithPaths([]string{"--settings-path"}, exe, home); err != nil {
		t.Fatal(err)
	}
	wantFile(t, log.Name(), settings+"\n")
	absent(t, filepath.Join(dir, "bin", "cssh.db"))
	if err = runWithPaths([]string{"--settings-path", "extra"}, exe, home); err == nil {
		t.Fatal("unexpected argument accepted")
	}
	if err = runWithPaths([]string{"--settings-path"}, exe, func() (string, error) { return "relative", nil }); err == nil {
		t.Fatal("relative HOME accepted")
	}
}
