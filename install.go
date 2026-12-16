package main

import (
	"cmp"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

// Resolve existing symlinks even when the installer hasn't created the last
// directories or the executable yet. This keeps the preview and runtime in sync.
func resolvedPath(path string) string {
	path = filepath.Clean(path)
	parent := filepath.Dir(path)
	if parent == path {
		return path
	}
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	return filepath.Join(resolvedPath(parent), filepath.Base(path))
}

// A stable per-installation reference, independent of the binary's contents.
func settingsPath(home, exe string) string {
	id := sha256.Sum256([]byte(resolvedPath(home) + "\x00" + resolvedPath(exe)))
	return filepath.Join(home, fmt.Sprintf(".cluster-ssh-%x.env", id[:8]))
}

func writeSettings(file, database, launcher string) error {
	if strings.ContainsAny(database+launcher, "\r\n") {
		return errors.New("settings paths cannot contain line breaks")
	}
	values := "CSSH_DB=" + database + "\nCSSH_RUNNER=" + launcher + "\n"
	return writeNew(file, strings.NewReader(values), 0600)
}

// The dotfile contains literal paths. Never source it or evaluate shell syntax.
// Leave missing defaults unset so the caller can distinguish first use.
func installedPaths(file, database, launcher string, installing bool) (string, string, error) {
	data, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return database, launcher, nil
	}
	if err != nil {
		return "", "", err
	}
	values := make(map[string]string)
	for i, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, _ := strings.Cut(line, "=")
		if (key != "CSSH_DB" && key != "CSSH_RUNNER") || values[key] != "" || !(filepath.IsAbs(value) || key == "CSSH_RUNNER" && value == builtinLauncher) {
			return "", "", fmt.Errorf("%s:%d: expected a unique CSSH_DB or CSSH_RUNNER with an absolute path, or CSSH_RUNNER=builtin", file, i+1)
		}
		values[key] = value
	}
	if values["CSSH_DB"] == "" || values["CSSH_RUNNER"] == "" {
		return "", "", fmt.Errorf("%s needs both CSSH_DB and CSSH_RUNNER", file)
	}
	if database == "" {
		database = values["CSSH_DB"]
		// A disconnected drive or a typo must not create a blank inventory.
		if _, err := os.Stat(database); err != nil && !(installing && errors.Is(err, os.ErrNotExist)) {
			return "", "", fmt.Errorf("database configured in %s: %w", file, err)
		}
	}
	if launcher == "" {
		launcher = values["CSSH_RUNNER"]
		// Recognise the former default only in saved settings. An explicit
		// --launcher or CSSH_RUNNER can still select this exact executable.
		if launcher == filepath.Join(filepath.Dir(file), "bin", "tmux-cssh") {
			launcher = builtinLauncher
		}
	}
	return database, launcher, nil
}

// A cancelled installation must not create or initialise a source database.
func installSource(path string) (*sql.DB, error) {
	return readOnlyDB(path, 5000)
}

func readOnlyDB(path string, timeoutMS int) (*sql.DB, error) {
	u := url.URL{Scheme: "file", Path: path, RawQuery: fmt.Sprintf("mode=ro&_pragma=busy_timeout(%d)", timeoutMS)}
	return sql.Open("sqlite", u.String())
}

// Prefer writable entries under HOME in PATH order. Ignore relative and
// world-writable directories. Checking permissions creates no probe files.
func suggestBin(home string) (string, bool) {
	const writeAndSearch = 3 // W_OK | X_OK
	first := ""
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if !filepath.IsAbs(dir) {
			continue
		}
		dir = filepath.Clean(dir)
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() || info.Mode().Perm()&0002 != 0 || syscall.Access(dir, writeAndSearch) != nil {
			continue
		}
		if strings.HasPrefix(dir, filepath.Clean(home)+string(os.PathSeparator)) {
			return dir, true
		}
		if first == "" {
			first = dir
		}
	}
	if first != "" {
		return first, true
	}
	return filepath.Join(home, ".local", "bin"), false
}

func expandHome(s, home string) string {
	for _, prefix := range []string{"~", "$HOME"} {
		if s == prefix || strings.HasPrefix(s, prefix+"/") {
			return filepath.Join(home, s[len(prefix):])
		}
	}
	return s
}

type databaseAction string

const (
	copyInventory  databaseAction = "Copy current inventory"
	blankInventory databaseAction = "Create a blank database (0 hosts, 0 groups)"
	useInventory   databaseAction = "Use existing database in place"
)

type installPlan struct {
	binary, database, settings, launcher string
	completion                           string
	action                               databaseAction
	reuseSettings                        bool
}

