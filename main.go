package main

import (
	"bufio"
	"cmp"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
)

// Release builds set this at link time. Local builds identify themselves as dev.
var version = "dev"

type app struct {
	db                       *sql.DB
	path, launcher, settings string
	tmux                     tmuxOptions
	out                      io.Writer
	input                    *bufio.Scanner
}

func main() {
	runCLI(os.Args[1:], os.Stderr, os.Exit)
}

func runCLI(args []string, stderr io.Writer, exit func(int)) {
	if err := run(args); err != nil {
		fmt.Fprintln(stderr, "cssh:", tableText(err.Error()))
		exit(1)
	}
}

func run(args []string) error {
	return runWithPaths(args, os.Executable, os.UserHomeDir)
}

func runWithPaths(args []string, executable, homeDir func() (string, error)) error {
	if len(args) > 0 && args[0] == "__complete" {
		complete(args[1:], executable, homeDir, os.Stdout)
		return nil
	}
	path, launcher := os.Getenv("CSSH_DB"), os.Getenv("CSSH_RUNNER")
	var opts tmuxOptions
	args, err := opts.parse(args, &path, &launcher)
	if err != nil {
		return err
	}
	if len(args) > 0 {
		switch args[0] {
		case "completion":
			if len(args) != 2 || args[1] != "bash" {
				return errors.New("usage: cssh completion bash")
			}
			exe, err := executable()
			if err != nil {
				return err
			}
			fmt.Print(completionScript(exe))
			return nil
		case "--version", "--check-for-updates", "--update":
			if len(args) != 1 {
				return fmt.Errorf("usage: cssh %s", args[0])
			}
			u := updater{current: version, platform: runtime.GOOS + "-" + runtime.GOARCH, executable: executable, out: os.Stdout}
			return u.run(args[0])
		}
	}
	install := len(args) > 0 && args[0] == "--install"
	if install && len(args) != 1 {
		return errors.New("usage: cssh [--db SOURCE] [--launcher PROGRAM] --install")
	}
	settingsOnly := len(args) > 0 && args[0] == "--settings-path"
	if settingsOnly && len(args) != 1 {
		return errors.New("usage: cssh --settings-path")
	}
	// A fully specified invocation still works without a home directory.
	var exe, home, settings string
	var firstRun bool
	if path == "" || launcher == "" || install || settingsOnly {
		exe, err = executable()
		if err != nil {
			return fmt.Errorf("locating cssh for the default database: %w", err)
		}
		home, err = homeDir()
		if err != nil {
			return fmt.Errorf("locating settings and the default launcher: %w", err)
		}
		if !filepath.IsAbs(home) {
			return errors.New("HOME must be an absolute directory")
		}
		settings = settingsPath(home, exe)
		if settingsOnly {
			fmt.Println(settings)
			return nil
		}
		path, launcher, err = installedPaths(settings, path, launcher, install)
		if err != nil {
			return err
		}
		if path == "" {
			path = filepath.Join(filepath.Dir(exe), "cssh.db")
			firstRun = !install
		}
		launcher = cmp.Or(launcher, builtinLauncher)
	}
	if opts.configured() && (launcher != builtinLauncher || install) {
		return errors.New("tmux options require the built-in launcher and cannot be used during installation")
	}
	var db *sql.DB
	if install {
		path, err = filepath.Abs(path)
		if err == nil {
			db, err = installSource(path)
		}
	} else if len(args) == 0 || args[0] == "--help" || args[0] == "-h" || args[0] == "help" {
		if _, statErr := os.Stat(path); errors.Is(statErr, os.ErrNotExist) {
			db, err = openDB(path)
		} else {
			db, err = readOnlyDB(path, 5000)
			if err == nil {
				_, err = snapshot(db)
				if err != nil {
					db.Close()
				}
			}
		}
	} else {
		db, err = openDB(path)
	}
	if err != nil {
		return fmt.Errorf("opening %s: %w", path, err)
	}
	defer db.Close()
	if firstRun {
		// A one-off launcher override must never become a permanent setting.
		if err := writeSettings(settings, path, builtinLauncher); err != nil {
			return fmt.Errorf("creating default settings %s: %w", settings, err)
		}
		checkTmux(os.Stderr, false)
	}
	a := app{db: db, path: path, launcher: launcher, settings: settings, tmux: opts, out: os.Stdout, input: bufio.NewScanner(os.Stdin)}
	if install {
		return a.install(exe, home)
	}
	return a.dispatch(args)
}

