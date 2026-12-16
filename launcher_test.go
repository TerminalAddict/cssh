package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestLauncherOptions(t *testing.T) {
	var o tmuxOptions
	var db, launcher string
	args, err := o.parse([]string{"--session", "test-prod", "--current", "--no-sync",
		"--db", "example.db", "--launcher", "builtin", "--ssh-program", "other program",
		"--ssh-arg", "-o", "--ssh-arg", "ConnectTimeout=10", "-n", "-p"}, &db, &launcher)
	if err != nil || !reflect.DeepEqual(args, []string{"-n", "-p"}) || db != "example.db" || launcher != "builtin" ||
		!o.current || !o.noSync || o.name != "test-prod" || o.program != "other program" ||
		!reflect.DeepEqual(o.sshArgs, []string{"-o", "ConnectTimeout=10"}) {
		t.Fatalf("parsed %+v %q %q %q (%v)", o, args, db, launcher, err)
	}
	for _, args := range [][]string{
		{"--session"}, {"--session", "bad:name"}, {"--ssh-arg", "arg;"},
		{"--ssh-program", ""}, {"--ssh-arg", "--dry-run"},
		{"--launcher", "external", "--no-sync", "--help"},
		{"--current", "--install"},
	} {
		if err := run(append([]string{"--db", "unused", "--launcher", "builtin"}, args...)); err == nil {
			t.Fatalf("accepted %q", args)
		}
	}
	f := setup(t)
	for _, option := range []string{"session", "current", "no-sync", "ssh-program", "ssh-arg"} {
		f.reject("group", "add", option)
	}
}

func TestLegacyLauncherDefault(t *testing.T) {
	f := setup(t)
	file := settingsPath(f.dir, filepath.Join(f.dir, "cssh"))
	legacy := filepath.Join(f.dir, "bin", "tmux-cssh")
	for _, tc := range []struct{ saved, override, want string }{
		{legacy, "", "builtin"}, {legacy, legacy, legacy},
		{"builtin", "", "builtin"}, {"builtin", f.launcher, f.launcher},
		{f.launcher, "builtin", "builtin"}, {f.launcher, "", f.launcher},
	} {
		contents := "CSSH_DB=" + f.path + "\nCSSH_RUNNER=" + tc.saved + "\n"
		testFile(t, file, contents, 0600)
		db, runner, err := installedPaths(file, "", tc.override, false)
		if err != nil || runner != tc.want || db != f.path {
			t.Fatalf("%+v: got %q and %q (%v)", tc, db, runner, err)
		}
		wantFile(t, file, contents)
	}
}

// The simulated server records every argument and never executes a pane.
// Use it to force failures that cannot reliably be reproduced with real tmux.
func mockTmux(t *testing.T) (*fixture, string) {
	t.Helper()
	f := setup(t)
	f.launcher = builtinLauncher
	t.Setenv("TMUX", "")
	t.Setenv("TMUX_PANE", "")
	t.Setenv("PATH", f.dir)
	log := filepath.Join(f.dir, "commands")
	t.Setenv("COMMAND_LOG", log)
	t.Setenv("FAIL_AT", "")
	t.Setenv("VERSION", "tmux 3.3a")
	t.Setenv("IDS", "$2 @7 %10")
	t.Setenv("PANE", "%12")
	testFile(t, filepath.Join(f.dir, "ssh"), "unused", 0700)
	testFile(t, filepath.Join(f.dir, "tmux"), `#!/bin/sh
printf '%s\n' "$*" >> "$COMMAND_LOG"
if [ -n "$FAIL_AT" ]; then
    for arg do
        if [ "$arg" = "$FAIL_AT" ]; then echo "deliberate failure $arg" >&2; exit 7; fi
    done
fi
case "$1" in
    -V) echo "$VERSION" ;;
    new-window|new-session) echo "$IDS" ;;
    split-window) echo "$PANE" ;;
    list-windows) echo cssh-0 ;;
esac
`, 0700)
	return f, log
}

