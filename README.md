<h1 align="center">
  <img src="./cssh%20terminal.png" alt="cssh" width="480">
</h1>

<p align="center">
  <strong>Connect to a group of hosts in one tmux window, with a labelled SSH pane for each host.</strong>
</p>

<p align="center">
  <a href="#install">Install</a> ·
  <a href="https://github.com/TerminalAddict/cssh/releases/latest">Downloads</a> ·
  <a href="#updates">Updates</a> ·
  <a href="changelog.md">Changelog</a> ·
  <a href="#quick-start">Quick start</a> ·
  <a href="#bash-completion">Bash completion</a> ·
  <a href="#connect">Connect</a> ·
  <a href="CSSH.md">Full guide</a>
</p>

**cssh** is a Go command-line tool that turns groups in your SQLite host
inventory into command-line options. Create a group called `web`, give it
the shortcut `w`, and both `--web` and `-w` appear in `--help` immediately.

Use your existing SSH aliases, combine groups to narrow a selection, and
preview the exact destinations before connecting. A host that matches more
than one group still gets just one pane.

![Creating a web group, previewing its four hosts and typing once across four synchronized tmux panes](demo/cssh.gif)

*This demo uses a temporary inventory and four simulated SSH hosts.*

## Install

The Linux binaries include SQLite and all Go dependencies. You can install
without Git or Go. Connecting uses **tmux 3.3+** and **OpenSSH**. You can
manage hosts and preview connections without tmux.

### Automatic download

Run these commands from a writable directory. The Bash installer detects
your CPU, downloads the matching release, verifies its SHA-256 checksum,
runs `--install` and removes the temporary binary.

```bash
curl -fsSL https://github.com/TerminalAddict/cssh/releases/latest/download/install.sh -o cssh-install.sh &&
  bash cssh-install.sh
```

### Manual download