func (a *app) install(exe, home string) error {
	fmt.Fprintln(a.out, "Install cssh")
	checkTmux(a.out, true)
	fmt.Fprintln(a.out, "Enter accepts a suggestion. Type ! to cancel. Existing files are protected.")
	plan, err := a.planInstall(home)
	if errors.Is(err, cancel) || errors.Is(err, io.EOF) {
		fmt.Fprintln(a.out, "Installation cancelled.")
		return nil
	}
	if err != nil {
		return err
	}
	if err := a.copyInstall(exe, plan); err != nil {
		return fmt.Errorf("installation failed: %w", err)
	}
	fmt.Fprintf(a.out, "Installed %s\n", plan.binary)
	if plan.completion != "" {
		fmt.Fprintf(a.out, "Installed Bash completion in %s\n", plan.completion)
		fmt.Fprintln(a.out, `Load it now with source "$HOME/.local/share/bash-completion/completions/cssh"`)
	}
	if !slices.ContainsFunc(filepath.SplitList(os.Getenv("PATH")), func(dir string) bool {
		return filepath.Clean(dir) == filepath.Dir(plan.binary)
	}) {
		fmt.Fprintln(a.out, "The installation directory is outside PATH. Use the full executable path.")
	}
	return nil
}

func (a *app) planInstall(home string) (installPlan, error) {
	var p installPlan
	dir, found := suggestBin(home)
	if !found {
		fmt.Fprintln(a.out, "No suitable writable directory on PATH. Suggesting ~/.local/bin.")
	}
	askPath := func(label, def string, executable bool) (string, error) {
		for {
			s, err := a.ask(fmt.Sprintf("%s [%s]", label, def))
			if err != nil {
				return "", err
			}
			if s == "" {
				s = def
			}
			if executable && s == builtinLauncher {
				return s, nil
			}
			s = expandHome(s, home)
			if executable {
				resolved, err := exec.LookPath(s)
				if err != nil {
					fmt.Fprintf(a.out, "Cannot use %q. Enter an executable path or command on PATH.\n", s)
					continue
				}
				s = resolved
			}
			return filepath.Abs(s)
		}
	}
	dir, err := askPath("Install directory", dir, false)
	if err != nil {
		return p, err
	}
	p.binary = filepath.Join(dir, "cssh")
	p.settings = settingsPath(home, p.binary)
	savedDB, savedLauncher, err := installedPaths(p.settings, "", "", true)
	if err != nil {
		return p, err
	}
	p.reuseSettings = savedDB != ""
	if p.reuseSettings {
		fmt.Fprintf(a.out, "Found %s. Keep these settings or choose another installation directory.\n", p.settings)
	}
	dest, err := askPath("Database directory or .db file", cmp.Or(savedDB, filepath.Join(dir, "cssh.db")), false)
	if err != nil {
		return p, err
	}
	info, statErr := os.Stat(dest)
	if (statErr == nil && info.IsDir()) || (statErr != nil && !isDatabaseFile(dest)) {
		dest = filepath.Join(dest, "cssh.db")
	}
	p.database = dest
	if p.reuseSettings && p.database != savedDB {
		return p, fmt.Errorf("%s specifies another database: %w", p.settings, os.ErrExist)
	}
	p.action, err = a.chooseDatabase(dest)
	if err != nil {
		return p, err
	}

	suggestion := cmp.Or(savedLauncher, a.launcher, builtinLauncher)
	if _, err := exec.LookPath(suggestion); suggestion != builtinLauncher && err != nil {
		if p.reuseSettings {
			return p, fmt.Errorf("please update CSSH_RUNNER in %s before reinstalling: %w", p.settings, err)
		}
		suggestion = builtinLauncher
	}
	p.launcher, err = askPath("Launcher (builtin for tmux or an external executable)", suggestion, true)
	if err != nil {
		return p, err
	}
	if strings.ContainsAny(p.database+p.launcher, "\r\n") {
		return p, errors.New("settings paths cannot contain line breaks")
	}
	if p.reuseSettings && p.launcher != savedLauncher {
		return p, fmt.Errorf("%s specifies another launcher: %w", p.settings, os.ErrExist)
	}
	completion := filepath.Join(home, ".local", "share", "bash-completion", "completions", "cssh")
	if _, err := os.Lstat(completion); errors.Is(err, os.ErrNotExist) {
		for {
			answer, err := a.ask("Install Bash completion? [Y/n]")
			if err != nil {
				return p, err
			}
			switch strings.ToLower(answer) {
			case "", "y", "yes":
				p.completion = completion
			case "n", "no":
			default:
				fmt.Fprintln(a.out, "Please enter y or n.")
				continue
			}
			break
		}
	} else if err == nil {
		fmt.Fprintf(a.out, "Keeping existing Bash completion at %s\n", completion)
	} else {
		fmt.Fprintf(a.out, "Skipping Bash completion. Cannot inspect %s\n", completion)
	}
	fmt.Fprintf(a.out, "\n  Executable  %s\n  Database    %s\n  Launcher    %s\n  Settings    %s\n\n", p.binary, p.database, p.launcher, p.settings)
	if p.completion != "" {
		fmt.Fprintf(a.out, "  Bash completion  %s\n", p.completion)
	}
	fmt.Fprintln(a.out, " ", p.action)
	return p, a.confirm("Install these files?")
}