func (a *app) dispatch(args []string) error {
	if len(args) == 0 {
		args = []string{"--help"}
	}
	switch args[0] {
	case "manage":
		if len(args) != 1 {
			return errors.New("usage: cssh manage")
		}
		return a.manage()
	case "import", "export", "backup":
		return a.transfer(args)
	case "host", "group":
		return a.records(args)
	}
	inv, err := snapshot(a.db)
	if err != nil {
		return err
	}
	switch args[0] {
	case "-h", "--help", "help":
		a.help(inv)
		return nil
	case "connect":
		args = args[1:]
	default:
		if !strings.HasPrefix(args[0], "-") {
			return fmt.Errorf("unknown command %q. Use connect HOST or --help", args[0])
		}
	}
	sel, err := selection(inv, args)
	if err != nil {
		return err
	}
	if sel.preview {
		for _, h := range sel.hosts {
			fmt.Fprintln(a.out, h.target())
		}
		return nil
	}
	if sel.list {
		listHosts(a.out, inv, sel)
		return nil
	}
	return a.launch(sel.hosts)
}

func (a *app) help(inv Inventory) {
	fmt.Fprintln(a.out, `cssh   ·   ClusterSSH inventory

  cssh manage                           Interactive manager
  cssh --install                        Install cssh with private settings in $HOME
                                        Copy, reuse or create a blank database
                                        Check for tmux and offer Bash completion
  cssh completion bash                  Print the Bash completion script
                                        Load it with source <(cssh completion bash)
  cssh --settings-path                  Print this copy's settings file path
  cssh --version                        Print the build version without opening the database
  cssh --check-for-updates              Check GitHub for a newer release
  cssh --update                         Verify and replace this executable with the newer release
  cssh host --help                      Host commands and optional fields
  cssh group --help                     Group commands and memberships
  cssh [--dry-run] [--any] --GROUP ...  Select groups, matching every group by default
  cssh connect [--dry-run] HOST ...     Select individual hosts

Groups`)
	t := tabwriter.NewWriter(a.out, 0, 4, 3, ' ', 0)
	for _, g := range inv.Groups {
		desc := g.Description
		if desc == "" {
			desc = g.Name + " hosts"
		}
		if g.Exclude {
			desc += " (excluded from --all)"
		}
		fmt.Fprintf(t, "  %s\t%s\n", strings.Join(g.selectionFlags(), ", "), tableText(desc))
	}
	t.Flush()
	var individual []string
	for _, h := range inv.Hosts {
		if h.Exclude {
			individual = append(individual, h.Name)
		}
	}
	if len(individual) > 0 {
		fmt.Fprintf(a.out, "\nHosts individually excluded from --all\n  %s\n", strings.Join(individual, ", "))
	}
	fmt.Fprintf(a.out, `
  -l, --list [GROUP ...]   List by group, or match every named group by default
                           Hosts with no groups appear last under Ungrouped.
  -l --location "NAME"     Filter by full location name, ignoring case
      --list --all         Show the hosts selected by --all without connecting
  -a, --all                Select %d of %d hosts after host and group exclusions
                           Includes ungrouped hosts unless excluded individually.
      --any                Match at least one of the named groups
      --dry-run            Print launcher targets without connecting
  -h, --help               Show this help

Listing examples (no connections)
  ./cssh -l ubuntu nx          Hosts in both Ubuntu and NX (AND, the default)
  ./cssh -l --any ubuntu nx    Hosts in Ubuntu, NX or both (OR)
  Each matching host appears once, even if it belongs to both groups.

  Quote names with spaces. The location must match even with --any.
  ./cssh -l --location "North Office"            All hosts at this location
  ./cssh -l --location "North Office" ubuntu     Ubuntu hosts there
  ./cssh -l --location "North Office" ubuntu nx  Hosts there in both groups
  ./cssh -l --location "North Office" --all      Hosts there after exclusions
  Only the last example applies host and group exclusions.

Built-in tmux launcher (options before the command or groups)
  Requires tmux 3.3+ and ssh. Each host gets a labelled pane.
  By default, typing goes to EVERY pane in the new window.
  --no-sync             Type in one pane at a time, e.g. for login prompts
  --current             Open a new window in your current tmux session
  --session NAME        Name the session or window NAME-0, NAME-1, ...
  --ssh-program PATH    Use this program in the panes instead of ssh
  --ssh-arg ARG         Add one SSH argument. Repeat for multiple arguments.
  --launcher builtin    Use built-in tmux even if an external launcher is set
  --launcher PROGRAM    Pass all selected targets to a custom launcher

Import, export and backup
  cssh import FILE [--replace]    Load CSV into an empty or explicitly replaced database
  cssh export FILE_OR_DIRECTORY   Write a new CSV, use . for the current directory
  cssh backup [FILE]              Save a SQLite snapshot

Testing (from the project directory)
  ./test.sh                         Run local tests, coverage and security scans
                                    SSH tests use 127.0.0.1 only
  ./scan.sh                         Run ShellCheck and query the Go vulnerability database
  ./cssh connect --dry-run HOST     Preview the destination without connecting

Live SSH check (one inventory host)
  ./cssh --launcher ./check-ssh.sh connect HOST
  Authenticate and disconnect immediately without running a remote command.
  Requires a trusted host key and public-key authentication. Ignores SSH config.
  See CSSH.md for key options and test details.

Paths (highest priority first)
  --db FILE and --launcher PROGRAM before the command
  CSSH_DB and CSSH_RUNNER in the environment, then ~/.cluster-ssh-<id>.env
  First use of the default inventory creates missing settings and checks tmux.

Active paths
`, len(inv.Hosts)-len(inv.allExclusions()), len(inv.Hosts))
	fmt.Fprintf(a.out, "  Database   %s\n  Launcher   %s\n", tableText(a.path), tableText(a.launcher))
	if a.settings != "" {
		fmt.Fprintf(a.out, "  Settings   %s\n", tableText(a.settings))
	}
}

