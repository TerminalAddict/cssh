package main

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"
)

// Replace the HTTP transport, keeping the production URLs and request handling.
// The tests never contact GitHub or use the running test binary as a destination.
type updateTransport func(*http.Request) (*http.Response, error)

func (fn updateTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return fn(r)
}

func response(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}
}

func TestUpdateDiscovery(t *testing.T) {
	for _, tc := range []struct {
		current, remote, command, want string
	}{
		{"v1.0.0", "", "--version", "cssh v1.0.0\nRun cssh --check-for-updates"},
		{"v0.9.8", "v0.10.0\n", "--check-for-updates", "cssh --update"},
		{"v1.2.8", "v1.2.9", "--check-for-updates", "Update available"},
		{"dev", "v2.0.0", "--check-for-updates", "replace this development build"},
		{"v1.0.0", "v1.0.0", "--check-for-updates", "Already up to date"},
		{"v1.0.0", "v1.0.0", "--update", "Already up to date"},
		{"v2.0.0", "v1.20.0", "--update", "newer than"},
	} {
		var out bytes.Buffer
		requests := 0
		u := updater{current: tc.current, platform: "linux-amd64", out: &out,
			transport: updateTransport(func(r *http.Request) (*http.Response, error) {
				requests++
				if r.URL.String() != versionURL || r.Method != "GET" {
					t.Fatalf("unexpected request %v", r.URL)
				}
				return response(200, tc.remote), nil
			})}
		if err := u.run(tc.command); err != nil || !strings.Contains(out.String(), tc.want) {
			t.Fatalf("%+v: %q (%v)", tc, out.String(), err)
		}
		if tc.command == "--version" && requests != 0 || tc.command != "--version" && requests != 1 {
			t.Fatalf("%s made %d requests", tc.command, requests)
		}
	}
	f := setup(t)
	for _, option := range []string{"--update", "--check-for-updates"} {
		if err := run([]string{option, "--all"}); err == nil {
			t.Errorf("accepted extra arguments for %s", option)
		}
		f.reject("group", "add", strings.TrimPrefix(option, "--"))
	}
}

func TestUpdateNetworkErrors(t *testing.T) {
	for _, tc := range []struct {
		status     int
		body, want string
	}{
		{404, "missing", "HTTP 404"},
		{200, "", "size"},
		{200, strings.Repeat("1", 129), "size"},
		{200, "v01.2.3", "invalid release"},
		{200, "v2.0.1-beta", "invalid release"},
		{200, "v1.2.3\nhttps://invalid", "invalid release"},
		{200, "../../other", "invalid release"},
		{200, "v2.0.0", "no release binary"},
	} {
		u := updater{current: "v1.0.0", platform: "other", out: io.Discard,
			transport: updateTransport(func(*http.Request) (*http.Response, error) {
				return response(tc.status, tc.body), nil
			})}
		if err := u.run("--update"); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%q: %v", tc.body, err)
		}
	}
	u := updater{out: io.Discard, current: "unofficial", transport: updateTransport(func(*http.Request) (*http.Response, error) {
		return response(200, "v1.0.0"), nil
	})}
	if err := u.run("--check-for-updates"); err == nil {
		t.Fatal("accepted unknown build")
	}
	for _, target := range []string{"http://github.com/x", "https://example.org/x", "https://fakegithubusercontent.com/x"} {
		u.transport = updateTransport(func(*http.Request) (*http.Response, error) {
			r := response(302, "")
			r.Header = http.Header{"Location": {target}}
			return r, nil
		})
		if err := u.run("--update"); err == nil || !strings.Contains(err.Error(), "redirect") {
			t.Fatalf("accepted %s", target)
		}
	}
	dest, _ := url.Parse("https://release-assets.githubusercontent.com/file")
	if err := githubRedirect(&http.Request{URL: dest}, nil); err != nil {
		t.Fatal(err)
	}
	u.transport = updateTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(iotest.ErrReader(io.ErrUnexpectedEOF))}, nil
	})
	if err := u.run("--update"); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal(err)
	}
}