// Inspect the destination read-only. Opening it through openDB would create
// tables even if the user cancelled or selected an unrelated SQLite file.
func existingInventory(path string) (Inventory, error) {
	return readInventory(path, 5000)
}

func readInventory(path string, timeoutMS int) (Inventory, error) {
	db, err := readOnlyDB(path, timeoutMS)
	var inv Inventory
	if err == nil {
		defer db.Close()
		inv, err = snapshot(db)
	}
	return inv, err
}

func (a *app) chooseDatabase(dest string) (databaseAction, error) {
	if _, err := os.Lstat(dest); !errors.Is(err, os.ErrNotExist) {
		inv, err := existingInventory(dest)
		if err != nil {
			return "", fmt.Errorf("cannot use %s as a cssh database: %w", dest, err)
		}
		fmt.Fprintf(a.out, "Found %d hosts and %d groups in %s. This database will be used in place.\n",
			len(inv.Hosts), len(inv.Groups), dest)
		return useInventory, nil
	}
	if _, err := os.Stat(a.path); errors.Is(err, os.ErrNotExist) {
		fmt.Fprintf(a.out, "No source database found at %s. Starting with a blank inventory.\n", a.path)
		return blankInventory, nil
	}
	inv, err := snapshot(a.db)
	if err != nil {
		return "", fmt.Errorf("cannot read source inventory %s: %w", a.path, err)
	}
	fmt.Fprintf(a.out, "Current inventory: %d hosts and %d groups in %s\n", len(inv.Hosts), len(inv.Groups), a.path)
	for {
		choice, err := a.ask("[C]opy current inventory or create a [B]lank database [C]")
		if err != nil {
			return "", err
		}
		switch strings.ToLower(choice) {
		case "", "c", "copy":
			return copyInventory, nil
		case "b", "blank":
			return blankInventory, nil
		default:
			fmt.Fprintln(a.out, "Enter C to copy or B to start blank.")
		}
	}
}

func isDatabaseFile(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".db", ".sqlite", ".sqlite3":
		return true
	}
	return false
}

// Create files exclusively. If any step fails, remove only files created by
// this attempt. Copy the executable last so it never runs without its settings.
func (a *app) copyInstall(exe string, p installPlan) (err error) {
	src, err := os.Open(exe)
	if err != nil {
		return err
	}
	defer src.Close()
	if p.reuseSettings {
		// The user may have changed or removed the file during confirmation.
		db, runner, err := installedPaths(p.settings, "", "", true)
		if err != nil {
			return err
		}
		if db != p.database || runner != p.launcher {
			return fmt.Errorf("settings changed during installation. Please review %s", p.settings)
		}
	}
	for _, dir := range []string{filepath.Dir(p.binary), filepath.Dir(p.database)} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
	}
	if p.completion != "" {
		if err := os.MkdirAll(filepath.Dir(p.completion), 0700); err != nil {
			return err
		}
		if err := writeNew(p.completion, strings.NewReader(bashCompletion), 0600); err != nil {
			return err
		}
		defer func() {
			if err != nil {
				err = errors.Join(err, os.Remove(p.completion))
			}
		}()
	}
	created, err := a.installDatabase(p)
	defer func() {
		if err != nil && created {
			err = errors.Join(err, os.Remove(p.database))
		}
	}()
	if err != nil {
		return err
	}
	if !p.reuseSettings {
		if err := writeSettings(p.settings, p.database, p.launcher); err != nil {
			return err
		}
	}
	if err := writeNew(p.binary, src, 0755); err != nil {
		if p.reuseSettings {
			return err
		}
		return errors.Join(err, os.Remove(p.settings))
	}
	return nil
}

// Report ownership separately from success so rollback can clean up a
// partially initialised new file, but never a pre-existing database.
func (a *app) installDatabase(p installPlan) (created bool, err error) {
	switch p.action {
	case useInventory:
		// The file might have disappeared during the confirmation prompt.
		_, err = existingInventory(p.database)
	case blankInventory:
		create := func(path string, flags int, mode os.FileMode) (*os.File, error) {
			file, err := os.OpenFile(path, flags|os.O_EXCL, mode)
			created = err == nil
			return file, err
		}
		var db *sql.DB
		db, err = openDBWith(p.database, create, sql.Open)
		if err == nil {
			err = db.Close()
		}
	case copyInventory:
		backup := *a
		backup.out = io.Discard
		err = backup.transfer([]string{"backup", p.database})
		created = err == nil
	default:
		err = errors.New("no database action selected")
	}
	return created, err
}

func writeNew(path string, src io.Reader, mode os.FileMode) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, src)
	if err = errors.Join(err, f.Close()); err != nil {
		return errors.Join(err, os.Remove(path))
	}
	return nil
}