func TestBuiltinLauncherCommands(t *testing.T) {
	f, log := mockTmux(t)
	f.run("host", "add", "alpha", "--username", "ops", "--ip", "192.0.2.10", "--port", "2222")
	f.run("host", "add", "beta")
	f.run("--dry-run", "-a")
	f.run("-l")
	if got := f.menuOK("4", "all", "n"); !strings.Contains(got, "Typing goes to every pane") {
		t.Fatal(got)
	}
	f.tmux.noSync = true
	if got := f.menuOK("4", "all", "n"); !strings.Contains(got, "active pane only") {
		t.Fatal(got)
	}
	f.tmux.noSync = false
	absent(t, log)
	f.menuOK("4", "all", "y")
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"new-session -d -s cssh-0", "split-window", "select-layout -t @7 tiled",
		"-t %10 pane-border-format alpha", "-t %12 pane-border-format beta",
		"-t @7 pane-border-status top", "-t @7 synchronize-panes on",
		"respawn-pane -k -t %10 " + filepath.Join(f.dir, "ssh") + " ssh://ops@192.0.2.10:2222",
		"attach-session -t $2"} {
		if !strings.Contains(string(data), want) {
			t.Fatalf("missing %q in\n%s", want, data)
		}
	}
	t.Setenv("TMUX", "mock")
	f.tmux.noSync = true
	f.run("connect", "beta")
	f.tmux.current = true
	f.run("connect", "alpha")
	data, err = os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"detach-on-destroy no-detached", "switch-client -t $2", "synchronize-panes off",
		"new-window -d", "-n cssh-1", "select-window -t @7"} {
		if !strings.Contains(string(data), want) {
			t.Fatalf("missing %q in\n%s", want, data)
		}
	}
}

func TestBuiltinFailureCleanup(t *testing.T) {
	for _, tc := range []struct {
		failAt  string
		current bool
		cleanup string
	}{
		{"-V", false, ""}, {"new-session", false, ""},
		{"list-windows", true, ""}, {"new-window", true, ""},
		{"detach-on-destroy", false, "kill-session -t $2"},
		{"split-window", false, "kill-session -t $2"},
		{"select-layout", true, "kill-window -t @7"},
		{"pane-border-format", false, "kill-session -t $2"},
		{"pane-border-status", true, "kill-window -t @7"},
		{"synchronize-panes", true, "kill-window -t @7"},
		{"respawn-pane", true, "kill-window -t @7"},
		{"switch-client", false, "kill-session -t $2"},
		{"select-window", true, "kill-window -t @7"},
	} {
		t.Run(tc.failAt, func(t *testing.T) {
			f, log := mockTmux(t)
			t.Setenv("TMUX", "mock")
			t.Setenv("FAIL_AT", tc.failAt)
			f.tmux.current = tc.current
			if err := f.launch([]Host{{Name: "one"}, {Name: "two"}}); err == nil || !strings.Contains(err.Error(), tc.failAt) {
				t.Fatalf("missing error for %s: %v", tc.failAt, err)
			}
			data, err := os.ReadFile(log)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Count(string(data), "kill-") != 0 && tc.cleanup == "" || tc.cleanup != "" && !strings.HasSuffix(string(data), tc.cleanup+"\n") {
				t.Fatalf("unexpected cleanup for %s:\n%s", tc.failAt, data)
			}
			if tc.failAt == "select-layout" && strings.Contains(string(data), "respawn-pane") {
				t.Fatalf("started SSH before the layout was ready:\n%s", data)
			}
		})
	}
}

func TestBuiltinPrerequisites(t *testing.T) {
	f, log := mockTmux(t)
	hosts := []Host{{Name: "one"}, {Name: "two"}}
	f.tmux.current = true
	if err := f.launch(hosts); err == nil || !strings.Contains(err.Error(), "--current") {
		t.Fatal(err)
	}
	absent(t, log)
	f.tmux.current = false
	for _, version := range []string{"tmux 3.2a", "tmux 2.9", "unknown"} {
		t.Setenv("VERSION", version)
		if err := f.launch(hosts); err == nil || !strings.Contains(err.Error(), "3.3") {
			t.Fatalf("version %s: %v", version, err)
		}
	}
	t.Setenv("VERSION", "tmux next-3.5")
	t.Setenv("PANE", "not an id")
	if err := f.launch(hosts); err == nil || !strings.Contains(err.Error(), "pane ID") {
		t.Fatal(err)
	}
	t.Setenv("IDS", "not ids")
	if err := f.launch(hosts); err == nil || !strings.Contains(err.Error(), "unexpected tmux session") {
		t.Fatal(err)
	}
	f.tmux.program = "missing"
	if err := f.launch(hosts); err == nil || !strings.Contains(err.Error(), "SSH program") {
		t.Fatal(err)
	}
	t.Setenv("PATH", "")
	if err := f.launch(hosts); err == nil || !strings.Contains(err.Error(), "tmux was not found") {
		t.Fatal(err)
	}
}