type result struct {
	list, preview, byGroup bool
	hosts                  []Host
	groups                 map[string]bool
}

// Collect matches in database order, once per host even for overlapping groups.
func selection(inv Inventory, args []string) (result, error) {
	r := result{groups: make(map[string]bool)}
	var all, anyGroup bool
	var location string
	names := map[int64]bool{}
	if len(args) == 1 && args[0] == "--list=all" {
		args = []string{"--list"}
	}
	if len(args) == 2 && (args[0] == "--list" || args[0] == "-l") && args[1] == "all" {
		args = args[:1]
	}
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		switch arg {
		case "-a", "--all":
			all = true
			continue
		case "--any":
			anyGroup = true
			continue
		case "--dry-run":
			r.preview = true
			continue
		case "-l", "--list":
			r.list = true
			continue
		}
		// Scope this filter to listings so existing group names still work
		// for connections and host edits keep their own --location option.
		if r.list && (arg == "--location" || strings.HasPrefix(arg, "--location=")) {
			if location != "" {
				return r, errors.New("please specify only one --location per listing")
			}
			value, inline := strings.CutPrefix(arg, "--location=")
			if !inline {
				if len(args) == 0 || strings.HasPrefix(args[0], "-") {
					return r, errors.New(`--location needs a name, e.g. cssh -l --location "North Office"`)
				}
				value, args = args[0], args[1:]
			}
			location = strings.TrimSpace(value)
			if location == "" {
				return r, errors.New("--location needs a non-empty name")
			}
			continue
		}
		if strings.HasPrefix(arg, "--list=") {
			r.list = true
			arg = strings.TrimPrefix(arg, "--list=")
		}
		if r.list || strings.HasPrefix(arg, "-") {
			g, err := inv.group(arg)
			if err != nil {
				return r, err
			}
			r.groups[g.Name] = true
		} else {
			h, err := inv.host(arg)
			if err != nil {
				return r, err
			}
			names[h.ID] = true
		}
	}
	hasSelectors := len(r.groups)+len(names) > 0
	if all && (hasSelectors || anyGroup) {
		return r, errors.New("--all cannot be combined with individual hosts, groups or --any")
	}
	if len(names) > 0 && (len(r.groups) > 0 || anyGroup) {
		return r, errors.New("select individual hosts or groups in one call")
	}
	if !all && !hasSelectors {
		if !r.list || anyGroup || (r.preview && location == "") {
			return r, errors.New("select at least one host or group")
		}
		if location == "" {
			r.byGroup = true
			return r, nil
		}
	}
	var excluded map[string]string
	if all {
		excluded = inv.allExclusions()
	}
	for _, h := range inv.Hosts {
		if location != "" && !strings.EqualFold(strings.TrimSpace(h.Location), location) {
			continue
		}
		if !hasSelectors {
			if excluded[h.Name] == "" {
				r.hosts = append(r.hosts, h)
			}
			continue
		}
		hits := 0
		for _, group := range h.Groups {
			if r.groups[group] {
				hits++
			}
		}
		if names[h.ID] || (hits > 0 && (anyGroup || hits == len(r.groups))) {
			r.hosts = append(r.hosts, h)
		}
	}
	if len(r.hosts) == 0 && !r.list {
		return r, errors.New("no hosts matched")
	}
	return r, nil
}

