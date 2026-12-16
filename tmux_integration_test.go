package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Only the final interactive attach is intercepted. All session, layout,
// labelling and synchronization operations run on a private tmux socket.
// The only ssh executable on PATH is a local recorder which reads lines.
func TestRealTmux(t *testing.T) {
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		t.Skip("tmux is not installed")
	}
	real := tmuxClient{path: tmux}
	if err := real.checkVersion(); err != nil {
		t.Skip(err)
	}
	f := setup(t)
	socket := filepath.Join(f.dir, "socket")
	t.Setenv("HOME", f.dir)
	t.Setenv("TMUX_TMPDIR", f.dir)
	t.Setenv("TMUX", "")
	t.Setenv("TMUX_PANE", "")
	t.Setenv("SHELL", "/bin/sh")
	t.Setenv("PATH", f.dir)
	t.Setenv("TEST_TMUX", tmux)
	t.Setenv("TEST_SOCKET", socket)
	testFile(t, filepath.Join(f.dir, "tmux"), `#!/bin/sh
if [ "$1" = attach-session ]; then exit 0; fi
exec "$TEST_TMUX" -f /dev/null -S "$TEST_SOCKET" "$@"
`, 0700)
	testFile(t, filepath.Join(f.dir, "ssh"), `#!/bin/sh
log="$HOME/log.$TMUX_PANE"
printf '<%s>\n' "$@" > "$log"
while IFS= read -r line; do printf 'input=%s\n' "$line" >> "$log"; done
`, 0700)
	t.Cleanup(func() {
		// Never address a default socket, even if startup failed.
		_, _ = real.run("-S", socket, "kill-server")
	})
	server := func(args ...string) string {
		t.Helper()
		out, err := real.run(append([]string{"-S", socket}, args...)...)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	f.run("group", "add", "blue")
	f.run("group", "add", "green")
	f.run("host", "add", "one", "--groups", "blue,green", "--ip", "192.0.2.5", "--username", "ops", "--port", "2222")
	f.run("host", "add", "two", "--groups", "green")
	f.run("host", "add", "three", "--groups", "blue")
	t.Setenv("CSSH_DB", f.path)
	t.Setenv("CSSH_RUNNER", "")
	if err := run([]string{"--ssh-arg", "-o", "--ssh-arg", "IdentityFile=with spaces", "--any", "--green", "--blue"}); err != nil {
		t.Fatal(err)
	}
	layout := "#{pane_id} #{pane-border-format} #{pane-border-status} #{synchronize-panes}"
	got := server("list-panes", "-t", "cssh-0:", "-F", layout)
	if got != "%0 one top 1\n%1 two top 1\n%2 three top 1" {
		t.Fatalf("unexpected pane order, labels or synchronization:\n%s", got)
	}
	// Wait for each local recorder before addressing its pane.
	waitFor := func(pane int, want string) {
		t.Helper()
		file := filepath.Join(f.dir, fmt.Sprintf("log.%%%d", pane))
		end := time.Now().Add(3 * time.Second)
		for {
			data, err := os.ReadFile(file)
			if err == nil && string(data) == want {
				return
			}
			if time.Now().After(end) {
				t.Fatalf("pane %d: got %q, want %q, error %v", pane, data, want, err)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	var logs []string
	for i, target := range []string{"ssh://ops@192.0.2.5:2222", "two", "three"} {
		line := "<-o>\n<IdentityFile=with spaces>\n<" + target + ">\n"
		waitFor(i, line)
		logs = append(logs, line)
	}
	server("send-keys", "-t", "%0", "ping", "Enter")
	for i, line := range logs {
		waitFor(i, line+"input=ping\n")
	}

	if err := run([]string{"--no-sync", "connect", "one", "two"}); err != nil {
		t.Fatal(err)
	}
	if got := server("list-panes", "-t", "cssh-1:", "-F", "#{synchronize-panes}"); got != "0\n0" {
		t.Fatalf("expected separate unsynchronized panes, got %q", got)
	}
	t.Setenv("TMUX", socket+","+server("display-message", "-p", "#{pid}")+",0")
	t.Setenv("TMUX_PANE", "%0")
	if err := run([]string{"--current", "connect", "three"}); err != nil {
		t.Fatal(err)
	}
	windows := server("list-windows", "-t", "$0", "-F", "#{window_name} #{window_active}")
	if windows != "cssh-0 0\ncssh-1 1" {
		t.Fatalf("new window did not select the right session: %q", windows)
	}
	if original := server("list-panes", "-t", "@0", "-F", layout); original != got {
		t.Fatal("original panes changed")
	}
	if got := server("list-sessions", "-F", "#{session_name}"); strings.Count(got, "cssh-") != 2 {
		t.Fatalf("unexpected sessions: %s", got)
	}
}
