package main

import (
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strconv"
	"strings"
)

var cancel = errors.New("cancelled")

func (a *app) ask(prompt string) (string, error) {
	fmt.Fprint(a.out, tableText(prompt)+" > ")
	if !a.input.Scan() {
		if err := a.input.Err(); err != nil {
			return "", err
		}
		return "", io.EOF
	}
	value := strings.TrimSpace(a.input.Text())
	if value == "!" {
		return "", cancel
	}
	return value, nil
}

func (a *app) confirm(prompt string) error {
	value, err := a.ask(prompt + " [y/N]")
	if err != nil {
		return err
	}
	if !strings.EqualFold(value, "y") && !strings.EqualFold(value, "yes") {
		return cancel
	}
	return nil
}

func (a *app) manage() error {
	for {
		inv, err := snapshot(a.db)
		if err != nil {
			return err
		}
		fmt.Fprintf(a.out, "\n  ClusterSSH     %d hosts    %d groups\n  %s\n\n", len(inv.Hosts), len(inv.Groups), tableText(a.path))
		fmt.Fprintln(a.out, `  1   Hosts                5   Import CSV
  2   Groups               6   Export CSV
  3   Memberships          7   Back up database
  4   Connect              Q   Quit

  Use #2 for row 2 or =2 for the name 2.
  Enter ! at any prompt to cancel.`)
		choice, err := a.ask("Choose")
		if err == nil {
			switch strings.ToLower(choice) {
			case "q", "quit", "0":
				return nil
			case "1":
				err = a.recordMenu(inv, "host")
			case "2":
				err = a.recordMenu(inv, "group")
			case "3":
				err = a.membershipMenu(inv)
			case "4":
				err = a.connectMenu(inv)
			case "5", "6", "7":
				err = a.fileMenu(inv, choice)
			default:
				err = errors.New("select a menu number or Q")
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil && !errors.Is(err, cancel) {
			fmt.Fprintln(a.out, "Error:", tableText(err.Error()))
		}
	}
}

func (a *app) fileMenu(inv Inventory, choice string) error {
	if choice == "7" {
		return a.transfer([]string{"backup"})
	}
	prompt := "CSV file to import"
	if choice == "6" {
		prompt = "CSV filename or directory (. for current directory)"
	}
	path, err := a.ask(prompt)
	if err != nil {
		return err
	}
	if path == "" {
		return cancel
	}
	if choice == "6" {
		return a.transfer([]string{"export", path})
	}
	replace := len(inv.Groups)+len(inv.Hosts) > 0
	if replace {
		if err := a.confirm("Replace all hosts and groups from this CSV after making a backup?"); err != nil {
			return err
		}
	}
	return a.importFrom(path, replace, inv, true)
}

// Numbers refer to the displayed snapshot, never a database row ID.
func pick(inv Inventory, kind, value string) (string, error) {
	byName := strings.HasPrefix(value, "=")
	byRow := strings.HasPrefix(value, "#")
	value = strings.TrimPrefix(strings.TrimPrefix(value, "#"), "=")
	n, numErr := strconv.Atoi(value)
	var name, row string
	var err error
	if kind == "host" {
		var h Host
		h, err = inv.host(value)
		name = h.Name
		if numErr == nil && n > 0 && n <= len(inv.Hosts) {
			row = inv.Hosts[n-1].Name
		}
	} else {
		var g Group
		g, err = inv.group(value)
		name = g.Name
		if numErr == nil && n > 0 && n <= len(inv.Groups) {
			row = inv.Groups[n-1].Name
		}
	}
	if byRow && row == "" {
		return "", fmt.Errorf("unknown %s row %q", kind, value)
	}
	if byName || row == "" {
		return name, err
	}
	if !byRow && err == nil && name != row {
		return "", fmt.Errorf("ambiguous %s %q. Use #%d for %s or =%s for %s", kind, value, n, row, value, name)
	}
	return row, nil
}

func (a *app) askShortcut(inv Inventory, prompt, current string) (string, error) {
	for {
		value, err := a.ask(prompt)
		if err != nil || value == "" || value == "-" {
			return value, err
		}
		short, err := inv.parseShortcut(value, current)
		if err == nil {
			return short, nil
		}
		if current == "" {
			fmt.Fprintf(a.out, "%s. Please choose another shortcut or press Enter to skip it.\n", err)
		} else {
			fmt.Fprintf(a.out, "%s. Please choose another shortcut or press Enter to keep -%s.\n", err, current)
		}
	}
}

func (a *app) recordMenu(inv Inventory, kind string) error {
	printTable(a.out, inv, kind)
	action, err := a.ask("[A]dd   [V]iew   [E]dit   [D]elete   [Enter] back")
	if err != nil {
		return err
	}
	verb := map[string]string{"a": "add", "v": "show", "e": "update", "d": "delete"}[strings.ToLower(action)]
	if verb == "" {
		return cancel
	}
	name := ""
	if verb != "add" {
		value, err := a.ask("Select " + kind + " by number or name")
		if err != nil {
			return err
		}
		name, err = pick(inv, kind, value)
		if err != nil {
			return err
		}
		if verb == "delete" {
			if err := a.confirm("Delete " + kind + " " + name + " and its memberships?"); err != nil {
				return err
			}
		}
		if verb == "show" || verb == "delete" {
			return a.recordsFrom([]string{kind, verb, name}, &inv)
		}
	}
	var fields [][3]string
	if kind == "host" {
		h, _ := inv.host(name)
		fields = [][3]string{
			{"name", "Host name", name}, {"ip", "IP address", h.IP},
			{"username", "Username", h.Username}, {"port", "Port", portString(h.Port)},
			{"description", "Description", h.Description}, {"customer", "Customer", h.Customer},
			{"location", "Location", h.Location}, {"groups", "Group names, comma-separated (optional)", strings.Join(h.Groups, ",")},
			{"exclude-from-all", "Exclude this host from --all? true/false", strconv.FormatBool(h.Exclude)},
		}
	} else {
		g, _ := inv.group(name)
		fields = [][3]string{
			{"name", "Group name", name}, {"short", "Shortcut letter or digit", g.Short},
			{"aliases", "Aliases (optional extra names), comma-separated", g.Aliases}, {"description", "Description", g.Description},
			{"exclude-from-all", "Exclude members from --all? true/false", strconv.FormatBool(g.Exclude)},
		}
	}
	fmt.Fprintln(a.out, "Press Enter to keep a value or - to clear it.")
	args := []string{kind, verb, name}
	for _, field := range fields {
		prompt := fmt.Sprintf("%s [%s]", field[1], field[2])
		var value string
		if field[0] == "short" {
			value, err = a.askShortcut(inv, prompt, field[2])
		} else {
			value, err = a.ask(prompt)
		}
		if err != nil {
			return err
		}
		if value == "" {
			continue
		}
		if value == "-" {
			value = ""
		}
		if field[0] == "name" && verb == "add" {
			args[2] = value
		} else {
			if field[0] == "exclude-from-all" {
				switch strings.ToLower(value) {
				case "yes", "y":
					value = "true"
				case "no", "n", "":
					value = "false"
				}
			}
			args = append(args, "--"+field[0]+"="+value)
		}
	}
	if args[2] == "" {
		return errors.New("a name is required")
	}
	if err := a.confirm("Save changes?"); err != nil {
		return err
	}
	return a.recordsFrom(args, &inv)
}

func (a *app) membershipMenu(inv Inventory) error {
	printTable(a.out, inv, "host")
	value, err := a.ask("Host number or name")
	if err != nil {
		return err
	}
	name, err := pick(inv, "host", value)
	if err != nil {
		return err
	}
	h, _ := inv.host(name)
	selected := slices.Clone(h.Groups)
	for {
		fmt.Fprintf(a.out, "\nGroups for %s\n", name)
		for i, g := range inv.Groups {
			mark := " "
			if slices.Contains(selected, g.Name) {
				mark = "x"
			}
			fmt.Fprintf(a.out, "  %2d  [%s] %s\n", i+1, mark, g.Name)
		}
		choice, err := a.ask("Toggle numbers or names, S to save")
		if err != nil {
			return err
		}
		if strings.EqualFold(choice, "s") {
			return a.recordsFrom([]string{"host", "update", name, "--groups", strings.Join(selected, ",")}, &inv)
		}
		for _, token := range splitNames(choice) {
			group, err := pick(inv, "group", token)
			if err != nil {
				return err
			}
			i := slices.Index(selected, group)
			if i < 0 {
				selected = append(selected, group)
			} else {
				selected = slices.Delete(selected, i, i+1)
			}
		}
	}
}

func (a *app) connectMenu(inv Inventory) error {
	printTable(a.out, inv, "group")
	choice, err := a.ask("Group numbers or names, all, or H to select hosts")
	if err != nil {
		return err
	}
	var args []string
	switch strings.ToLower(choice) {
	case "":
		return cancel
	case "all":
		args = []string{"--all"}
	case "h":
		printTable(a.out, inv, "host")
		names, err := a.ask("Host numbers or names")
		if err != nil {
			return err
		}
		for _, v := range splitNames(names) {
			name, err := pick(inv, "host", v)
			if err != nil {
				return err
			}
			args = append(args, name)
		}
	default:
		for _, v := range splitNames(choice) {
			name, err := pick(inv, "group", v)
			if err != nil {
				return err
			}
			args = append(args, "--"+name)
		}
		if len(args) > 1 {
			mode, err := a.ask("Match [every] or any group")
			if err != nil {
				return err
			}
			switch strings.ToLower(mode) {
			case "", "every":
			case "any":
				args = append(args, "--any")
			default:
				return errors.New("choose every or any")
			}
		}
	}
	r, err := selection(inv, args)
	if err != nil {
		return err
	}
	for _, h := range r.hosts {
		fmt.Fprintln(a.out, "  "+h.target())
	}
	via := a.launcher
	if via == builtinLauncher {
		via = "built-in tmux"
		if len(r.hosts) > 1 {
			if a.tmux.noSync {
				fmt.Fprintln(a.out, "Input goes to the active pane only.")
			} else {
				fmt.Fprintln(a.out, "Synchronized input is ON. Typing goes to every pane, including login prompts.")
			}
		}
	}
	if err := a.confirm(fmt.Sprintf("Connect to %d hosts via %s?", len(r.hosts), via)); err != nil {
		return err
	}
	latest, err := snapshot(a.db)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(inv, latest) {
		return errStale
	}
	return a.launch(r.hosts)
}