func (a *app) launch(hosts []Host) error {
	if len(hosts) == 0 {
		return errors.New("no hosts matched")
	}
	if a.launcher == builtinLauncher {
		return a.tmux.launch(hosts, a.out)
	}
	args := make([]string, len(hosts))
	for i, h := range hosts {
		args[i] = h.target()
	}
	cmd := exec.Command(a.launcher, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, a.out, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("launcher %s: %w", a.launcher, err)
	}
	return nil
}

const hostUsage = `cssh host list | show NAME | delete NAME | rename OLD NEW
cssh host add NAME [options]
cssh host update NAME [options]
  --name NAME   --ip IP   --username USER   --port PORT
  --description TEXT   --customer TEXT   --location TEXT
  --exclude-from-all[=true|false]   Skip this host in --all. Group exclusions still apply.
  --groups NAME,NAME   Replace memberships. Use "" to clear a field.
  Omit --groups on add for an ungrouped host. Use --groups "" on update
  to remove all memberships. Set --exclude-from-all to skip the host in -a.`
const groupUsage = `cssh group list | show NAME | delete NAME | rename OLD NEW
cssh group add NAME [options]
cssh group update NAME [options]
  --name NAME   -s, --short LETTER   --aliases NAME,NAME
  --description TEXT   --exclude-from-all[=true|false]
  The group name automatically creates --NAME. Aliases are optional extra names.
  Shortcuts are optional. Use one unused letter or digit, e.g. t or -t.
  Reserved shortcuts are -h (--help), -a (--all) and -l (--list).
cssh group include NAME HOST [HOST ...]
cssh group exclude NAME HOST [HOST ...]`

func (a *app) records(args []string) error {
	return a.recordsFrom(args, nil)
}

