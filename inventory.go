package main

import (
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	_ "modernc.org/sqlite"
)

type Host struct {
	ID                              int64
	Name, IP, Username              string
	Port                            int
	Description, Customer, Location string
	Groups                          []string
	Exclude                         bool
}

type Group struct {
	ID                                int64
	Name, Short, Aliases, Description string
	Exclude                           bool
}

type Inventory struct {
	Hosts  []Host
	Groups []Group
}

// Key by host name so overlapping exclusions count once. Keep every reason
// so the manager can explain why clearing one setting may not be enough.
func (inv Inventory) allExclusions() map[string]string {
	groups := make(map[string]bool)
	for _, g := range inv.Groups {
		if g.Exclude {
			groups[g.Name] = true
		}
	}
	excluded := make(map[string]string)
	for _, h := range inv.Hosts {
		var reasons []string
		if h.Exclude {
			reasons = append(reasons, "host")
		}
		for _, group := range h.Groups {
			if groups[group] {
				reasons = append(reasons, "group "+group)
			}
		}
		if len(reasons) > 0 {
			excluded[h.Name] = strings.Join(reasons, ", ")
		}
	}
	return excluded
}

func (h Host) target() string {
	addr := h.IP
	if addr == "" {
		addr = h.Name
	}
	user := ""
	if h.Username != "" {
		user = h.Username + "@"
	}
	if h.Port != 0 {
		return "ssh://" + user + net.JoinHostPort(addr, strconv.Itoa(h.Port))
	}
	return user + addr
}

// The group name already provides its own long option. Keep only additional
// names, in the order they should appear in help and CSV exports.
func normalizeAliases(name, value string) string {
	seen := map[string]bool{name: true}
	var aliases []string
	for _, alias := range splitNames(value) {
		if !seen[alias] {
			seen[alias] = true
			aliases = append(aliases, alias)
		}
	}
	return strings.Join(aliases, " ")
}

func (g Group) flags() []string {
	var options []string
	if g.Short != "" {
		options = append(options, "-"+g.Short)
	}
	options = append(options, "--"+g.Name)
	for _, alias := range strings.Fields(g.Aliases) {
		options = append(options, "--"+alias)
	}
	return options
}

func (inv Inventory) host(name string) (Host, error) {
	for _, h := range inv.Hosts {
		if strings.EqualFold(name, h.Name) {
			return h, nil
		}
	}
	return Host{}, fmt.Errorf("unknown host %q", name)
}

func (inv Inventory) group(name string) (Group, error) {
	if !strings.HasPrefix(name, "-") {
		name = "--" + name
	}
	if strings.HasPrefix(name, "--") {
		name = strings.TrimSuffix(name, "_hosts")
	}
	for _, g := range inv.Groups {
		for _, opt := range g.flags() {
			if name == opt {
				return g, nil
			}
		}
	}
	return Group{}, fmt.Errorf("unknown group %q", name)
}

var (
	hostRE  = regexp.MustCompile("^[a-zA-Z0-9_][a-zA-Z0-9_.-]*$")
	shortRE = regexp.MustCompile("^[a-zA-Z0-9]$")
	groupRE = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9_-]*$")
)

func parsePort(value string) (int, error) {
	if value == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(value)
	if err != nil || n < 1 || n > 65535 {
		return 0, errors.New("port must be 1–65535 or blank")
	}
	return n, nil
}

// Accept both d and -d as input. Store just the letter in the inventory.
func shortcutLetter(value string) string {
	if len(value) == 2 && value[0] == '-' {
		return value[1:]
	}
	return value
}

var reservedShortcuts = map[string]string{"h": "--help", "a": "--all", "l": "--list"}

func (inv Inventory) parseShortcut(value, current string) (string, error) {
	short := shortcutLetter(value)
	if short == current {
		return short, nil
	}
	return short, checkShortcut(short, inv.Groups)
}

func checkShortcut(short string, groups []Group) error {
	if short == "" {
		return nil
	}
	if !shortRE.MatchString(short) {
		return fmt.Errorf("invalid shortcut %q. Shortcuts must be a single letter or digit", short)
	}
	if option := reservedShortcuts[short]; option != "" {
		return fmt.Errorf("-%s is reserved for %s", short, option)
	}
	for _, g := range groups {
		if g.Short == short {
			return fmt.Errorf("-%s is already in use by group %q", short, g.Name)
		}
	}
	return nil
}

var reservedOptions = strings.Fields("--any --dry-run --db --launcher --install --settings-path --version --check-for-updates --update --current --session --no-sync --ssh-arg --ssh-program")

// Keep old groups addressable when an upgrade claims their flag.
func (g Group) selectionFlags() []string {
	flags := g.flags()
	for i, opt := range flags {
		if slices.Contains(reservedOptions, opt) {
			flags[i] += "_hosts"
		}
	}
	return flags
}

