package main

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestConnectionMenu(t *testing.T) {
	f := setup(t)
	f.run("group", "add", "one")
	f.run("group", "add", "two")
	f.run("group", "add", "skip", "--exclude-from-all")
	f.run("host", "add", "shared", "--groups", "one,two", "--user", "ops")
	f.run("host", "add", "left", "--groups", "one")
	f.run("host", "add", "right", "--groups", "two,skip")
	f.run("host", "add", "unassigned")
	before := f.inventory()
	for _, tc := range []struct {
		name    string
		steps   []string
		targets []string
	}{
		{"default intersection", []string{"one,two", "", "yes"}, []string{"ops@shared"}},
		{"explicit intersection", []string{"2 1", "every", "y"}, []string{"ops@shared"}},
		{"union", []string{"one two", "any", "y"}, []string{"ops@shared", "left", "right"}},
		{"all", []string{"all", "y"}, []string{"ops@shared", "left", "unassigned"}},
		{"individuals", []string{"h", "right,1,shared", "y"}, []string{"ops@shared", "right"}},
		{"cancel at group", []string{""}, nil},
		{"cancel at matching mode", []string{"one two", "!"}, nil},
		{"decline", []string{"all", "n"}, nil},
		{"default decline", []string{"all", ""}, nil},
		{"cancel at confirmation", []string{"all", "!"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sub := *f
			sub.t = t
			got := sub.menuOK(append([]string{"4"}, tc.steps...)...)
			var targets []string
			for _, line := range strings.Split(got, "\n") {
				if _, arg, ok := strings.Cut(line, "arg="); ok {
					targets = append(targets, arg)
				}
			}
			if !reflect.DeepEqual(targets, tc.targets) {
				t.Fatalf("got %v want %v\n%s", targets, tc.targets, got)
			}
			if len(targets) > 0 && !strings.Contains(got, fmt.Sprintf("Connect to %d hosts via", len(targets))) {
				t.Fatal("missing connection preview")
			}
		})
	}
	if !reflect.DeepEqual(before, f.inventory()) {
		t.Fatal("connection changed the inventory")
	}
}

// Cover every subset of three groups, including hosts in none or all,
// independently of the real inventory. The launcher just prints arguments.
func TestGroupCombinations(t *testing.T) {
	f := setup(t)
	names := []string{"red", "green", "blue"}
	for _, name := range names {
		f.run("group", "add", name)
	}
	for mask := 0; mask < 8; mask++ {
		var groups []string
		for i, name := range names {
			if mask&(1<<i) != 0 {
				groups = append(groups, name)
			}
		}
		f.run("host", "add", fmt.Sprintf("box%d", mask), "--groups", strings.Join(groups, ","))
	}
	for selection := 1; selection < 8; selection++ {
		var args []string
		for i, name := range names {
			if selection&(1<<i) != 0 {
				args = append(args, "--"+name)
			}
		}
		var every, any strings.Builder
		for mask := 0; mask < 8; mask++ {
			if mask&selection == selection {
				fmt.Fprintf(&every, "arg=box%d\n", mask)
			}
			if mask&selection != 0 {
				fmt.Fprintf(&any, "arg=box%d\n", mask)
			}
		}
		f.check(every.String(), args...)
		f.check(any.String(), append([]string{"--any"}, args...)...)
	}
}

func TestLauncherBoundaries(t *testing.T) {
	f := setup(t)
	f.run("group", "add", "web")
	f.run("group", "add", "empty")
	f.run("host", "add", "example", "--groups", "web")
	marker := filepath.Join(f.dir, "called")
	t.Setenv("CSSH_MARKER", marker)
	if err := os.WriteFile(f.launcher, []byte("#!/bin/sh\n: > \"$CSSH_MARKER\"\nexit 9\n"), 0700); err != nil {
		t.Fatal(err)
	}
	f.check("example\n", "--dry-run", "--web")
	f.check("web_hosts\nHOST     GROUPS  --all EXCLUSION\nexample  web     -\n\nempty_hosts\n(no hosts)\n", "--list=all")
	f.checkListed("example\n", "-l", "web")
	f.run("host", "update", "example", "--location", "North Office")
	f.checkListed("example\n", "-l", "--location", "North Office")
	f.reject("-l", "--location")
	f.check("example\n", "connect", "--dry-run", "example")
	f.run("help")
	f.menuOK("4", "web", "n")
	f.reject("--empty")
	f.reject("--missing")
	f.reject("connect", "example", "missing")
	if err := f.launch(nil); err == nil {
		t.Fatal("empty target list accepted")
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("unexpected launch during preview, cancellation or invalid selection")
	}
	err := f.dispatch([]string{"--web"})
	if err == nil || !strings.Contains(err.Error(), "exit status 9") {
		t.Fatalf("launcher failure not reported: %v", err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatal("launcher did not run")
	}
	f.launcher = filepath.Join(f.dir, "missing")
	f.reject("--web")
	if got := f.menu("4", "web", "y", "q"); !strings.Contains(got, "Error: launcher") {
		t.Fatal(got)
	}
}