func (a *app) recordsFrom(args []string, expected *Inventory) error {
	kind := args[0]
	usage := hostUsage
	if kind == "group" {
		usage = groupUsage
	}
	if len(args) == 1 || args[1] == "--help" || args[1] == "-h" {
		fmt.Fprintln(a.out, usage)
		return nil
	}
	action := args[1]
	if action == "list" && len(args) == 2 || action == "show" && len(args) == 3 {
		inv, err := snapshot(a.db)
		if err != nil {
			return err
		}
		if action == "list" {
			printTable(a.out, inv, kind)
			return nil
		}
		if kind == "host" {
			h, err := inv.host(args[2])
			if err != nil {
				return err
			}
			showHost(a.out, inv, h)
		} else {
			g, err := inv.group(args[2])
			if err != nil {
				return err
			}
			showGroup(a.out, inv, g)
		}
		return nil
	}
	if len(args) < 3 {
		return errors.New(usage)
	}
	name, opts := args[2], args[3:]
	if action == "rename" && len(opts) == 1 {
		action = "update"
		opts = []string{"--name", opts[0]}
	}
	err := change(a.db, expected, func(tx *sql.Tx, inv Inventory) error {
		switch {
		case action == "delete" && len(opts) == 0:
			if kind == "host" {
				h, err := inv.host(name)
				if err != nil {
					return err
				}
				_, err = tx.Exec("DELETE FROM hosts WHERE id=?", h.ID)
				return err
			}
			g, err := inv.group(name)
			if err != nil {
				return err
			}
			_, err = tx.Exec("DELETE FROM groups WHERE id=?", g.ID)
			return err
		case kind == "group" && (action == "include" || action == "exclude") && len(opts) > 0:
			g, err := inv.group(name)
			if err != nil {
				return err
			}
			query := "INSERT OR IGNORE INTO memberships(host_id,group_id) VALUES(?,?)"
			if action == "exclude" {
				query = "DELETE FROM memberships WHERE host_id=? AND group_id=?"
			}
			for _, host := range opts {
				h, err := inv.host(host)
				if err != nil {
					return err
				}
				if _, err = tx.Exec(query, h.ID, g.ID); err != nil {
					return err
				}
			}
			return nil
		case action == "add" || action == "update":
			if kind == "host" {
				return editHost(tx, inv, name, action == "add", opts)
			}
			return editGroup(tx, inv, name, action == "add", opts)
		}
		return errors.New(usage)
	})
	if err == nil {
		fmt.Fprintln(a.out, "Saved.")
	}
	return err
}

func parseOptions(f *flag.FlagSet, opts []string) error {
	f.SetOutput(io.Discard)
	if err := f.Parse(opts); err != nil {
		return err
	}
	if f.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", f.Arg(0))
	}
	return nil
}

func splitNames(value string) []string {
	return strings.Fields(strings.ReplaceAll(value, ",", " "))
}

func editHost(tx *sql.Tx, inv Inventory, name string, create bool, opts []string) error {
	h := Host{Name: name}
	if !create {
		var err error
		h, err = inv.host(name)
		if err != nil {
			return err
		}
	}
	f := flag.NewFlagSet("host", flag.ContinueOnError)
	f.StringVar(&h.Name, "name", h.Name, "")
	f.StringVar(&h.IP, "ip", h.IP, "")
	f.StringVar(&h.Username, "username", h.Username, "")
	f.StringVar(&h.Username, "user", h.Username, "")
	f.StringVar(&h.Description, "description", h.Description, "")
	f.StringVar(&h.Customer, "customer", h.Customer, "")
	f.StringVar(&h.Location, "location", h.Location, "")
	f.BoolVar(&h.Exclude, "exclude-from-all", h.Exclude, "")
	f.Func("port", "", func(s string) error {
		var err error
		h.Port, err = parsePort(s)
		return err
	})
	f.Func("groups", "", func(s string) error {
		h.Groups = nil
		for _, name := range splitNames(s) {
			g, err := inv.group(name)
			if err != nil {
				return err
			}
			if !slices.Contains(h.Groups, g.Name) {
				h.Groups = append(h.Groups, g.Name)
			}
		}
		return nil
	})
	if err := parseOptions(f, opts); err != nil {
		return err
	}
	return putHost(tx, h)
}

