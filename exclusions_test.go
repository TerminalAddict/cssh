package main

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestHostAndGroupExclusions(t *testing.T) {
	f := setup(t)
	f.run("group", "add", "web")
	f.run("group", "add", "routers", "--exclude-from-all")
	f.run("group", "add", "offline", "--exclude-from-all")
	f.run("host", "add", "active", "--groups", "web")
	f.run("host", "add", "paused", "--groups", "web", "--exclude-from-all")
	f.run("host", "add", "both", "--groups", "routers,offline,web", "--exclude-from-all")
	f.run("host", "add", "edge", "--groups", "routers")
	f.run("host", "add", "spare", "--exclude-from-all")

	f.checkListed("active\n", "--list", "--all")
	f.check("active\n", "--dry-run", "-a")
	f.check("arg=active\n", "--all")
	f.check("arg=spare\n", "connect", "spare")
	f.check("arg=active\narg=paused\narg=both\n", "--web")
	f.check("both\n", "--dry-run", "--web", "--offline")
	f.check("active\npaused\nboth\nedge\n", "--dry-run", "--any", "--web", "--routers")
	for _, args := range [][]string{{"host", "show", "both"}, {"host", "list"}} {
		if got := f.run(args...); !strings.Contains(got, "host, group routers, group offline") {
			t.Fatalf("%v missing overlapping exclusion reasons: %s", args, got)
		}
	}
	help := f.run("-h")
	f.check(help, "--help")
	for _, want := range []string{"routers hosts (excluded from --all)", "offline hosts (excluded from --all)",
		"Hosts individually excluded from --all\n  paused, both, spare\n", "Select 1 of 5 hosts"} {
		if !strings.Contains(help, want) {
			t.Errorf("help is missing %q\n%s", want, help)
		}
	}

	f.run("host", "update", "both", "--exclude-from-all=false")
	f.run("group", "update", "routers", "--exclude-from-all=false")
	f.check("active\nedge\n", "--dry-run", "--all")
	f.run("group", "update", "offline", "--exclude-from-all=false")
	f.run("host", "rename", "paused", "stopped")
	f.run("host", "delete", "spare")
	f.check("active\nboth\nedge\n", "--dry-run", "--all")
	help = f.run("--help")
	if strings.Contains(help, "(excluded from --all)") || !strings.Contains(help, "individually excluded from --all\n  stopped\n") || !strings.Contains(help, "Select 3 of 4 hosts") {
		t.Fatalf("stale exclusions after changes: %s", help)
	}
	f.run("host", "update", "stopped", "--exclude-from-all=false")
	if help = f.run("-h"); strings.Contains(help, "individually excluded") || !strings.Contains(help, "Select 4 of 4 hosts") {
		t.Fatalf("stale help after clearing exclusions: %s", help)
	}
}

func TestListGroupExclusionHeading(t *testing.T) {
	f := setup(t)
	f.run("group", "add", "mikrotik", "-s", "m", "--aliases", "routers", "--exclude-from-all")
	const heading = "mikrotik_hosts  [entire group excluded from -a / --all]\n"
	f.check(heading+"(no hosts)\n", "-l")
	f.check(heading+"(no hosts)\n", "-l", "mikrotik_hosts")

	f.run("group", "add", "lab")
	f.run("host", "add", "edge", "--groups", "mikrotik,lab", "--exclude-from-all")
	f.run("host", "add", "normal")
	for _, args := range [][]string{
		{"-l"}, {"-l", "mikrotik_hosts"}, {"--list", "mikrotik"}, {"--list=routers"},
		{"-l", "-m"}, {"-l", "routers", "mikrotik_hosts"},
	} {
		got := f.run(args...)
		if !strings.HasPrefix(got, heading+"HOST ") || !strings.Contains(got, "host, group mikrotik") {
			t.Errorf("%q missing group heading or host reasons:\n%s", args, got)
		}
	}
	f.check(heading+"(no hosts)\n", "-l", "--location", "Elsewhere", "mikrotik_hosts")
	if got := f.run("-l", "lab"); !strings.HasPrefix(got, "HOST ") || !strings.Contains(got, "group mikrotik") {
		t.Fatalf("an excluded member should not mark lab as excluded:\n%s", got)
	}
	f.check("edge\n", "-l", "mikrotik_hosts", "--dry-run")
	f.check("normal\n", "--dry-run", "-a")
	f.run("group", "update", "mikrotik", "--exclude-from-all=false")
	for _, args := range [][]string{{"-l"}, {"-l", "mikrotik_hosts"}} {
		got := f.run(args...)
		if strings.Contains(got, "excluded from -a") || strings.Contains(got, "group mikrotik") {
			t.Errorf("stale group exclusion in %q:\n%s", args, got)
		}
	}
	f.check("normal\n", "--dry-run", "-a")
}

