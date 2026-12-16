package main

import (
	"database/sql"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode"
)

// Preserve the Bash spreadsheet layout. Additional host details, if present,
// use @-prefixed columns so that they can never become group options.
var detailColumns = []string{"@ip", "@username", "@port", "@description", "@customer", "@location"}

// A visible backslash keeps free text literal even after spreadsheets
// remove CSV quoting. Only decode sheets explicitly marked by the exporter.
func csvText(s string) string {
	trimmed := strings.TrimLeftFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unsafeDisplay(r) })
	if strings.HasPrefix(s, "\\") || strings.ContainsAny(s[:len(s)-len(trimmed)], "\t\r\n") ||
		strings.IndexAny(trimmed, "=+-@＝＋－＠") == 0 {
		return "\\" + s
	}
	return s
}

func readCSV(r io.Reader) (Inventory, error) {
	var inv Inventory
	limited := &io.LimitedReader{R: r, N: 32<<20 + 1}
	reader := csv.NewReader(limited)
	reader.FieldsPerRecord = -1
	header, err := reader.Read()
	if err != nil {
		return inv, err
	}
	if strings.TrimPrefix(header[0], "\ufeff") != "hostname" {
		return inv, errors.New("CSV must start with hostname")
	}
	if len(header) > 4096 {
		return inv, errors.New("CSV has too many columns (maximum 4096)")
	}
	lastGroup := 0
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
			lastGroup = i
			groupCols[i] = len(inv.Groups)
			inv.Groups = append(inv.Groups, Group{Name: strings.TrimSuffix(key, "_hosts")})
		}
	}
	settings := map[string]bool{}
	for n := 0; ; n++ {
		row, err := reader.Read()
		if limited.N == 0 {
			return inv, errors.New("CSV exceeds 32 MiB")
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return inv, err
		}
		if len(row) < len(header) && (!strings.HasPrefix(row[0], "@") ||
			row[0] == "@exclude_from_all" && len(row) <= lastGroup) {
			return inv, fmt.Errorf("CSV record %d is truncated. Include all group and exclusion cells, even when blank", n+2)
		}
		if len(row) > len(header) {
			return inv, fmt.Errorf("CSV record %d has extra columns", n+2)
		}
		for len(row) < len(header) {
			row = append(row, "")
		}
		key := row[0]
		if strings.HasPrefix(key, "@") {
			switch key {
			case "@short", "@aliases", "@description", "@exclude_from_all", "@text_escaped":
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
	if settings["@text_escaped"] {
		for i := range inv.Groups {
			inv.Groups[i].Description = strings.TrimPrefix(inv.Groups[i].Description, "\\")
		}
		for i := range inv.Hosts {
			h := &inv.Hosts[i]
			h.Description = strings.TrimPrefix(h.Description, "\\")
			h.Customer = strings.TrimPrefix(h.Customer, "\\")
			h.Location = strings.TrimPrefix(h.Location, "\\")
		}
	}
	return inv, inv.validate(&Inventory{})
}

func writeCSV(w io.Writer, inv Inventory) error {
	rows := [][]string{{"hostname"}, {"@short"}, {"@aliases"}, {"@description"}, {"@exclude_from_all"}}
	yes := func(b bool) string {
		if b {
			return "y"
		}
		return ""
	}
	escaped := false
	encode := func(s string) string {
		text := csvText(s)
		escaped = escaped || text != s
		return text
	}
	for _, g := range inv.Groups {
		for i, value := range []string{g.Name + "_hosts", g.Short, g.Aliases, encode(g.Description), yes(g.Exclude)} {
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
			row = append(row, h.IP, h.Username, portString(h.Port), encode(h.Description), encode(h.Customer), encode(h.Location))
		}
		rows = append(rows, row)
	}
	if escaped {
		marker := make([]string, len(rows[0]))
		marker[0] = "@text_escaped"
		rows = slices.Insert(rows, 1, marker)
	}
	writer := csv.NewWriter(w)
	writer.UseCRLF = true
	return writer.WriteAll(rows)
}

func (a *app) importCSV(path string, replace bool) error {
	expected, err := snapshot(a.db)
	if err != nil {
		return err
	}
	return a.importFrom(path, replace, expected, false)
}

func (a *app) importFrom(path string, replace bool, expected Inventory, automaticBackup bool) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	incoming, err := readCSV(file)
	if err != nil {
		return err
	}
	err = change(a.db, &expected, func(tx *sql.Tx, old Inventory) error {
		if len(old.Hosts)+len(old.Groups) != 0 {
			if !replace {
				return errors.New("database is not empty. Back it up and use import FILE --replace to replace it")
			}
			if automaticBackup {
				// Hold the writer reservation while a separate read-only connection
				// snapshots the last committed state. VACUUM cannot run on tx.
				reader, err := installSource(a.path)
				if err != nil {
					return err
				}
				defer reader.Close()
				committed, err := snapshot(reader)
				if err != nil {
					return err
				}
				if !reflect.DeepEqual(committed, old) {
					return errStale
				}
				backup := *a
				backup.db = reader
				if err := backup.transfer([]string{"backup"}); err != nil {
					return err
				}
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

// SQLite needs a pathname, so keep the entire write in private staging.
func (a *app) writeBackup(tmp string) error {
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	original, err := f.Stat()
	if err != nil {
		return err
	}
	if _, err := a.db.Exec("VACUUM INTO ?", tmp); err != nil {
		return err
	}
	st, err := os.Lstat(tmp)
	if err != nil || !os.SameFile(st, original) {
		return errors.New("backup destination changed while writing")
	}
	return f.Sync()
}

func (a *app) writeExport(tmp string) error {
	inv, err := snapshot(a.db)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	return errors.Join(writeCSV(f, inv), f.Close())
}

func (a *app) saveOutput(command, destination string, now time.Time) (string, error) {
	path, err := filepath.Abs(destination)
	if err != nil {
		return "", err
	}
	var files fileBatch
	defer files.clean()
	if command == "backup" {
		if err := files.add(path, a.writeBackup); err != nil {
			return "", err
		}
		return path, files.publish()
	}
	info, err := os.Stat(destination)
	if err == nil && info.IsDir() {
		stem := filepath.Join(path, now.Format("cssh-20060102-150405"))
		if err := files.add(stem+".csv", a.writeExport); err != nil {
			return "", err
		}
		for n := 2; ; n++ {
			err := files.publish()
			if !errors.Is(err, os.ErrExist) {
				return files[0].dest, err
			}
			files[0].dest = fmt.Sprintf("%s-%d.csv", stem, n)
		}
	}
	if err == nil {
		return "", fmt.Errorf("%s already exists. Choose a new filename or enter . to generate one", path)
	}
	if !errors.Is(err, os.ErrNotExist) || strings.HasSuffix(destination, string(os.PathSeparator)) {
		return "", err
	}
	if err := files.add(path, a.writeExport); err != nil {
		return "", err
	}
	return path, files.publish()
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
	path, err := a.saveOutput(args[0], args[1], time.Now())
	if err != nil {
		return err
	}
	fmt.Fprintln(a.out, "Saved", tableText(path))
	return nil
}
