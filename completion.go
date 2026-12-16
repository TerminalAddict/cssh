package main

import (
	_ "embed"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

//go:embed completion.bash
var bashCompletion string

func completionScript(exe string) string {
	// Quote a literal absolute filename even when it contains shell metacharacters.
	return strings.Replace(bashCompletion, "@CSSH_BINARY@", strings.ReplaceAll(exe, "'", "'\\''"), 1)
}

// Tab completion is a read-only path. Never call openDB, initialise settings,
// or dispatch the command line the user is still composing.
func completionInventory(path string, executable, homeDir func() (string, error)) Inventory {
	if path == "" {
		exe, exeErr := executable()
		home, homeErr := homeDir()
		if exeErr != nil || homeErr != nil || !filepath.IsAbs(home) {
			return Inventory{}
		}
		saved, _, err := installedPaths(settingsPath(home, exe), "", builtinLauncher, false)
		if err != nil {
			return Inventory{}
		}
		path = saved
		if path == "" {
			path = filepath.Join(filepath.Dir(exe), "cssh.db")
		}
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return Inventory{}
	}
	if info, err := os.Stat(abs); err != nil || !info.Mode().IsRegular() {
		return Inventory{}
	}
	// Avoid blocking an interactive shell while another process is writing.
	inv, err := readInventory(abs, 50)
	if err != nil {
		return Inventory{}
	}
	return inv
}

// The last argument is the partial word, including an empty string after a space.
// Delimit with NUL so Bash never has to split, expand or evaluate inventory text.
func complete(args []string, executable, homeDir func() (string, error), out io.Writer) {
	if len(args) == 0 {
		return
	}
	cur := args[len(args)-1]
	words := args[:len(args)-1]
	var opts tmuxOptions
	path, launcher := os.Getenv("CSSH_DB"), ""
	rest, err := opts.parse(words, &path, &launcher)
	var candidates []string
	if err == nil {
		inv := completionInventory(path, executable, homeDir)
		candidates = inv.completions(rest, cur)
	} else if words[len(words)-1] == "--launcher" {
		candidates = []string{builtinLauncher}
	}
	seen := map[string]bool{}
	for _, s := range candidates {
		if s != "" && !seen[s] && strings.HasPrefix(s, cur) && strings.IndexFunc(s, unsafeDisplay) < 0 {
			fmt.Fprintf(out, "%s%c", s, 0)
			seen[s] = true
		}
	}
}

func (inv Inventory) completions(words []string, cur string) []string {
	if len(words) == 0 {
		cmds := strings.Fields("manage host group connect import export backup completion help -h --help --install --settings-path --version --check-for-updates --update --db --launcher --current --session --no-sync --ssh-program --ssh-arg")
		return append(cmds, inv.selectorCompletions(nil, cur, false)...)
	}
	switch words[0] {
	case "completion":
		if len(words) == 1 {
			return []string{"bash"}
		}
	case "host", "group":
		return inv.recordCompletions(words, cur)
	case "import":
		if len(words) == 2 {
			return []string{"--replace"}
		}
	case "connect":
		return inv.selectorCompletions(words[1:], cur, true)
	case "manage", "export", "backup", "help", "-h", "--help", "--version", "--settings-path", "--check-for-updates", "--update", "--install":
		return nil
	default:
		return inv.selectorCompletions(words, cur, false)
	}
	return nil
}

func (inv Inventory) values(key string) []string {
	var result []string
	for _, h := range inv.Hosts {
		switch key {
		case "--location":
			result = append(result, strings.TrimSpace(h.Location))
		case "--customer":
			result = append(result, h.Customer)
		case "--username", "--user":
			result = append(result, h.Username)
		}
	}
	return result
}

func (inv Inventory) hostNames(except []string) []string {
	var names []string
	for _, h := range inv.Hosts {
		if !slices.Contains(except, h.Name) {
			names = append(names, h.Name)
		}
	}
	return names
}

func (inv Inventory) selectorCompletions(words []string, cur string, connect bool) []string {
	var list, all, anyGroup, dry, location bool
	groups := map[string]bool{}
	var hosts []string
	for i := 0; i < len(words); i++ {
		arg := words[i]
		switch arg {
		case "--list", "-l":
			list = true
		case "--all", "-a":
			all = true
		case "--any":
			anyGroup = true
		case "--dry-run":
			dry = true
		default:
			if list && arg == "--location" {
				if i+1 == len(words) {
					return inv.values(arg)
				}
				location = true
				i++
			} else if list || strings.HasPrefix(arg, "-") {
				if g, err := inv.group(arg); err == nil {
					groups[g.Name] = true
				}
			} else {
				hosts = append(hosts, arg)
			}
		}
	}
	if connect && !list && !all && !anyGroup && len(groups) == 0 && !strings.HasPrefix(cur, "-") {
		return inv.hostNames(hosts)
	}
	var result []string
	if !dry && !list {
		result = append(result, "--dry-run")
	}
	if !list && !dry && len(hosts) == 0 {
		result = append(result, "-l", "--list")
	}
	if list && !location {
		result = append(result, "--location")
	}
	if all {
		return result
	}
	if len(groups) == 0 && !anyGroup {
		if !list && (connect || dry) {
			result = append(result, inv.hostNames(hosts)...)
		}
		if len(hosts) == 0 {
			result = append(result, "-a", "--all")
		}
	}
	if len(hosts) > 0 {
		return result
	}
	if !anyGroup {
		result = append(result, "--any")
	}
	for _, g := range inv.Groups {
		if groups[g.Name] {
			continue
		}
		if list && !strings.HasPrefix(cur, "-") {
			result = append(result, g.Name)
			result = append(result, strings.Fields(g.Aliases)...)
		} else {
			result = append(result, g.selectionFlags()...)
		}
	}
	return result
}

func (inv Inventory) recordCompletions(words []string, cur string) []string {
	host := words[0] == "host"
	if len(words) == 1 {
		actions := strings.Fields("list show add update rename delete -h --help")
		if !host {
			actions = append(actions, "include", "exclude")
		}
		return actions
	}
	var names []string
	for _, g := range inv.Groups {
		names = append(names, g.Name)
	}
	action := words[1]
	if len(words) == 2 {
		switch action {
		case "list", "-h", "--help", "add":
			return nil
		}
		if host {
			return inv.hostNames(nil)
		}
		return names
	}
	if !host && (action == "include" || action == "exclude") {
		g, err := inv.group(words[2])
		if err != nil {
			return nil
		}
		var result []string
		for _, h := range inv.Hosts {
			if slices.Contains(h.Groups, g.Name) == (action == "exclude") && !slices.Contains(words[3:], h.Name) {
				result = append(result, h.Name)
			}
		}
		return result
	}
	if action != "add" && action != "update" {
		return nil
	}
	options := strings.Fields("--name --description --exclude-from-all")
	if host {
		options = append(options, "--ip", "--port", "--username", "--user", "--groups", "--location", "--customer")
	} else {
		options = append(options, "--aliases", "--short", "-s")
	}
	for i := 3; i < len(words); i++ {
		key := words[i]
		if key == "--exclude-from-all" {
			continue
		}
		i++
		if i == len(words) {
			if key == "--exclude-from-all=" {
				return []string{"true", "false"}
			}
			if key == "--groups" {
				prefix := cur[:strings.LastIndex(cur, ",")+1]
				used := splitNames(prefix)
				var result []string
				for _, name := range names {
					if !slices.Contains(used, name) {
						result = append(result, prefix+name)
					}
				}
				return result
			}
			return inv.values(key)
		}
	}
	return options
}