func TestUngroupedHosts(t *testing.T) {
	f := setup(t)
	f.run("host", "add", "spare")
	f.run("host", "add", "offline", "--exclude-from-all")
	const ungrouped = `Ungrouped
HOST     GROUPS  --all EXCLUSION
spare    -       -
offline  -       host
`
	f.check(ungrouped, "-l")
	f.check("spare\n", "--dry-run", "-a")

	// A group created later must still appear before ungrouped hosts.
	f.run("group", "add", "web")
	f.run("host", "add", "member", "--groups", "web")
	list := f.run("--list")
	if !strings.HasPrefix(list, "web_hosts\n") || !strings.HasSuffix(list, "\n\n"+ungrouped) {
		t.Fatalf("expected ungrouped hosts last:\n%s", list)
	}
	f.checkListed("spare\nmember\n", "-l", "-a")
	f.run("host", "update", "offline", "--exclude-from-all=false")
	f.check("spare\noffline\nmember\n", "--dry-run", "--all")
	f.run("group", "include", "web", "spare", "offline")
	if got := f.run("-l"); strings.Contains(got, "Ungrouped") {
		t.Fatalf("empty ungrouped section:\n%s", got)
	}
	f.run("host", "update", "offline", "--groups", "", "--exclude-from-all")
	if got := f.run("-l"); !strings.HasSuffix(got, "Ungrouped\nHOST     GROUPS  --all EXCLUSION\noffline  -       host\n") {
		t.Fatalf("clearing memberships lost the host or its exclusion:\n%s", got)
	}
	f.check("spare\nmember\n", "--dry-run", "-a")
}

func TestMenuHostExclusions(t *testing.T) {
	f := setup(t)
	f.run("host", "add", "normal")
	got := f.menuOK("1", "a", "paused", "", "", "", "", "", "", "", "yes", "y")
	if !strings.Contains(got, "Exclude this host from --all?") {
		t.Fatal("missing host exclusion prompt")
	}
	got = f.menuOK("4", "all", "y")
	if !strings.Contains(got, "arg=normal") || strings.Contains(got, "paused") {
		t.Fatalf("wrong menu preview or targets: %s", got)
	}
	f.menuOK("1", "e", "paused", "", "", "", "", "", "", "", "", "no", "n")
	f.check("normal\n", "--dry-run", "--all")
	f.menuOK("1", "e", "paused", "", "", "", "", "Edited", "", "", "", "", "y")
	f.check("normal\n", "--dry-run", "--all")
	f.menuOK("1", "e", "paused", "", "", "", "", "", "", "", "", "n", "y")
	f.check("normal\npaused\n", "--dry-run", "--all")
	f.run("host", "update", "normal", "--exclude-from-all")
	f.run("host", "update", "paused", "--exclude-from-all")
	f.reject("--all")
	f.checkListed("", "--list", "--all")
	if help := f.run("--help"); !strings.Contains(help, "Select 0 of 2 hosts") {
		t.Fatal(help)
	}
}

func TestHostExclusionsCSV(t *testing.T) {
	f := setup(t)
	csv := filepath.Join(f.dir, "hosts.csv")
	testFile(t, csv, "hostname,routers_hosts,@exclude_from_all\n@exclude_from_all,y,\nedge,y,n\npaused,,Y\nnormal,,\n", 0600)
	f.run("import", csv)
	f.check("normal\n", "--dry-run", "--all")
	original := f.inventory()
	var out bytes.Buffer
	if err := writeCSV(&out, original); err != nil {
		t.Fatal(err)
	}
	for _, row := range []string{"hostname,routers_hosts,@exclude_from_all", "@exclude_from_all,y,", "edge,y,", "paused,,y"} {
		if !strings.Contains(out.String(), row+"\r\n") {
			t.Fatalf("missing %q in %s", row, out.String())
		}
	}
	export := filepath.Join(f.dir, "export.csv")
	f.run("export", export)
	f.run("import", export, "--replace")
	for _, raw := range []string{
		"hostname,@exclude_from_all\n@exclude_from_all,\nh,maybe\n",
		"hostname,@exclude_from_all,@exclude_from_all\n@exclude_from_all,,\nh,y,n\n",
	} {
		testFile(t, csv, raw, 0600)
		f.reject("import", csv, "--replace")
	}
	if !reflect.DeepEqual(original, f.inventory()) {
		t.Fatal("CSV round trip or rejected replacement changed exclusion settings")
	}
}

func TestLegacyHostExclusions(t *testing.T) {
	f := setup(t)
	f.run("group", "add", "routers", "--exclude-from-all")
	f.run("host", "add", "edge", "--groups", "routers")
	f.run("host", "add", "normal", "--username", "ops")
	before := f.inventory()
	if _, err := f.db.Exec("ALTER TABLE hosts DROP COLUMN exclude_all"); err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(f.path)
	if err != nil {
		t.Fatal(err)
	}
	found, err := existingInventory(f.path)
	if err != nil || !reflect.DeepEqual(found, before) {
		t.Fatalf("installer could not read older inventory: %+v %v", found, err)
	}
	f.run("-h")
	f.check("ops@normal\n", "--dry-run", "--all")
	f.reject("host", "update", "normal", "--exclude-from-all", "--groups", "unknown")
	after, err := os.ReadFile(f.path)
	if err != nil || !bytes.Equal(original, after) {
		t.Fatalf("preview or failed edit changed the original database: %v", err)
	}
	f.run("host", "update", "normal", "--exclude-from-all")
	f.checkListed("", "--list", "--all")
	before.Hosts[1].Exclude = true
	found, err = existingInventory(f.path)
	if err != nil || !reflect.DeepEqual(found, before) {
		t.Fatalf("upgrade lost data: %+v %v", found, err)
	}
	f.run("host", "update", "normal", "--exclude-from-all=false")
	f.check("ops@normal\n", "--dry-run", "--all")
}
