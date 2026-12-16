package main

import (
	"bufio"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestFirstRunSettings(t *testing.T) {
	root := t.TempDir()
	bin, home := filepath.Join(root, "program"), filepath.Join(root, "home")
	exe := filepath.Join(bin, "cssh")
	db := filepath.Join(bin, "cssh.db")
	settings := settingsPath(home, exe)
	testFile(t, exe, "binary", 0700)
	testFile(t, filepath.Join(home, "apt"), "unused", 0700)
	t.Setenv("PATH", home)
	t.Setenv("CSSH_DB", "")
	t.Setenv("CSSH_RUNNER", "")
	runLocal := func(args ...string) error {
		return runWithPaths(args, func() (string, error) { return exe, nil }, func() (string, error) { return home, nil })
	}
	if err := runLocal("--version"); err != nil {
		t.Fatal(err)
	}
	if err := runLocal("--version", "--all"); err == nil {
		t.Fatal("accepted a selection with --version")
	}
	absent(t, db, settings)
	if err := runLocal("--settings-path"); err != nil {
		t.Fatal(err)
	}
	if err := runLocal("--db", filepath.Join(root, "practice.db"), "-l"); err != nil {
		t.Fatal(err)
	}
	absent(t, db, settings)

	// Capture warnings separately from the listing output.
	log, err := os.Create(filepath.Join(root, "stderr"))
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	saved := os.Stderr
	os.Stderr = log
	defer func() { os.Stderr = saved }()

	if err := runLocal("--launcher", "temporary", "-l"); err != nil {
		t.Fatal(err)
	}
	wantFile(t, settings, "CSSH_DB="+db+"\nCSSH_RUNNER=builtin\n")
	if st, err := os.Stat(settings); err != nil || st.Mode().Perm() != 0600 {
		t.Fatalf("settings permissions %v: %v", st, err)
	}
	warning, err := os.ReadFile(log.Name())
	if err != nil || !bytes.Contains(warning, []byte("tmux was not found on PATH")) {
		t.Fatalf("missing first-run warning: %s (%v)", warning, err)
	}
	if runtime.GOOS == "linux" && !bytes.Contains(warning, []byte("sudo apt install tmux")) {
		t.Fatal(string(warning))
	}
	// An existing file (including comments) must be left byte-for-byte intact.
	custom := "# personal settings\nCSSH_DB=" + db + "\nCSSH_RUNNER=" + exe + "\n"
	testFile(t, settings, custom, 0600)
	if err := runLocal("host", "list"); err != nil {
		t.Fatal(err)
	}
	wantFile(t, settings, custom)
	wantFile(t, log.Name(), string(warning))

	if err := os.Remove(settings); err != nil {
		t.Fatal(err)
	}
	testFile(t, filepath.Join(home, "tmux"), "unused", 0700)
	if err := runLocal("--help"); err != nil {
		t.Fatal(err)
	}
	wantFile(t, log.Name(), string(warning))
	wantFile(t, settings, "CSSH_DB="+db+"\nCSSH_RUNNER=builtin\n")
}

func TestFirstRunFailure(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CSSH_DB", "")
	t.Setenv("CSSH_RUNNER", "")
	exe := func() (string, error) { return filepath.Join(dir, "cssh"), nil }
	home := func() (string, error) { return dir, nil }
	file := settingsPath(dir, filepath.Join(dir, "cssh"))
	if err := os.Symlink(filepath.Join(dir, "missing"), file); err != nil {
		t.Fatal(err)
	}
	if err := runWithPaths([]string{"host", "add", "never"}, exe, home); !errors.Is(err, os.ErrExist) {
		t.Fatalf("expected exclusive settings creation, got %v", err)
	}
	absent(t, filepath.Join(dir, "missing"))
	if err := writeSettings(file, "bad\npath", "/launcher"); err == nil || !strings.Contains(err.Error(), "line breaks") {
		t.Fatalf("accepted a multiline path: %v", err)
	}
}

func TestInstallExistingSettings(t *testing.T) {
	f := setup(t)
	t.Setenv("PATH", "")
	bin := filepath.Join(f.dir, "tools")
	exe := filepath.Join(bin, "cssh")
	file := settingsPath(f.dir, exe)
	contents := "# preserved\nCSSH_DB=" + f.path + "\nCSSH_RUNNER=" + f.launcher + "\n"
	plan := func(db string) (installPlan, error) {
		f.input = bufio.NewScanner(strings.NewReader(bin + "\n" + db + "\n\nn\ny\n"))
		return f.planInstall(f.dir)
	}
	testFile(t, file, "invalid", 0600)
	if _, err := plan(""); err == nil {
		t.Fatal("ignored invalid saved settings")
	}
	testFile(t, file, strings.ReplaceAll(contents, f.launcher, filepath.Join(f.dir, "missing")), 0600)
	if _, err := plan(""); err == nil || !strings.Contains(err.Error(), "CSSH_RUNNER") {
		t.Fatalf("missing launcher in existing settings: %v", err)
	}
	testFile(t, file, contents, 0600)
	different := filepath.Join(f.dir, "different.db")
	if _, err := plan(different); !errors.Is(err, os.ErrExist) {
		t.Fatalf("accepted conflicting settings: %v", err)
	}
	absent(t, exe, different)
	f.input = bufio.NewScanner(strings.NewReader(bin + "\n\n" + os.Args[0] + "\n"))
	if _, err := f.planInstall(f.dir); !errors.Is(err, os.ErrExist) {
		t.Fatalf("accepted a conflicting launcher: %v", err)
	}
	p, err := plan("")
	if err != nil || !p.reuseSettings || p.database != f.path || p.launcher != f.launcher {
		t.Fatalf("failed to offer existing paths: %+v (%v)", p, err)
	}
	testFile(t, file, "invalid", 0600)
	if err := f.copyInstall(f.launcher, p); err == nil {
		t.Fatal("installed with damaged settings")
	}
	testFile(t, file, strings.ReplaceAll(contents, f.path, different), 0600)
	if err := f.copyInstall(f.launcher, p); err == nil {
		t.Fatal("installed with changed settings")
	}
	absent(t, exe, different)
	testFile(t, file, contents, 0600)
	if err := f.copyInstall(f.launcher, p); err != nil {
		t.Fatal(err)
	}
	wantFile(t, file, contents)
	if err := f.copyInstall(f.launcher, p); !errors.Is(err, os.ErrExist) {
		t.Fatalf("existing binary replaced: %v", err)
	}
	wantFile(t, file, contents)
}

func TestTmuxCheckOnlyLooksUpPrograms(t *testing.T) {
	f := setup(t)
	bin := filepath.Join(f.dir, "bin")
	t.Setenv("PATH", bin)
	t.Setenv("MARKER", filepath.Join(f.dir, "ran"))
	probe := "#!/bin/sh\n: > \"$MARKER\"\n"
	testFile(t, filepath.Join(bin, "apt"), probe, 0700)
	tmux := filepath.Join(bin, "tmux")
	testFile(t, tmux, probe, 0600)
	for _, found := range []bool{false, true} {
		if found {
			if err := os.Chmod(tmux, 0700); err != nil {
				t.Fatal(err)
			}
		}
		f.output.Reset()
		f.input = bufio.NewScanner(strings.NewReader("!\n"))
		if err := f.install(f.launcher, f.dir); err != nil {
			t.Fatal(err)
		}
		msg := f.output.String()
		if found != strings.Contains(msg, "Found tmux at "+tmux) || found == strings.Contains(msg, "tmux was not found") {
			t.Fatalf("found=%t: %s", found, msg)
		}
		absent(t, os.Getenv("MARKER"), settingsPath(f.dir, filepath.Join(bin, "cssh")))
	}
}

func TestTmuxInstallationHints(t *testing.T) {
	for _, tc := range []struct{ platform, tool, want string }{
		{"linux", "apt", "sudo apt install tmux"},
		{"linux", "apt-get", "sudo apt-get install tmux"},
		{"linux", "dnf", "sudo dnf install tmux"},
		{"linux", "yum", "sudo yum install tmux"},
		{"linux", "pacman", "sudo pacman -S tmux"},
		{"linux", "zypper", "sudo zypper install tmux"},
		{"linux", "apk", "apk add tmux"},
		{"darwin", "brew", "brew install tmux"},
		{"darwin", "port", "sudo port install tmux"},
		{"freebsd", "pkg", "sudo pkg install tmux"},
		{"other", "", "system package manager"},
	} {
		dir := t.TempDir()
		t.Setenv("PATH", dir)
		if tc.tool != "" {
			testFile(t, filepath.Join(dir, tc.tool), "unused", 0700)
		}
		if got := tmuxInstallHint(tc.platform); !strings.Contains(got, tc.want) {
			t.Errorf("%s/%s: %s", tc.platform, tc.tool, got)
		}
	}
	for release, want := range map[string]string{
		"ID=ubuntu":                          "sudo apt install tmux",
		"ID=other\nID_LIKE=\"other fedora\"": "sudo dnf install tmux",
		"ID_LIKE=debian\nID='arch'":          "sudo pacman -S tmux",
		"ID=unknown":                         "",
	} {
		if got := tmuxFromRelease(release); got != want {
			t.Errorf("%q: got %q, want %q", release, got, want)
		}
	}
}
