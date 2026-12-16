package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

// Only look up executable paths. Never invoke tmux or a package manager.
func checkTmux(w io.Writer, verbose bool) {
	if path, err := exec.LookPath("tmux"); err == nil {
		if verbose {
			fmt.Fprintln(w, "Found tmux at", path)
		}
		return
	}
	fmt.Fprintln(w, "tmux was not found on PATH. The built-in launcher needs tmux 3.3 or newer.")
	fmt.Fprintln(w, tmuxInstallHint(runtime.GOOS))
}

func tmuxInstallHint(platform string) string {
	var command string
	switch platform {
	case "darwin":
		command = "brew install tmux"
		if _, err := exec.LookPath("port"); err == nil {
			command = "sudo port install tmux"
		}
	case "freebsd":
		command = "sudo pkg install tmux"
	case "linux":
		// Check available tools first, including minimal images that omit
		// os-release. A restricted PATH may hide the package manager too.
		for _, tool := range []string{"apt", "apt-get", "dnf", "yum", "pacman", "zypper", "apk"} {
			if _, err := exec.LookPath(tool); err == nil {
				command = linuxTmuxCommand(tool)
				break
			}
		}
		if command == "" {
			release, _ := os.ReadFile("/etc/os-release")
			command = tmuxFromRelease(string(release))
		}
	}
	if command == "" {
		return "Install tmux with your system package manager. See https://github.com/tmux/tmux/wiki/Installing"
	}
	return "Suggested installation command\n  " + command
}

func tmuxFromRelease(release string) string {
	var id, like string
	for _, line := range strings.Split(release, "\n") {
		key, value, _ := strings.Cut(line, "=")
		value = strings.Trim(value, "\"'")
		switch key {
		case "ID":
			id = value
		case "ID_LIKE":
			like = value
		}
	}
	return linuxTmuxCommand(id + " " + like)
}

func linuxTmuxCommand(ids string) string {
	for _, id := range strings.Fields(ids) {
		switch id {
		case "apt", "debian", "ubuntu":
			return "sudo apt install tmux"
		case "apt-get":
			return "sudo apt-get install tmux"
		case "dnf", "fedora", "rhel", "rocky", "almalinux":
			return "sudo dnf install tmux"
		case "yum", "centos":
			return "sudo yum install tmux"
		case "pacman", "arch", "manjaro":
			return "sudo pacman -S tmux"
		case "zypper", "suse", "opensuse", "opensuse-leap", "opensuse-tumbleweed":
			return "sudo zypper install tmux"
		case "apk", "alpine":
			return "apk add tmux"
		}
	}
	return ""
}
