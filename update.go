package main

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	versionURL  = "https://raw.githubusercontent.com/TerminalAddict/cssh/main/version.md"
	downloadURL = "https://github.com/TerminalAddict/cssh/releases/download/"
	maxBinary   = 64 << 20
)

var releaseTag = regexp.MustCompile(`^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

type updater struct {
	current, platform string
	executable        func() (string, error)
	out               io.Writer
	transport         http.RoundTripper
}

// Compare validated decimal components without integer overflow.
func compareTags(a, b string) int {
	left, right := strings.Split(a[1:], "."), strings.Split(b[1:], ".")
	for i, part := range left {
		if order := cmp.Or(cmp.Compare(len(part), len(right[i])), strings.Compare(part, right[i])); order != 0 {
			return order
		}
	}
	return 0
}

func githubRedirect(req *http.Request, via []*http.Request) error {
	host := req.URL.Hostname()
	if len(via) >= 10 || req.URL.Scheme != "https" ||
		(host != "github.com" && !strings.HasSuffix(host, ".githubusercontent.com")) {
		return errors.New("unexpected GitHub download redirect")
	}
	return nil
}

// Each request is bounded even when GitHub omits Content-Length.
func (u updater) fetch(url string, limit int64, dest io.Writer) error {
	client := http.Client{Transport: u.transport, Timeout: 20 * time.Second, CheckRedirect: githubRedirect}
	if limit == maxBinary {
		client.Timeout = 2 * time.Minute
	}
	resp, err := client.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GitHub returned HTTP %d", resp.StatusCode)
	}
	n, err := io.Copy(dest, io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return err
	}
	if n == 0 || n > limit {
		return fmt.Errorf("unexpected download size for %s", filepath.Base(url))
	}
	return nil
}

func (u updater) run(command string) error {
	fmt.Fprintln(u.out, "cssh", u.current)
	if command == "--version" {
		fmt.Fprintln(u.out, "Run cssh --check-for-updates to check for a newer release.")
		return nil
	}
	var data bytes.Buffer
	if err := u.fetch(versionURL, 128, &data); err != nil {
		return fmt.Errorf("checking for updates: %w", err)
	}
	latest := strings.TrimSpace(data.String())
	if !releaseTag.MatchString(latest) {
		return errors.New("invalid release version in GitHub version.md")
	}
	fmt.Fprintln(u.out, "Latest release:", latest)
	if u.current != "dev" {
		if !releaseTag.MatchString(u.current) {
			return errors.New("unrecognized local version, cannot compare releases")
		}
		switch compareTags(u.current, latest) {
		case 0:
			fmt.Fprintln(u.out, "Already up to date.")
			return nil
		case 1:
			fmt.Fprintln(u.out, "This build is newer than the published release. Keeping it.")
			return nil
		}
	}
	if u.platform != "linux-amd64" && u.platform != "linux-arm64" {
		return fmt.Errorf("no release binary for %s", u.platform)
	}
	if command == "--check-for-updates" {
		if u.current == "dev" {
			fmt.Fprintln(u.out, "Run cssh --update to replace this development build with the latest release.")
		} else {
			fmt.Fprintln(u.out, "Update available. Run cssh --update to install it.")
		}
		return nil
	}
	return u.install(latest)
}

func checksum(manifest, asset string) ([]byte, error) {
	var sum []byte
	for _, line := range strings.Split(manifest, "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 || fields[1] != asset {
			continue
		}
		digest, err := hex.DecodeString(fields[0])
		if err != nil || len(digest) != sha256.Size || sum != nil {
			return nil, fmt.Errorf("invalid or duplicate SHA-256 entry for %s", asset)
		}
		sum = digest
	}
	if sum == nil {
		return nil, fmt.Errorf("no SHA-256 entry for %s", asset)
	}
	return sum, nil
}

func (u updater) install(tag string) error {
	exe, err := u.executable()
	if err != nil {
		return err
	}
	path, err := filepath.EvalSymlinks(exe)
	if err != nil {
		return err
	}
	lock, err := lockBin(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer lock.Close()
	original, err := os.Lstat(path)
	if err != nil || !original.Mode().IsRegular() || original.Mode().Perm()&0111 == 0 {
		return fmt.Errorf("%s is not a regular executable", path)
	}
	asset := "cssh-" + u.platform
	base := downloadURL + tag + "/"
	var sums bytes.Buffer
	if err := u.fetch(base+"SHA256SUMS", 64<<10, &sums); err != nil {
		return fmt.Errorf("downloading checksums: %w", err)
	}
	want, err := checksum(sums.String(), asset)
	if err != nil {
		return err
	}
	// Stage beside the resolved binary so rename stays on one filesystem
	// and a symlink used to launch cssh continues to point at this copy.
	dir, err := os.MkdirTemp(filepath.Dir(path), ".cssh-update-*")
	if err != nil {
		return fmt.Errorf("cannot stage update beside %s: %w", path, err)
	}
	defer os.Remove(dir)
	tmp := filepath.Join(dir, "cssh")
	defer os.Remove(tmp)
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	verified, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	fmt.Fprintf(u.out, "Downloading %s %s for %s\n", asset, tag, path)
	hash := sha256.New()
	err = u.fetch(base+asset, maxBinary, io.MultiWriter(f, hash))
	if err == nil && !bytes.Equal(hash.Sum(nil), want) {
		err = errors.New("SHA-256 verification failed")
	}
	if err == nil {
		err = errors.Join(f.Sync(), f.Chmod(original.Mode().Perm()&^0022))
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return fmt.Errorf("preparing update: %w", err)
	}

	// Only execute a verified candidate. --version never opens an inventory.
	candidate, err := os.Lstat(tmp)
	if err != nil || !os.SameFile(verified, candidate) {
		return errors.New("staged update changed before verification")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, tmp, "--version").Output()
	first, _, _ := strings.Cut(string(output), "\n")
	if err != nil || first != "cssh "+tag {
		return fmt.Errorf("downloaded executable failed its version check for %s", tag)
	}
	info, err := os.Lstat(path)
	if err != nil || !os.SameFile(original, info) {
		return fmt.Errorf("%s changed during the update. Please retry", path)
	}
	candidate, err = os.Lstat(tmp)
	if err != nil || !os.SameFile(verified, candidate) {
		return errors.New("staged update changed during verification")
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("replacing %s: %w", path, err)
	}
	fmt.Fprintf(u.out, "Updated %s to %s. The next invocation will use the new version.\n", path, tag)
	return nil
}