func editGroup(tx *sql.Tx, inv Inventory, name string, create bool, opts []string) error {
	g := Group{Name: name}
	if !create {
		var err error
		g, err = inv.group(name)
		if err != nil {
			return err
		}
	}
	f := flag.NewFlagSet("group", flag.ContinueOnError)
	currentShort := g.Short
	f.StringVar(&g.Name, "name", g.Name, "")
	f.StringVar(&g.Short, "s", g.Short, "")
	f.StringVar(&g.Short, "short", g.Short, "")
	f.StringVar(&g.Aliases, "aliases", g.Aliases, "")
	f.StringVar(&g.Description, "description", g.Description, "")
	f.BoolVar(&g.Exclude, "exclude-from-all", g.Exclude, "")
	if err := parseOptions(f, opts); err != nil {
		return err
	}
	short, err := inv.parseShortcut(g.Short, currentShort)
	if err != nil {
		return err
	}
	g.Short = short
	g.Aliases = normalizeAliases(g.Name, g.Aliases)
	return putGroup(tx, g)
}

func portString(n int) string {
	if n == 0 {
		return ""
	}
	return strconv.Itoa(n)
}

func members(inv Inventory, g Group) []string {
	var hosts []string
	for _, h := range inv.Hosts {
		if slices.Contains(h.Groups, g.Name) {
			hosts = append(hosts, h.Name)
		}
	}
	return hosts
}

func printTable(w io.Writer, inv Inventory, kind string) {
	t := tabwriter.NewWriter(w, 0, 4, 3, ' ', 0)
	if kind == "host" {
		excluded := inv.allExclusions()
		fmt.Fprintln(t, "#\tHOST\tTARGET\tGROUPS\tEXCLUDED FROM --all BY")
		for i, h := range inv.Hosts {
			fmt.Fprintf(t, "%d\t%s\t%s\t%s\t%s\n", i+1, h.Name, h.target(), strings.Join(h.Groups, ", "), cmp.Or(excluded[h.Name], "-"))
		}
	} else {
		fmt.Fprintln(t, "#\tGROUP\tOPTIONS\tHOSTS\tEXCLUDED\tDESCRIPTION")
		for i, g := range inv.Groups {
			fmt.Fprintf(t, "%d\t%s\t%s\t%d\t%t\t%s\n", i+1, g.Name, strings.Join(g.selectionFlags(), ", "), len(members(inv, g)), g.Exclude, tableText(g.Description))
		}
	}
	t.Flush()
}

func showHost(w io.Writer, inv Inventory, h Host) {
	fmt.Fprintf(w, "Host          %s\nIP            %s\nUsername      %s\nPort          %s\nDescription   %s\nCustomer      %s\nLocation      %s\nGroups        %s\n", h.Name, h.IP, h.Username, portString(h.Port), tableText(h.Description), tableText(h.Customer), tableText(h.Location), strings.Join(h.Groups, ", "))
	fmt.Fprintf(w, "Excluded from --all by  %s\n", cmp.Or(inv.allExclusions()[h.Name], "none"))
}
func showGroup(w io.Writer, inv Inventory, g Group) {
	fmt.Fprintf(w, "Group               %s\nOptions             %s\nDescription         %s\nExcluded from --all %t\nMembers             %s\n", g.Name, strings.Join(g.selectionFlags(), ", "), tableText(g.Description), g.Exclude, strings.Join(members(inv, g), ", "))
}