func TestInstallUpdate(t *testing.T) {
	const tag = "v0.10.0"
	const binary = "#!/bin/sh\n[ \"$1\" = --version ] || exit 1\necho 'cssh v0.10.0'\necho 'Check for updates'\n"
	for _, scenario := range []string{"amd64", "arm64", "corrupt", "missing checksum", "invalid checksum",
		"duplicate checksum", "manifest offline", "binary offline", "bad version", "not executable",
		"lookup", "missing file", "directory", "staging failure", "replaced", "chmod failure", "rename failure"} {
		t.Run(scenario, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "private bin", "cssh")
			link := filepath.Join(dir, "shortcut")
			db := filepath.Join(dir, "cssh.db")
			settings := settingsPath(dir, path)
			testFile(t, path, "original", 0750)
			testFile(t, db, "original inventory", 0600)
			testFile(t, settings, "original settings", 0600)
			if err := os.Symlink(path, link); err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			u := updater{current: "v0.9.0", platform: "linux-amd64", out: &out, executable: func() (string, error) {
				switch scenario {
				case "lookup":
					return "", errors.New("lookup failed")
				case "missing file":
					return path + ".missing", nil
				case "directory":
					return dir, nil
				}
				return link, nil
			}}
			if scenario == "arm64" {
				u.platform = "linux-arm64"
			}
			payload := binary
			switch scenario {
			case "bad version":
				payload = "#!/bin/sh\necho 'cssh v1.0.0'\n"
			case "not executable":
				payload = "not a binary"
			case "chmod failure":
				payload = "#!/bin/sh\nunlink \"$0\"\necho 'cssh v0.10.0'\n"
			case "rename failure":
				payload = "#!/bin/sh\nunlink \"$0\" && mkdir \"$0\"\necho 'cssh v0.10.0'\n"
			}
			asset := "cssh-" + u.platform
			sum := fmt.Sprintf("%x  %s\n", sha256.Sum256([]byte(payload)), asset)
			base := downloadURL + tag + "/"
			u.transport = updateTransport(func(r *http.Request) (*http.Response, error) {
				switch r.URL.String() {
				case versionURL:
					return response(200, tag), nil
				case base + "SHA256SUMS":
					switch scenario {
					case "missing checksum":
						return response(200, strings.TrimSpace(sum)+"-other"), nil
					case "invalid checksum":
						return response(200, "00  "+asset), nil
					case "duplicate checksum":
						return response(200, sum+sum), nil
					case "manifest offline":
						return response(503, ""), nil
					case "staging failure":
						if err := os.Rename(filepath.Dir(path), filepath.Join(dir, "moved")); err != nil {
							t.Fatal(err)
						}
					}
					return response(200, "unrelated  other\n"+sum), nil
				case base + asset:
					switch scenario {
					case "corrupt":
						return response(200, payload+"bad"), nil
					case "binary offline":
						return response(404, ""), nil
					case "replaced":
						if err := os.Rename(path, path+".old"); err != nil {
							t.Fatal(err)
						}
						testFile(t, path, "concurrent update", 0750)
					}
					return response(200, payload), nil
				}
				t.Fatalf("unexpected URL %s", r.URL)
				return nil, nil
			})
			err := u.run("--update")
			want := "original"
			if scenario == "amd64" || scenario == "arm64" {
				if err != nil || !strings.Contains(out.String(), "Updated "+path) {
					t.Fatalf("%v %s", err, out.String())
				}
				want = binary
			} else if err == nil {
				t.Fatal("unexpected success")
			}
			if scenario == "staging failure" {
				path = filepath.Join(dir, "moved", "cssh")
			}
			if scenario == "replaced" {
				want = "concurrent update"
			}
			wantFile(t, path, want)
			wantFile(t, db, "original inventory")
			wantFile(t, settings, "original settings")
			if dest, err := os.Readlink(link); err != nil || dest != filepath.Join(dir, "private bin", "cssh") {
				t.Fatal("symlink changed")
			}
			if st, err := os.Stat(path); err != nil || st.Mode().Perm() != 0750 {
				t.Fatal("permissions changed")
			}
			if files, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".cssh-update-*")); len(files) > 0 {
				t.Fatalf("left staging files %s", files)
			}
		})
	}
}
