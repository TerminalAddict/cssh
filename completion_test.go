package main

import (
	"bufio"
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestCompletions(t *testing.T) {
	f := setup(t)
	t.Setenv("CSSH_DB", f.path)
	f.run("group", "add", "web", "-s", "w", "--aliases", "www,sites")
	f.run("group", "add", "prod", "-s", "p")
	f.run("host", "add", "web01", "--groups", "web,prod", "--username", "ops", "--customer", "Demo Co", "--location", "North Office")
	f.run("host", "add", "web02", "--groups", "web", "--username", "ops", "--location", "North Office")
	f.run("host", "add", "spare", "--location", "West Wing")
	f.run("host", "add", "other", "--location", "multiple\nlines")
	suggest := func(args ...string) []string {
		var b bytes.Buffer
		complete(args, nil, nil, &b)
		return strings.FieldsFunc(b.String(), func(r rune) bool { return r == 0 })
	}
	check := func(want []string, args ...string) {
		t.Helper()
		if got := suggest(args...); !slices.Equal(got, want) {
			t.Errorf("%q: got %q, want %q", args, got, want)
		}
	}
	check(nil)
	check([]string{"--web", "--www"}, "--w")
	check([]string{"--web", "--www"}, "--db", f.path, "--no-sync", "--w")
	check([]string{"-w"}, "-w")
	check([]string{"builtin"}, "--launcher", "")
	check(nil, "--session", "")
	check([]string{"bash"}, "completion", "")
	check(nil, "completion", "bash", "")
	check([]string{"--replace"}, "import", "data.csv", "")
	check(nil, "--install", "")
	check(nil, "--update", "")
	check(nil, "--check-for-updates", "")
	check([]string{"web01", "web02", "spare", "other"}, "connect", "")
	check([]string{"web02"}, "connect", "--dry-run", "web01", "w")
	check([]string{"--dry-run"}, "connect", "web01", "-")
	check([]string{"spare"}, "--dry-run", "sp")
	check([]string{"--prod"}, "--web", "--p")
	check(nil, "--any", "--web", "--w")
	check([]string{"web", "www"}, "-l", "--any", "w")
	check([]string{"prod"}, "-l", "--location", "North Office", "web", "p")
	check([]string{"--location"}, "--list", "--all", "")
	check([]string{"North Office", "West Wing"}, "-l", "--location", "")
	check([]string{"North Office"}, "-l", "--location", "North O")
	check([]string{"include"}, "group", "i")
	check([]string{"rename"}, "host", "r")
	check(nil, "host", "add", "")
	check(nil, "host", "rename", "web01", "")
	check([]string{"web01", "web02"}, "host", "show", "web")
	check([]string{"web", "prod"}, "group", "delete", "")
	check([]string{"web01", "web02"}, "group", "exclude", "web", "")
	check([]string{"spare", "other"}, "group", "include", "prod", "web02", "")
	check(nil, "group", "include", "absent", "")
	check([]string{"--short"}, "group", "update", "web", "--s")
	check([]string{"--groups"}, "host", "add", "web03", "--g")
	check([]string{"web,prod"}, "host", "update", "spare", "--groups", "web,")
	check([]string{"ops"}, "host", "update", "spare", "--user", "")
	check([]string{"Demo Co"}, "host", "add", "new", "--customer", "")
	check([]string{"--location"}, "host", "update", "spare", "--exclude-from-all", "--username", "abc", "--l")
	check([]string{"true", "false"}, "host", "add", "test", "--exclude-from-all=", "")
	f.run("group", "add", "testlab", "-s", "t")
	check([]string{"--testlab"}, "--t")
	f.run("group", "delete", "testlab")
	check(nil, "--t")
	f.run("host", "delete", "spare")
	check(nil, "connect", "sp")
}

func TestCompletionReadOnly(t *testing.T) {
	f := setup(t)
	f.run("host", "add", "demo")
	t.Setenv("CSSH_DB", "")
	t.Setenv("CSSH_RUNNER", "")
	binary := filepath.Join(f.dir, "cssh")
	defaultDB := filepath.Join(f.dir, "cssh.db")
	settings := settingsPath(f.dir, binary)
	exe := func() (string, error) { return binary, nil }
	home := func() (string, error) { return f.dir, nil }
	fail := func() (string, error) { return "", errors.New("no home") }
	for _, args := range [][]string{{"completion", "bash"}, {"__complete", "--install", ""}, {"__complete", "--update", ""}, {"__complete", "connect", ""}} {
		if err := runWithPaths(args, exe, home); err != nil {
			t.Fatal(err)
		}
	}
	if err := runWithPaths([]string{"completion", "invalid"}, fail, fail); err == nil {
		t.Fatal("accepted unknown shell")
	}
	absent(t, settings, defaultDB)
	if len(completionInventory("", fail, fail).Hosts) != 0 {
		t.Fatal("missing home")
	}
	if err := os.Symlink(f.path, defaultDB); err != nil {
		t.Fatal(err)
	}
	if len(completionInventory("", exe, home).Hosts) != 1 {
		t.Fatal("default database")
	}
	testFile(t, settings, "broken settings", 0600)
	if len(completionInventory("", exe, home).Hosts) != 0 {
		t.Fatal("ignored invalid settings")
	}
	bad := filepath.Join(f.dir, "bad.db")
	testFile(t, bad, "not sqlite", 0600)
	if len(completionInventory(bad, exe, home).Hosts) != 0 {
		t.Fatal("invalid database")
	}
	wantFile(t, bad, "not sqlite")
	testFile(t, settings, "CSSH_DB="+f.path+"\nCSSH_RUNNER=builtin\n", 0600)
	if err := os.Remove(defaultDB); err != nil {
		t.Fatal(err)
	}
	if got := completionInventory("", exe, home).Hosts; len(got) != 1 || got[0].Name != "demo" {
		t.Fatal(got)
	}
	absent(t, defaultDB)
}

func TestBashCompletion(t *testing.T) {
	root := t.TempDir()
	exe := filepath.Join(root, "cssh")
	build := exec.Command("go", "build", "-mod=readonly", "-buildvcs=false", "-o", exe, ".")
	build.Env = append(os.Environ(), "GOPROXY=off")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %s %v", out, err)
	}
	t.Setenv("HOME", root)
	t.Setenv("PATH", root+":"+os.Getenv("PATH"))
	t.Setenv("CSSH_DB", "")
	t.Setenv("CSSH_RUNNER", filepath.Join(root, "mock"))
	t.Setenv("BASH_ENV", "")
	testFile(t, filepath.Join(root, "mock"), "#!/bin/sh\n: > called\n", 0700)
	script := `
set -eu
source <(cssh completion bash)
complete -p cssh
suggest() {
    COMP_WORDS=(cssh "$@")
    COMP_CWORD=$(($#))
    _cssh_complete
    printf '%s\n' "${COMPREPLY[@]}"
}
[[ $(suggest --ver) == --version ]]
[[ ! -e cssh.db ]]
cssh --db "team db" group add web -s w
cssh --db "team db" host add example --groups web --location "North Office"
[[ $(suggest --db '"team db"' connect ex) == example ]]
[[ $(suggest --db 'team\ db' -l --location N) == 'North\ Office' ]]
export CSSH_DB="team db"
[[ $(suggest -l --location '"Nor') == 'North Office' ]]
[[ $(suggest -l --location = Nor) == 'North\ Office' ]]
[[ $(suggest host update example --exclude-from-all = f) == false ]]
[[ $(suggest --we) == --web ]]
[[ $(suggest group exclude web '') == example ]]
cssh host rename example renamed
[[ $(suggest connect '') == renamed ]]
[[ $(suggest connect example) == '' ]]
cssh host update renamed --location 'Park $(touch called)'
[[ $(suggest -l --location P) == 'Park\ \$\(touch\ called\)' ]]
[[ $(suggest -l --location '"P') == 'Park \$(touch called)' ]]
suggest --web ''
suggest --db nonexistent.db connect ''
[[ ! -e called && ! -e cssh.db && ! -e nonexistent.db ]]
mkdir untrusted
ln -s "$HOME/mock" untrusted/cssh
cd untrusted
COMP_WORDS=(./cssh --ver)
COMP_CWORD=1
_cssh_complete
[[ ! -e called && ${#COMPREPLY[@]} == 0 ]]
PATH="$PWD:$PATH"
COMP_WORDS=(cssh --ver)
_cssh_complete
[[ ! -e called && ${#COMPREPLY[@]} == 0 ]]
`
	cmd := exec.Command("bash", "--norc", "--noprofile", "-c", script)
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Bash completion: %v\n%s", err, out)
	}
}