// Reads tolerate historical collisions. Writes may only retain a reserved
// spelling on the same group. A new CSV must pass the current rules.
func (inv Inventory) validate(previous *Inventory) error {
	used := map[string]string{}
	for _, key := range reservedShortcuts {
		used[key] = ""
	}
	for i, g := range inv.Groups {
		if err := checkShortcut(g.Short, inv.Groups[:i]); err != nil {
			return fmt.Errorf("group %q: %w", g.Name, err)
		}
		for _, opt := range g.flags() {
			if !strings.HasPrefix(opt, "--") {
				continue
			}
			if !groupRE.MatchString(opt[2:]) || strings.HasSuffix(opt, "_hosts") {
				return fmt.Errorf("invalid group or alias %q", opt)
			}
			if owner, exists := used[opt]; exists {
				if owner == "" {
					return fmt.Errorf("option %s is reserved by cssh", opt)
				}
				return fmt.Errorf("option %s is used by both groups %q and %q", opt, owner, g.Name)
			}
			if previous != nil && slices.Contains(reservedOptions, opt) && !slices.ContainsFunc(previous.Groups, func(old Group) bool {
				return old.ID == g.ID && slices.Contains(old.flags(), opt)
			}) {
				return fmt.Errorf("option %s is reserved by cssh", opt)
			}
			used[opt] = g.Name
		}
	}
	for _, h := range inv.Hosts {
		if h.Port < 0 || h.Port > 65535 {
			return fmt.Errorf("invalid port for %q", h.Name)
		}
		if !hostRE.MatchString(h.Name) && net.ParseIP(h.Name) == nil {
			return fmt.Errorf("invalid host name %q", h.Name)
		}
		if h.IP != "" && net.ParseIP(h.IP) == nil {
			return fmt.Errorf("%s has invalid IP %q", h.Name, h.IP)
		}
		if h.Username != "" && !hostRE.MatchString(h.Username) {
			return fmt.Errorf("%s has invalid username %q", h.Name, h.Username)
		}
	}
	return nil
}

const hostExclusionColumn = "exclude_all INTEGER NOT NULL DEFAULT 0 CHECK(exclude_all IN (0,1))"

const applicationID = 0x43535348 // CSSH
const schema = `BEGIN IMMEDIATE;
PRAGMA application_id=0x43535348;
CREATE TABLE IF NOT EXISTS hosts (
 id INTEGER PRIMARY KEY,
 name TEXT NOT NULL UNIQUE COLLATE NOCASE,
 ip TEXT NOT NULL, username TEXT NOT NULL, port INTEGER NOT NULL CHECK (port BETWEEN 0 AND 65535),
 description TEXT NOT NULL, customer TEXT NOT NULL, location TEXT NOT NULL,
 ` + hostExclusionColumn + `
);
CREATE TABLE IF NOT EXISTS groups (
 id INTEGER PRIMARY KEY, name TEXT NOT NULL UNIQUE, shortcut TEXT NOT NULL,
 aliases TEXT NOT NULL, description TEXT NOT NULL, exclude_all INTEGER NOT NULL CHECK(exclude_all IN (0,1))
);
CREATE TABLE IF NOT EXISTS memberships (
 host_id INTEGER NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
 group_id INTEGER NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
 PRIMARY KEY(host_id,group_id)
);
CREATE INDEX IF NOT EXISTS group_members ON memberships(group_id);
COMMIT;`

func openDB(path string) (*sql.DB, error) {
	return openDBWith(path, os.OpenFile, sql.Open)
}

