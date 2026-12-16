package main

import (
	"database/sql"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Preserve the Bash spreadsheet layout. Additional host details, if present,
// use @-prefixed columns so that they can never become group options.
var detailColumns = []string{"@ip", "@username", "@port", "@description", "@customer", "@location"}

func readCSV(r io.Reader) (Inventory, error) {
	var inv Inventory
	reader := csv.NewReader(r)
	reader.FieldsPerRecord = -1
	rows, err := reader.ReadAll()
	if err != nil {
		return inv, err
	}
	if len(rows) == 0 || strings.TrimPrefix(rows[0][0], "\ufeff") != "hostname" {
		return inv, errors.New("CSV must start with hostname")
	}
	header := rows[0]
	groupCols := make(map[int]int)
	details := make(map[string]int)
	for i, key := range header {
		if i == 0 {
			continue
		}
		if key == "@exclude_from_all" || slices.Contains(detailColumns, key) {
			if details[key] != 0 {
				return inv, fmt.Errorf("duplicate detail column %s", key)
			}
			details[key] = i
		} else {
			groupCols[i] = len(inv.Groups)
			inv.Groups = append(inv.Groups, Group{Name: strings.TrimSuffix(key, "_hosts")})
		}
	}
	settings := map[string]bool{}
	for n, row := range rows[1:] {
		if len(row) > len(header) {
			return inv, fmt.Errorf("CSV record %d has extra columns", n+2)
		}
		for len(row) < len(header) {
			row = append(row, "")
		}
		key := row[0]
		if strings.HasPrefix(key, "@") {
			switch key {
			case "@short", "@aliases", "@description", "@exclude_from_all":
			default:
				return inv, fmt.Errorf("unknown settings row %s", key)
			}
			if settings[key] {
				return inv, fmt.Errorf("duplicate settings row %s", key)
			}
			settings[key] = true
		}
		h := Host{Name: key}
		for i, value := range row {
			j, ok := groupCols[i]
			if !ok {
				continue
			}
			g := &inv.Groups[j]
			switch key {
			case "@short":
				g.Short = shortcutLetter(value)
			case "@aliases":
				g.Aliases = strings.Join(splitNames(value), " ")
			case "@description":
				g.Description = value
			default:
				switch strings.ToLower(value) {
				case "y":
					if key == "@exclude_from_all" {
						g.Exclude = true
					} else {
						h.Groups = append(h.Groups, g.Name)
					}
				case "", "n":
				default:
					return inv, fmt.Errorf("expected y, n or blank for %s in %s", key, header[i])
				}
			}
		}
		if strings.HasPrefix(key, "@") {
			continue
		}
		get := func(k string) string {
			if i := details[k]; i > 0 {
				return row[i]
			}
			return ""
		}
		h.IP, h.Username = get("@ip"), get("@username")
		h.Description, h.Customer, h.Location = get("@description"), get("@customer"), get("@location")
		switch strings.ToLower(get("@exclude_from_all")) {
		case "y":
			h.Exclude = true
		case "", "n":
		default:
			return inv, fmt.Errorf("expected y, n or blank for %s in @exclude_from_all", key)
		}
		h.Port, err = parsePort(get("@port"))
		if err != nil {
			return inv, fmt.Errorf("%s: %w", key, err)
		}
		inv.Hosts = append(inv.Hosts, h)
	}
	if !settings["@exclude_from_all"] {
		return inv, errors.New("missing @exclude_from_all row. Use the hosts.csv format")
	}
	return inv, inv.validate()
}

func writeCSV(w io.Writer, inv Inventory) error {
	rows := [][]string{{"hostname"}, {"@short"}, {"@aliases"}, {"@description"}, {"@exclude_from_all"}}
	yes := func(b bool) string {
		if b {
			return "y"
		}
		return ""
	}
	for _, g := range inv.Groups {
		for i, value := range []string{g.Name + "_hosts", g.Short, g.Aliases, g.Description, yes(g.Exclude)} {
			rows[i] = append(rows[i], value)
		}
	}
	// Always offer a host exclusion column, even on the first export.
	rows[0] = append(rows[0], "@exclude_from_all")
	withDetails := slices.ContainsFunc(inv.Hosts, func(h Host) bool {
		return h.IP != "" || h.Username != "" || h.Port != 0 || h.Description != "" || h.Customer != "" || h.Location != ""
	})
	if withDetails {
		rows[0] = append(rows[0], detailColumns...)
	}
	for i := 1; i < len(rows); i++ {
		rows[i] = append(rows[i], make([]string, len(rows[0])-len(rows[i]))...)
	}
	for _, h := range inv.Hosts {
		row := []string{h.Name}
		for _, g := range inv.Groups {
			row = append(row, yes(slices.Contains(h.Groups, g.Name)))
		}
		row = append(row, yes(h.Exclude))
		if withDetails {
			row = append(row, h.IP, h.Username, portString(h.Port), h.Description, h.Customer, h.Location)
		}
		rows = append(rows, row)
	}
	writer := csv.NewWriter(w)
	writer.UseCRLF = true
	return writer.WriteAll(rows)
}

func (a *app) importCSV(path string, replace bool) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	incoming, err := readCSV(file)
	if err != nil {
		return err
	}
	err = change(a.db, func(tx *sql.Tx, old Inventory) error {
		if len(old.Hosts)+len(old.Groups) != 0 {
			if !replace {
				return errors.New("database is not empty. Back it up and use import FILE --replace to replace it")
			}
			if _, err := tx.Exec("DELETE FROM hosts; DELETE FROM groups;"); err != nil {
				return err
			}
		}
		for _, g := range incoming.Groups {
			if err := putGroup(tx, g); err != nil {
				return err
			}
		}
		for _, h := range incoming.Hosts {
			if err := putHost(tx, h); err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil {
		fmt.Fprintf(a.out, "Imported %d hosts and %d groups.\n", len(incoming.Hosts), len(incoming.Groups))
	}
	return err
}

// Reserve the next free filename atomically, including when exports overlap.
func createDirectoryExport(dir string, now time.Time) (*os.File, error) {
	stem := now.Format("cssh-20060102-150405")
	name := stem + ".csv"
	for n := 2; ; n++ {
		f, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if !errors.Is(err, os.ErrExist) {
			return f, err
		}
		name = fmt.Sprintf("%s-%d.csv", stem, n)
	}
}

func createOutput(command, destination string) (*os.File, error) {
	path, err := filepath.Abs(destination)
	if err != nil {
		return nil, err
	}
	if command == "export" {
		info, err := os.Stat(destination)
		if err == nil && info.IsDir() {
			return createDirectoryExport(path, time.Now())
		}
		if err == nil {
			return nil, fmt.Errorf("%s already exists. Choose a new filename or enter . to generate one", path)
		}
		// Do not turn a missing directory ending in / into a regular file.
		if !errors.Is(err, os.ErrNotExist) || strings.HasSuffix(destination, string(os.PathSeparator)) {
			return nil, err
		}
	}
	return os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
}

func (a *app) transfer(args []string) error {
	if args[0] == "import" {
		if len(args) == 2 {
			return a.importCSV(args[1], false)
		}
		if len(args) == 3 && args[2] == "--replace" {
			return a.importCSV(args[1], true)
		}
		return errors.New("usage: cssh import FILE [--replace]")
	}
	if args[0] == "backup" && len(args) == 1 {
		args = append(args, filepath.Join(filepath.Dir(a.path), time.Now().Format("cssh-20060102-150405.db")))
	}
	if len(args) != 2 {
		return errors.New("usage: cssh export FILE_OR_DIRECTORY or cssh backup [FILE]")
	}
	f, err := createOutput(args[0], args[1])
	if err != nil {
		return err
	}
	path := f.Name()
	if args[0] == "backup" {
		if err = f.Close(); err == nil {
			_, err = a.db.Exec("VACUUM INTO ?", path)
		}
	} else {
		var inv Inventory
		inv, err = snapshot(a.db)
		if err == nil {
			err = writeCSV(f, inv)
		}
		err = errors.Join(err, f.Close())
	}
	if err != nil {
		os.Remove(path)
		return err
	}
	fmt.Fprintln(a.out, "Saved", path)
	return nil
}
