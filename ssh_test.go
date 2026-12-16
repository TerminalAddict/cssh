package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// This server accepts one connection on loopback. It has no shell, command
// handler, forwarding or session support. Every channel request fails the test.
func serveOnce(listener *net.TCPListener, config *ssh.ServerConfig) error {
	conn, err := listener.Accept()
	if err != nil {
		return err
	}
	defer conn.Close()
	if err = conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		return err
	}
	server, channels, requests, err := ssh.NewServerConn(conn, config)
	if err != nil {
		return err
	}
	defer server.Close()
	start := time.Now()
	for channels != nil || requests != nil {
		select {
		case ch, ok := <-channels:
			if !ok {
				channels = nil
				continue
			}
			return fmt.Errorf("unexpected channel %q", ch.ChannelType())
		case req, ok := <-requests:
			if !ok {
				requests = nil
				continue
			}
			return fmt.Errorf("unexpected request %q", req.Type)
		}
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		return fmt.Errorf("connection remained open for %v after authentication", elapsed)
	}
	return nil
}

func testKey(t *testing.T) (ssh.Signer, ed25519.PrivateKey) {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return signer, key
}

func TestSSHAuthenticateAndDisconnect(t *testing.T) {
	t.Run("accepted", func(t *testing.T) { checkLoopback(t, true) })
	t.Run("denied", func(t *testing.T) { checkLoopback(t, false) })
}

func checkLoopback(t *testing.T, allow bool) {
	f := setup(t)
	f.launcher = "./check-ssh.sh"
	listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if err = listener.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	port := strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)
	target := "ssh://devcheck@127.0.0.1:" + port
	f.run("group", "add", "alpha")
	f.run("group", "add", "beta")
	f.run("host", "add", "local", "--ip", "127.0.0.1", "--port", port, "--username", "devcheck", "--groups", "alpha,beta")
	f.check(target+"\n", "--dry-run", "--any", "--alpha", "--beta")

	// Use throwaway keys for both ends and a private known_hosts file.
	host, _ := testKey(t)
	client, key := testKey(t)
	block, err := ssh.MarshalPrivateKey(key, "temporary test key")
	if err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(f.dir, "client")
	knownPath := filepath.Join(f.dir, "known_hosts")
	if err = os.WriteFile(keyPath, pem.EncodeToMemory(block), 0600); err != nil {
		t.Fatal(err)
	}
	known := append([]byte("[127.0.0.1]:"+port+" "), ssh.MarshalAuthorizedKey(host.PublicKey())...)
	if err = os.WriteFile(knownPath, known, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CSSH_CHECK_KEY", keyPath)
	t.Setenv("CSSH_CHECK_KNOWN_HOSTS", knownPath)
	t.Setenv("SSH_AUTH_SOCK", "")
	// A second guard around OpenSSH rejects any other destination, even if
	// inventory selection or target formatting regresses.
	realSSH, err := exec.LookPath("ssh")
	if err != nil {
		t.Fatal(err)
	}
	guard := "#!/bin/sh\nfor last do :; done\n[ \"$last\" = \"$ONLY_TARGET\" ] || exit 99\nexec \"$REAL_SSH\" \"$@\"\n"
	if err = os.WriteFile(filepath.Join(f.dir, "ssh"), []byte(guard), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", f.dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("ONLY_TARGET", target)
	t.Setenv("REAL_SSH", realSSH)

	seen := false
	cfg := &ssh.ServerConfig{PublicKeyCallback: func(conn ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
		if conn.User() != "devcheck" || !bytes.Equal(key.Marshal(), client.PublicKey().Marshal()) {
			return nil, fmt.Errorf("unexpected test identity")
		}
		seen = true
		if !allow {
			return nil, fmt.Errorf("test rejection")
		}
		return nil, nil
	}}
	cfg.AddHostKey(host)
	done := make(chan error, 1)
	go func() { done <- serveOnce(listener, cfg) }()
	if !allow {
		f.reject("connect", "local")
		err = <-done
		if err == nil || !seen || f.output.Len() != 0 {
			t.Fatalf("expected authentication rejection, got %v and %q", err, f.output)
		}
		return
	}
	f.check("Authenticated and disconnected from "+target+"\n", "--any", "--alpha", "--beta")
	if err = <-done; err != nil {
		t.Fatal(err)
	}
}

func TestCheckRejectsInvalidDestinations(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "called")
	t.Setenv("MARKER", marker)
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte("#!/bin/sh\n: > \"$MARKER\"\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, args := range [][]string{nil, {""}, {"-V"}, {"host extra"}, {"host1", "host2"}} {
		cmd := exec.Command("./check-ssh.sh", args...)
		if err := cmd.Run(); err == nil || cmd.ProcessState.ExitCode() != 2 {
			t.Fatalf("unexpected result for %q: %v", args, err)
		}
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("invalid input invoked ssh")
	}
}