func openDBWith(path string,
	openFile func(string, int, os.FileMode) (*os.File, error),
	openDriver func(string, string) (*sql.DB, error),
) (*sql.DB, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	f, err := openFile(abs, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	created := err == nil
	if errors.Is(err, os.ErrExist) {
		// An existing file is never initialized. Check it read-only before
		// opening a write connection, including legacy unmarked inventories.
		if _, err = existingInventory(abs); err != nil {
			return nil, fmt.Errorf("not a readable cssh inventory: %w", err)
		}
	}
	if err != nil {
		return nil, err
	}
	if created {
		if err = f.Close(); err != nil {
			return nil, err
		}
	}
	u := url.URL{Scheme: "file", Path: abs, RawQuery: "mode=rw&_pragma=trusted_schema(0)&_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_txlock=immediate"}
	db, err := openDriver("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if created {
		if _, err = db.Exec(schema); err != nil {
			db.Close()
			return nil, err
		}
	}
	return db, nil
}

func query(tx *sql.Tx, statement string, consume func(*sql.Rows) error) error {
	rows, err := tx.Query(statement)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err = consume(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

// Keep CSV order stable. Memberships point to IDs so renaming never breaks them.
func load(tx *sql.Tx, forUpdate bool) (Inventory, error) {
	var inv Inventory
	var appID, tables int
	if err := tx.QueryRow("PRAGMA application_id").Scan(&appID); err != nil {
		return inv, err
	}
	if err := tx.QueryRow("SELECT count(*) FROM main.sqlite_schema WHERE type='table' AND name IN ('hosts','groups','memberships')").Scan(&tables); err != nil {
		return inv, err
	}
	if (appID != 0 && appID != applicationID) || tables != 3 {
		return inv, errors.New("unrecognized cssh database. Choose a cssh inventory or a new filename")
	}
	// Older databases have group exclusions only. Reads (including the
	// installer's read-only preview) must work without changing the file.
	var hasExclusions bool
	if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM pragma_table_info('hosts') WHERE name='exclude_all')").Scan(&hasExclusions); err != nil {
		return inv, err
	}
	exclusion := "exclude_all"
	if !hasExclusions {
		exclusion = "0"
	}
	idx := map[int64]int{}
	err := query(tx, "SELECT id,name,ip,username,port,description,customer,location,"+exclusion+" FROM hosts ORDER BY id", func(r *sql.Rows) error {
		var h Host
		if err := r.Scan(&h.ID, &h.Name, &h.IP, &h.Username, &h.Port, &h.Description, &h.Customer, &h.Location, &h.Exclude); err != nil {
			return err
		}
		idx[h.ID] = len(inv.Hosts)
		inv.Hosts = append(inv.Hosts, h)
		return nil
	})
	if err != nil {
		return inv, err
	}
	err = query(tx, "SELECT id,name,shortcut,aliases,description,exclude_all FROM groups ORDER BY id", func(r *sql.Rows) error {
		var g Group
		if err := r.Scan(&g.ID, &g.Name, &g.Short, &g.Aliases, &g.Description, &g.Exclude); err != nil {
			return err
		}
		inv.Groups = append(inv.Groups, g)
		return nil
	})
	if err != nil {
		return inv, err
	}
	err = query(tx, "SELECT m.host_id,g.name FROM memberships m LEFT JOIN groups g ON g.id=m.group_id ORDER BY g.id", func(r *sql.Rows) error {
		var id int64
		var group string
		if err := r.Scan(&id, &group); err != nil {
			return fmt.Errorf("reading membership for host ID %d: %w", id, err)
		}
		pos, ok := idx[id]
		if !ok {
			return fmt.Errorf("group %q references missing host ID %d", group, id)
		}
		h := &inv.Hosts[pos]
		h.Groups = append(h.Groups, group)
		return nil
	})
	if err != nil {
		return inv, err
	}
	if err = inv.validate(nil); err == nil && forUpdate && !hasExclusions {
		// The first edit and schema upgrade commit or roll back together.
		_, err = tx.Exec("ALTER TABLE hosts ADD COLUMN " + hostExclusionColumn)
	}
	return inv, err
}

func snapshot(db *sql.DB) (Inventory, error) {
	tx, err := db.Begin()
	if err != nil {
		return Inventory{}, err
	}
	defer tx.Rollback()
	return load(tx, false)
}

var errStale = errors.New("inventory changed in another session. Review the refreshed inventory and try again")

// BEGIN IMMEDIATE serializes writers. Check what the user reviewed before
// applying a menu edit, since its prompt predates this transaction.
func change(db *sql.DB, expected *Inventory, edit func(*sql.Tx, Inventory) error) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	inv, err := load(tx, true)
	if err != nil {
		return err
	}
	if expected != nil && !reflect.DeepEqual(*expected, inv) {
		return errStale
	}
	if err = edit(tx, inv); err != nil {
		return err
	}
	after, err := load(tx, false)
	if err != nil {
		return err
	}
	if err = after.validate(&inv); err != nil {
		return err
	}
	return tx.Commit()
}

func putHost(tx *sql.Tx, h Host) error {
	args := []any{h.Name, h.IP, h.Username, h.Port, h.Description, h.Customer, h.Location, h.Exclude}
	if h.ID == 0 {
		// Read the ID from the inserted row. An ignored insert must never
		// attach the requested memberships to a previous host.
		row := tx.QueryRow("INSERT INTO hosts(name,ip,username,port,description,customer,location,exclude_all) VALUES(?,?,?,?,?,?,?,?) RETURNING id", args...)
		if err := row.Scan(&h.ID); err != nil {
			return fmt.Errorf("adding host %q: %w", h.Name, err)
		}
	} else {
		_, err := tx.Exec("UPDATE hosts SET name=?,ip=?,username=?,port=?,description=?,customer=?,location=?,exclude_all=? WHERE id=?", append(args, h.ID)...)
		if err != nil {
			return err
		}
		if _, err = tx.Exec("DELETE FROM memberships WHERE host_id=?", h.ID); err != nil {
			return err
		}
	}
	for _, name := range h.Groups {
		_, err := tx.Exec("INSERT INTO memberships(host_id,group_id) VALUES(?,(SELECT id FROM groups WHERE name=?))", h.ID, name)
		if err != nil {
			return fmt.Errorf("membership %s / %s: %w", h.Name, name, err)
		}
	}
	return nil
}

func putGroup(tx *sql.Tx, g Group) error {
	args := []any{g.Name, g.Short, g.Aliases, g.Description, g.Exclude}
	if g.ID == 0 {
		_, err := tx.Exec("INSERT INTO groups(name,shortcut,aliases,description,exclude_all) VALUES(?,?,?,?,?)", args...)
		if err != nil {
			return fmt.Errorf("adding group %q: %w", g.Name, err)
		}
		return nil
	}
	_, err := tx.Exec("UPDATE groups SET name=?,shortcut=?,aliases=?,description=?,exclude_all=? WHERE id=?", append(args, g.ID)...)
	return err
}