Check your architecture with `uname -m`. Download the matching binary and
[SHA256SUMS](https://github.com/TerminalAddict/cssh/releases/latest/download/SHA256SUMS)
into the same empty directory. Run `sha256sum --check --ignore-missing SHA256SUMS`
and confirm your binary reports `OK` before installing.

| Linux CPU | Download | Run from the download directory |
| --- | --- | --- |
| Intel or AMD (`x86_64`) | [cssh-linux-amd64](https://github.com/TerminalAddict/cssh/releases/latest/download/cssh-linux-amd64) | `chmod +x cssh-linux-amd64 && ./cssh-linux-amd64 --install` |
| ARM64 (`aarch64`) | [cssh-linux-arm64](https://github.com/TerminalAddict/cssh/releases/latest/download/cssh-linux-arm64) | `chmod +x cssh-linux-arm64 && ./cssh-linux-arm64 --install` |

### Choose your settings

Both methods suggest a writable directory on your `PATH` or fall back to
`~/.local/bin`. Choose where to keep the database and accept `builtin` for
tmux. You can start with a blank database, copy an available inventory or
reuse an existing database. Press Enter to accept Bash completion or
answer **n** to skip it. Review the paths and confirm with **y**.

## Bash completion

**Upgrading from v0.3.0 with completion enabled?** After updating the binary,
[refresh your completion file](CSSH.md#bash-completion). The older helper
could run an untrusted local copy when you pressed Tab.

The installer offers to save completion in
`~/.local/share/bash-completion/completions/cssh`. If your shell loads
user completions through **bash-completion**, open a new Bash session.
To try it immediately, including after `cssh --update`, run

```bash
source <(cssh completion bash)
```

Type the text in the left column, then press **Tab**. Press **Tab** twice
to see multiple matches.

| Type | Suggestions |
| --- | --- |
| `cssh --` | Built-in options, group names and aliases |
| `cssh connect ` | Hostnames in the active database |
| `cssh -l --location ` | Locations, with spaces quoted for Bash |
| `cssh group ` | Group management commands |
| `cssh group include web ` | Hosts you can add to `web` |
| `cssh group exclude web ` | Current members of `web` |

Changes appear on the next Tab press. Completion reads the selected
inventory without opening SSH sessions. See [Bash setup](CSSH.md#bash-completion)
to enable it permanently after an upgrade.

## Updates

`cssh --version` shows the installed version and a reminder to check for
updates. It works offline. Run `cssh --check-for-updates` to compare it with
the [latest published version](version.md) on GitHub without installing anything.

When a newer release is available, run **`cssh --update`**. This downloads
the Linux binary for your architecture, checks its SHA-256 checksum and
reported version, then replaces the executable you ran. If you have several
installations, run the one you want to update by its full path. The next
invocation uses the new binary. The inventory and settings stay in place.

**Coming from v0.1.0?** That release predates the update commands. Follow
the [manual download](#manual-download) instructions once. Before running
`--install`, rename the old `cssh` executable to `cssh.v0.1.0` in its
installation directory. Leave the database and settings where they are.
Choose the same directory in the installer and accept your existing settings.
Check `cssh --version` before removing the old copy.

## Quick start

Use the installed command or the full path printed by the installer.

```bash
cssh --version
cssh manage
```

The examples below use `cssh` on your `PATH`. If you built from source,
use `./cssh` from the project directory.

### Try three hosts without connecting

Start with a new `demo.db` in a writable directory. These commands leave
your default inventory alone.

```bash
cssh --db demo.db group add web -s w
cssh --db demo.db group add prod -s p
cssh --db demo.db host add web01 --groups web,prod --location "North Office"
cssh --db demo.db host add web02 --groups web
cssh --db demo.db host add db01 --groups prod --location "North Office"
cssh --db demo.db --dry-run --any -w -p
```

The preview prints one SSH destination per line. `web01` belongs to both
groups and appears once.

```text
web01
web02
db01
```

| Try this in the demo | Matching hosts |
| --- | --- |
| `cssh --db demo.db -l web prod` | **Both groups** — `web01` |
| `cssh --db demo.db -l --any web prod` | **Either group or both** — `web01`, `web02`, `db01` |
| `cssh --db demo.db -l --location "North Office"` | `web01` and `db01` |
| `cssh --db demo.db -l --location "North Office" web` | Only `web01` |

To explore the interactive menu with these hosts, run `cssh --db demo.db manage`.

## Manage your inventory

Run `cssh manage` to add, edit or delete hosts and groups, change
memberships, or review a selection before connecting. Enter `!` at any
prompt to cancel.

Only a host name is required. Use an alias from `~/.ssh/config` or supply
an IP address, username and port. You can also record a customer, location
and description.

| Command | What it shows |
| --- | --- |
| `cssh --help` | Your group shortcuts, exclusions and active paths |
| `cssh --settings-path` | This installation's private `~/.cluster-ssh-<id>.env` file |
| `cssh -l` | A table per group, followed by ungrouped hosts |
| `cssh -l --all` | Every host that `--all` would connect to |
| `cssh host --help` | Host commands and optional fields |
| `cssh group --help` | Group commands, shortcuts and membership changes |

**Exclusions apply only to `-a` (`--all`).** A host is skipped if you exclude it
individually or exclude any group it belongs to. Ungrouped hosts are
included unless individually excluded. You can still select an excluded
host or group explicitly.

## Connect

> [!WARNING]
> **Typing goes to every pane by default**, including at password and host
> key prompts. Use `--no-sync` to type in one pane at a time.

Use names from your own inventory. Preview the targets first with
`cssh --dry-run --web`. The following commands **open SSH connections**.

| Command | What opens |
| --- | --- |
| `cssh --no-sync --web` | All web hosts with independent input |
| `cssh --web --prod` | Only production web hosts |
| `cssh --any --web --prod` | Hosts in either group, once each |
| `cssh --no-sync connect web01 db01` | Two named hosts with independent input |
| `cssh --current --web` | A new window in your current tmux session |
| `cssh --session updates --prod` | A new session named `updates-0`, `updates-1`, and so on |

Place launcher options before the group flags or `connect`. See the
[launcher guide](CSSH.md#built-in-tmux-launcher) for SSH arguments and
custom launchers.

## Backups and CSV

```bash
cssh backup
cssh export inventory.csv
cssh --db review.db import inventory.csv
cssh --db review.db -l
```

`backup` saves a timestamped SQLite snapshot beside the active database.
For spreadsheet editing, the CSV uses one column per group and a `y` for
each membership. Import into a fresh database to review your changes.
[Replacing an existing inventory](CSSH.md#export-backup-and-import)
requires an explicit `--replace` on the command line.

Keep real inventories, backups and CSV exports out of version control.
They can contain hostnames, IP addresses, usernames and customer details.

## Development

Build from source with Bash, Go 1.26.12 or newer, the OpenSSH client,
ShellCheck and govulncheck. The first build downloads Go modules and,
if needed, the Go toolchain into the project cache.

```bash
git clone https://github.com/TerminalAddict/cssh.git
cd cssh
./build.sh
./cssh --install
```

Run `./test.sh` for tests, `go vet`, security checks and a coverage report in
`.build/functions.txt`. Use `./scan.sh` for the scanners alone. govulncheck
queries the Go vulnerability database online. The SSH test uses a temporary
server on `127.0.0.1` and disconnects. When tmux 3.3+ is available, the
suite also checks pane layout and synchronized input on a private tmux
server with a local recorder standing in for SSH.

The suite never contacts inventory hosts. The
[optional live SSH check](CSSH.md#optional-check-of-one-live-ssh-connection)
is a separate command that authenticates to one host you choose and
disconnects without requesting a shell or running a remote command.

To regenerate the README animation after a build, run [`./demo/record.sh`](demo/record.sh).
It captures cssh and a private tmux session, then renders [`demo/cssh.gif`](demo/cssh.gif).
The recorder requires tmux 3.3+, ImageMagick 7 and the DejaVu Sans Mono fonts.

See [Releasing cssh](RELEASING.md) to build and publish a versioned release.
