package main

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
)

const builtinLauncher = "builtin"

type tmuxOptions struct {
	current, noSync bool
	name, program   string
	sshArgs         []string
}

func (o tmuxOptions) configured() bool {
	return o.current || o.noSync || o.name != "" || o.program != "" || len(o.sshArgs) != 0
}

// Global options precede the command or group flags. Keep single letters
// available for inventory shortcuts, including -n and -p.
func (o *tmuxOptions) parse(args []string, db, launcher *string) ([]string, error) {
	for len(args) > 0 {
		key := args[0]
		switch key {
		case "--current":
			o.current = true
		case "--no-sync":
			o.noSync = true
		case "--db", "--launcher", "--ssh-program", "--session", "--ssh-arg":
			if len(args) < 2 || args[1] == "" || strings.HasPrefix(args[1], "--") {
				if key == "--db" || key == "--launcher" {
					return nil, fmt.Errorf("%s needs a path", key)
				}
				return nil, fmt.Errorf("%s needs a value", key)
			}
			value := args[1]
			args = args[1:]
			switch key {
			case "--db":
				*db = value
			case "--launcher":
				*launcher = value
			case "--session":
				if !groupRE.MatchString(value) {
					return nil, errors.New("use letters, digits, underscores or hyphens for the session name, starting with a letter or digit")
				}
				o.name = value
			case "--ssh-program":
				o.program = value
			case "--ssh-arg":
				// A trailing semicolon separates commands in tmux's argv parser.
				if strings.HasSuffix(value, ";") {
					return nil, errors.New("an SSH argument cannot end in a semicolon")
				}
				o.sshArgs = append(o.sshArgs, value)
			}
		default:
			return args, nil
		}
		args = args[1:]
	}
	return args, nil
}

// Keep tmux diagnostics separate from the IDs returned by -P -F.
type tmuxClient struct {
	path string
}

func (c tmuxClient) run(args ...string) (string, error) {
	cmd := exec.Command(c.path, args...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("tmux %s: %s", args[0], cmp.Or(strings.TrimSpace(stderr.String()), err.Error()))
	}
	return strings.TrimSpace(string(out)), nil
}

func (c tmuxClient) checkVersion() error {
	version, err := c.run("-V")
	if err != nil {
		return err
	}
	var major, minor int
	number := strings.TrimPrefix(strings.TrimPrefix(version, "tmux "), "next-")
	if _, err := fmt.Sscanf(number, "%d.%d", &major, &minor); err != nil || major < 3 || major == 3 && minor < 3 {
		return fmt.Errorf("the built-in launcher requires tmux 3.3 or newer, found %q", version)
	}
	return nil
}

type tmuxWindow struct {
	session, window, pane string
}

var windowIDs = regexp.MustCompile(`^\$[0-9]+ @[0-9]+ %[0-9]+$`)
var paneID = regexp.MustCompile(`^%[0-9]+$`)

// Build a detached window with no SSH activity until the entire layout is
// ready. The first pane waits locally until respawn-pane replaces it.
func (c tmuxClient) create(o tmuxOptions) (tmuxWindow, error) {
	const format = "#{session_id} #{window_id} #{pane_id}"
	var win tmuxWindow
	var windows []string
	if o.current {
		out, err := c.run("list-windows", "-F", "#{window_name}")
		if err != nil {
			return win, err
		}
		windows = strings.Split(out, "\n")
	}
	for n := 0; ; n++ {
		name := fmt.Sprintf("%s-%d", cmp.Or(o.name, "cssh"), n)
		args := []string{"new-session", "-d", "-s", name}
		if o.current {
			if slices.Contains(windows, name) {
				continue
			}
			args = []string{"new-window", "-d"}
		}
		args = append(args, "-P", "-F", format, "-n", name, c.path, "wait-for", "cssh-setup-"+name)
		out, err := c.run(args...)
		if err != nil {
			// Let the tmux server claim the name atomically, never join a
			// similarly named session or split a pane in someone else's window.
			if !o.current && strings.Contains(err.Error(), "duplicate session: "+name) {
				continue
			}
			return win, err
		}
		if !windowIDs.MatchString(out) {
			return win, fmt.Errorf("unexpected tmux session, window and pane IDs %q", out)
		}
		ids := strings.Fields(out)
		return tmuxWindow{ids[0], ids[1], ids[2]}, nil
	}
}

func (c tmuxClient) prepare(win tmuxWindow, hosts []Host, sync bool) ([]string, error) {
	panes := []string{win.pane}
	for i, host := range hosts {
		if i > 0 {
			pane, err := c.run("split-window", "-d", "-P", "-F", "#{pane_id}", "-t", panes[i-1], "")
			if err != nil {
				return nil, fmt.Errorf("creating pane for %s: %w", host.Name, err)
			}
			if !paneID.MatchString(pane) {
				return nil, fmt.Errorf("unexpected tmux pane ID %q", pane)
			}
			panes = append(panes, pane)
			if _, err := c.run("select-layout", "-t", win.window, "tiled"); err != nil {
				return nil, err
			}
		}
		if _, err := c.run("set-option", "-p", "-t", panes[i], "pane-border-format", host.Name); err != nil {
			return nil, err
		}
	}
	if _, err := c.run("set-option", "-w", "-t", win.window, "pane-border-status", "top"); err != nil {
		return nil, err
	}
	mode := "off"
	if sync {
		mode = "on"
	}
	_, err := c.run("set-option", "-w", "-t", win.window, "synchronize-panes", mode)
	return panes, err
}

func (o tmuxOptions) launch(hosts []Host, output io.Writer) (err error) {
	inside := os.Getenv("TMUX") != ""
	if o.current && !inside {
		return errors.New("--current needs an existing tmux session")
	}
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		return fmt.Errorf("tmux was not found on PATH. %s", tmuxInstallHint(runtime.GOOS))
	}
	c := tmuxClient{path: tmux}
	if err := c.checkVersion(); err != nil {
		return err
	}
	program, err := exec.LookPath(cmp.Or(o.program, "ssh"))
	if err != nil {
		return fmt.Errorf("SSH program: %w", err)
	}
	program, err = filepath.Abs(program)
	if err != nil {
		return err
	}
	win, err := c.create(o)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			command, id := "kill-session", win.session
			if o.current {
				command, id = "kill-window", win.window
			}
			_, cleanup := c.run(command, "-t", id)
			err = errors.Join(err, cleanup)
		}
	}()
	if inside && !o.current {
		if _, err := c.run("set-option", "-t", win.session, "detach-on-destroy", "no-detached"); err != nil {
			return err
		}
	}
	panes, err := c.prepare(win, hosts, !o.noSync)
	if err != nil {
		return err
	}
	for i, host := range hosts {
		// Pass separate argv elements to tmux so the shell never parses
		// inventory fields, SSH options or executable paths as a command.
		args := []string{"respawn-pane", "-k", "-t", panes[i], program}
		args = append(args, o.sshArgs...)
		args = append(args, host.target())
		if _, err := c.run(args...); err != nil {
			return fmt.Errorf("starting %s: %w", host.Name, err)
		}
	}
	command, target := "attach-session", win.session
	if o.current {
		command, target = "select-window", win.window
	} else if inside {
		command = "switch-client"
	}
	cmd := exec.Command(c.path, command, "-t", target)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, output, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("tmux %s: %w", command, err)
	}
	return nil
}