func TestCompletionInstall(t *testing.T) {
	f := setup(t)
	home := filepath.Join(f.dir, "home")
	t.Setenv("PATH", "")
	dest := filepath.Join(home, ".local", "share", "bash-completion", "completions", "cssh")
	bin := filepath.Join(home, ".local", "bin", "cssh")
	plan := func(answers string) (installPlan, error) {
		f.input = bufio.NewScanner(strings.NewReader("\n\nb\n\n" + answers))
		return f.planInstall(home)
	}
	p, err := plan("invalid\nyes\ny\n")
	if err != nil || p.completion != dest {
		t.Fatalf("bad default %v %v", p, err)
	}
	if _, err := plan("\nn\n"); !errors.Is(err, cancel) {
		t.Fatal(err)
	}
	absent(t, dest, bin)
	testFile(t, bin, "existing binary", 0700)
	if err := f.copyInstall(f.launcher, p); !errors.Is(err, os.ErrExist) {
		t.Fatal(err)
	}
	absent(t, dest, p.database, p.settings)
	testFile(t, dest, "custom completion", 0600)
	if err := f.copyInstall(f.launcher, p); !errors.Is(err, os.ErrExist) {
		t.Fatal(err)
	}
	wantFile(t, dest, "custom completion")
	if kept, err := plan("y\n"); err != nil || kept.completion != "" {
		t.Fatal("existing completion not protected")
	}
	if err := os.RemoveAll(filepath.Join(home, ".local", "share")); err != nil {
		t.Fatal(err)
	}
	testFile(t, filepath.Join(home, ".local", "share"), "file", 0600)
	if err := f.copyInstall(f.launcher, p); err == nil {
		t.Fatal("completion in invalid directory")
	}
	if skipped, err := plan("y\n"); err != nil || skipped.completion != "" {
		t.Fatal("unavailable path not skipped")
	}
}
