# cssh user guide

Start with the [Linux downloads and installer](README.md#install).
Releases ship without a host database. Use `cssh manage` to create your
inventory or import a CSV. The examples below use `./cssh` for a local
build. Use `cssh` for an installed copy on your `PATH`.

Run `cssh --version` to check the installed version without opening the
database. Local builds from `build.sh` report `dev`.

## Check for updates

| Command | Behaviour |
| --- | --- |
| `cssh --version` | Prints the version and shows how to check for updates, entirely offline. |
| `cssh --check-for-updates` | Reads [version.md](https://github.com/TerminalAddict/cssh/blob/main/version.md) from GitHub and suggests `cssh --update` when appropriate. |
| `cssh --update` | Rechecks the release, then downloads and replaces the running copy if a newer version is available. |

The updater supports Linux AMD64 and ARM64. It follows symlinks to the
executable and needs write access to the directory containing it. When
using a development build, `--update` explicitly switches it to the latest
published release. A versioned binary will never downgrade.

The updater stages the matching binary next to the current one. It verifies
the download against the same release's `SHA256SUMS`, runs the candidate
with `--version`, then renames it over the original. A failed download or verification leaves the old binary in
place. The installer and updater require a directory owned by you or root
without group or other write access. They take an exclusive lock on that
directory. Updates remove group and other write bits on the executable.
These commands work without opening the inventory or settings file.

See the [changelog](changelog.md) and [one-time instructions for v0.1.0](README.md#updates).

## First run

You can run the executable directly or use `./cssh --install`. On the first
run using the default inventory, cssh opens or creates `cssh.db` beside
the executable. If the private settings file is missing, cssh creates it
in your home directory with the absolute database path and `builtin` as
the launcher. Running `./cssh --help`
is enough to initialise these defaults without connecting to any hosts.

An explicit `--db` or `CSSH_DB` lets you work with another inventory without
initialising the default one. A one-off launcher override is never saved as
the default. Use `./cssh --settings-path` to see the expected filename without
creating any files.

### Checking for tmux

During installation and when creating first-run settings, cssh checks
`PATH` for an executable named `tmux`. If it is missing, cssh suggests an
installation command appropriate for the local system. For example,
on Ubuntu with APT the suggestion is `sudo apt install tmux`. On systems
it cannot identify, cssh points to the
[tmux installation guide](https://github.com/tmux/tmux/wiki/Installing).
You decide whether to run the suggested command. The check never starts
tmux or installs software.

The Go binary controls tmux directly. The built-in launcher checks for
tmux 3.3 or newer and resolves the local `ssh` executable before opening
panes. Listing hosts, managing the inventory and previewing targets work
without tmux. You can also choose a launcher that does not need it.

## Install a personal copy

Run `./cssh --install`. You can start with just the executable, even if you
have no database yet. Press Enter to accept a suggestion or type `!` to
cancel. Paths can start with `~/` or `$HOME/`.

1. **Installation directory** — The installer checks your `PATH` in order,
   preferring a writable directory under your home directory. It skips
   relative and world-writable entries. If none qualify, it suggests
   `~/.local/bin`.
2. **Database** — Press Enter for `cssh.db` in the installation directory,
   or enter a directory or file ending in `.db`, `.sqlite` or `.sqlite3`.
   The installer checks the destination before deciding what to offer.

   | What the installer finds | What happens after confirmation |
   | --- | --- |
   | A valid cssh database at the destination | Uses it in place and keeps its contents. |
   | A new destination and an existing source inventory | Press **C** or Enter to copy the inventory, or **B** to start blank. |
   | A new destination and no source database | Creates a blank database with zero hosts and groups. |

   To start blank while keeping an existing inventory, choose a new database
   filename. An invalid destination file is never replaced.
3. **Launcher** — Accept `builtin` for the integrated tmux launcher. You
   can also give an external executable path or command on `PATH`. The
   installer checks external executables without running them.
4. **Bash completion** — Press Enter to install it or **n** to skip it.
   The installer keeps any existing completion file. It shows the destination
   before asking you to confirm.

Review the paths and database action, then answer **y** to install. The
installer creates missing directories and copies its running binary to
`cssh`. It refuses to overwrite existing files. It leaves shell
startup files and `PATH` alone. If you chose a directory outside `PATH`, use
the full executable path printed by the installer. If the destination
already has a settings file, the installer offers its saved database and
launcher. Keeping both paths reuses the file and preserves any comments.
Choose another installation directory for a separate configuration.

### Find and edit your settings

The installer and first-run setup create `$HOME/.cluster-ssh-<id>.env`
with permissions `0600` so only your account can read or write it.
The installer shows the full path before you confirm. To find it later,
run the **installed copy** of `cssh`.

```bash
cssh --settings-path
```

This prints the expected path even if the settings file is missing or invalid.
It doesn't open the database. The 16 hexadecimal characters in the filename
come from a SHA-256 hash of the resolved home directory and executable path.
Rebuilding in place or using a symlink keeps the same settings. Installing
another copy at a different path gives it a separate file.

A typical settings file contains two lines.

```text
CSSH_DB=/home/alex/.local/share/cssh/cssh.db
CSSH_RUNNER=builtin
```

Use a literal absolute database path and either `builtin` or an absolute
launcher path. Omit quotes and shell commands. To move the database or
change the launcher, edit the corresponding line.
The installed copy reports a missing configured database so you can correct
the path. For a blank installation, run `cssh manage` to add groups and hosts,
or use `cssh import FILE` to load a CSV.

For each setting, command-line options take priority over environment
variables, followed by the dotfile and then the built-in defaults. To copy
another inventory, use `./cssh --db SOURCE.db --install`. After installing,
run `cssh --help` to see the active paths and `cssh host list` to check the
inventory without connecting.

**Upgrading an existing installation** — This version ignores both
`cssh.env` beside the executable and `~/.cssh.env`. If your previous
installation used the file beside the executable, run `cssh --settings-path`
with the updated executable before the first normal run. Copy the old
file's two settings into the path it prints.
Keep the new file private with mode `0600`. Check the paths with
`cssh --help` before connecting.

## Bash completion

**After updating from v0.3.0**, replace the old generated completion script
before relying on Tab. The old script can run a different executable named
`cssh` from the command line being edited. The new helper calls a fixed
absolute executable and declines other copies. Generate it with your
trusted installation. Repeat after moving the executable.

If you installed the standard v0.3.0 helper, review the destination and
confirm the replacement when prompted. Keep any customizations separately.

```bash
dir="$HOME/.local/share/bash-completion/completions"
mkdir -p "$dir" &&
  tmp=$(mktemp "$dir/cssh.XXXXXXXX") &&
  cssh completion bash > "$tmp" &&
  mv -i -- "$tmp" "$dir/cssh"
```

Load completion in the current Bash session with

```bash
source <(cssh completion bash)
```

From a source checkout, use `source <(./cssh completion bash)` and type
`./cssh` when trying the examples. The script asks that same executable
for fresh suggestions. It contains no hostnames or inventory paths.

New installations offer a completion file. If you upgraded with
`cssh --update`, the updater only replaced the binary. To add the file
for future sessions, use the following commands in Bash. They preserve
any existing file.

```bash
dir="$HOME/.local/share/bash-completion/completions"
mkdir -p "$dir" &&
  (set -o noclobber; cssh completion bash > "$dir/cssh")
```

With the default [bash-completion](https://github.com/scop/bash-completion)
setup, a new Bash session loads the file on demand. If your shell doesn't
use that loader, you can source the file directly with
`source "$HOME/.local/share/bash-completion/completions/cssh"`.

Try `cssh -l --location Nor` followed by **Tab** to complete a location
such as `North Office`. For a host in several groups, try
`cssh host update web01 --groups web,` followed by **Tab** to complete
the next group. `group include` offers nonmembers and `group exclude`
offers members. Hosts already entered in a selection are omitted.

The same database precedence applies to completion and regular commands.
`--db FILE` takes priority over `CSSH_DB`, then the installation's saved
database and finally `cssh.db` beside the binary. A missing or unreadable
inventory leaves the static commands available. Tab completion never creates
a database, initializes settings, checks for updates or starts a launcher.

## Try it without opening any connections

Substitute the names and groups from your inventory. For a self-contained
example, see the [three-host demo](README.md#try-three-hosts-without-connecting).

```bash
./cssh --help
./cssh group list
./cssh host list
./cssh host show web01
./cssh -l
./cssh --list nx_hosts
./cssh -l ubuntu nx
./cssh -l --any ubuntu nx
./cssh -l --all
./cssh --dry-run --real --debian
./cssh --dry-run --any --real --debian
./cssh --dry-run --all
```

The first two dry runs select hosts in **both** groups and in **either**
group respectively. A host is selected once, even when it
matches multiple options. Two distinct host records sharing an IP address
are still distinct.

Remove `--dry-run` to launch. Use `./cssh connect web01 db01` to connect
to individual hosts. In the menu choose **4**, review the targets and
confirm. `--dry-run` prints the actual connection targets, one per line.

### List host details

`-l` and `--list` show a table for each group, followed by any ungrouped
hosts. A host appears under every group it belongs to. Each table shows
host names, memberships and reasons for exclusion from `--all`. IP address,
username, port, customer, location and description appear when at least one
host in that table has a value. A dash marks a missing value.

Both `./cssh -l` and `./cssh -l mikrotik_hosts` mark an excluded group
above its table, even when it has no matching hosts.

```text
mikrotik_hosts  [entire group excluded from -a / --all]
```

When you filter by multiple groups, a line above the table names the
selected groups excluded from `-a`. The `--all EXCLUSION` column explains
each host's own status, including exclusions inherited from other groups.

When you name groups, each matching host appears once in a single table.

| Command | Which hosts appear |
| --- | --- |
| `./cssh -l ubuntu nx` | Hosts in **both** Ubuntu and NX. This is the default (AND). |
| `./cssh -l --any ubuntu nx` | Hosts in **either** Ubuntu or NX, including hosts in both (OR). |

`-l --all` shows only the hosts that `--all` would connect to. The older
spelling `-l all` shows the full inventory grouped by membership.

### Hosts without a group

In `./cssh manage`, choose **Hosts → Add** and leave the group names blank.
When editing an existing host, enter `-` to clear its memberships. Enter
alone keeps the current groups.

`./cssh -l` lists hosts with no memberships at the end under **Ungrouped**.
The app shows this section only when needed. By default `-a` includes these
hosts. Answer **y** at the host exclusion prompt to skip one. Its row stays
visible with `host` in the **--all EXCLUSION** column.

```bash
./cssh host add spare
./cssh host add offline --exclude-from-all
./cssh host update offline --exclude-from-all=false
./cssh host update web03 --groups ""
./cssh --dry-run -a
```

### Filter a list by location

Put `--location` after `-l` or `--list` and quote names containing spaces.
The filter matches the full location name, ignoring case and surrounding
spaces. The location must match even when you use `--any` for the groups.

| Command | Which hosts appear at North Office |
| --- | --- |
| `./cssh -l --location "North Office"` | Every host there, including ungrouped and excluded hosts. |
| `./cssh -l --location "North Office" ubuntu` | Members of the Ubuntu group. |
| `./cssh -l --location "North Office" ubuntu nx` | Members of both Ubuntu and NX. |
| `./cssh -l --location "North Office" --all` | Hosts remaining after individual and group exclusions. |

All four commands display a table without opening any connections.

## Choose which hosts to skip in `--all`

Run `./cssh manage`, choose **1 Hosts** or **2 Groups**, then **A** to add
or **E** to edit. Answer **y** at the exclusion prompt to skip that host
or every member of that group. Answer **n** to clear the setting, or press
Enter to keep it. Confirm to save.

`-a`, `--all` and **Connect → all** skip a host if its own setting or **any**
of its groups excludes it. For example, clearing a host's own setting still
leaves it out if it belongs to an excluded Mikrotik group. Selecting the host
or a group explicitly still works. Exclusions never change memberships.

`./cssh -h` reads the active database, marks excluded groups, lists hosts
excluded individually and shows how many hosts `--all` selects. Each host
counts once. Use `./cssh host list` or `./cssh host show NAME` to see every
reason a host is skipped.

The same setting is available when adding or updating a host or group.
For example, on a practice database with a host named `web03` and a group
named `maintenance`, you can preview the effect without connecting.

```bash
./cssh --db practice.db host update web03 --exclude-from-all
./cssh --db practice.db group update maintenance --exclude-from-all
./cssh --db practice.db --dry-run --all
./cssh --db practice.db host update web03 --exclude-from-all=false
./cssh --db practice.db group update maintenance --exclude-from-all=false
```

Older databases start with individual exclusions off. The first saved edit
adds the host setting automatically. Use the updated executable wherever
you run `--all`, because older versions only check group exclusions.

## Practise on a copy

```bash
./cssh backup practice.db
./cssh --db practice.db manage
```

Within **Hosts** or **Groups** enter A, V, E or D to add, view, edit or
delete. Enter keeps an existing value, a single dash clears an optional
field and `!` cancels. Under **Memberships**, select a host, toggle one or
more group numbers and enter S to save. Enter Q at the main menu to quit.

When adding or editing a group, type a shortcut as `t` or `-t`. Each shortcut
must be unique. The built-in commands reserve `-h` for `--help`, `-a` for
`--all` and `-l` for `--list`. If a shortcut is taken, the menu tells you
which group or command uses it and asks again without losing your answers.
Press Enter to skip the shortcut on a new group or keep the current one
when editing.

Naming a group `ssl` automatically creates `--ssl`. Choose `s` for `-s` and
leave **Aliases** blank. Enter `tls,certs` if you also want `--tls` and
`--certs`. The manager, CLI and CSV import ignore repeated names within a
group. Each alias must still be unique across groups.

Use `#2` for row two or `=2` for a host or group literally named `2`.
Bare numbers still work when unambiguous. If another session edits the
inventory while you are answering a prompt, the manager cancels the
pending change or launch. Review the refreshed table and try again.

When an older group or alias overlaps a newer command, help shows the
safe spelling, for example `--update_hosts`. You can still use
`cssh group rename update upgrades` or edit the group's aliases.

## Manage from the command line

These commands change the active database. To run the examples on the copy,
use `./cssh --db practice.db` in place of `./cssh` in each command.

```bash
./cssh group add maintenance -s t --description "Maintenance window"
./cssh group include maintenance web01 db01
./cssh group show maintenance
./cssh --dry-run -t
./cssh group exclude maintenance db01
./cssh group update maintenance --short w --aliases window,work
./cssh group rename maintenance planned
./cssh group delete planned
```

A group name automatically creates a long option. Choose a unique letter or
digit for its optional shortcut. Use a name like `maintenance` without the
CSV suffix `_hosts`. Deleting a group removes its memberships and keeps the
hosts.

```bash
./cssh host add web03 --groups ubuntu,php
./cssh host update web03 --ip 192.0.2.30 --username ops --port 2222
./cssh host update web03 --customer Example --location Auckland --description "Web server"
./cssh host show web03
./cssh connect --dry-run web03
./cssh host update web03 --port "" --ip ""
./cssh host rename web03 web04
./cssh host delete web04
```

Only the name is required. An update leaves unspecified fields alone.
`--groups` replaces the full membership list. Use `group include` and
`group exclude` to change one membership at a time. CLI deletions take
effect immediately. The interactive menu asks for confirmation.

## Built-in tmux launcher

The built-in launcher opens one tiled pane per selected host, labelled
with its inventory name. It creates a fresh session named `cssh-0`,
`cssh-1` and so on. It attaches from a terminal or switches the client
when you are already inside tmux. The database supplies all group membership.

**Input is synchronized by default.** Keystrokes go to every pane in the
new window. Use `--no-sync` for separate logins, especially when different
hosts may ask for passwords or host key confirmation. The manager shows
the input mode before confirming a multi-host connection.

Place launcher options before `manage`, `connect` or the group flags.
The following examples open connections. Add `--dry-run` immediately
before the group flags to preview targets without opening panes.

| Command | Behaviour |
| --- | --- |
| `./cssh -u -n` | Open hosts in both Ubuntu and NX, once each. |
| `./cssh --no-sync -u` | Send input only to the active pane. |
| `./cssh --session updates -d` | Use the first available name starting at `updates-0`. |
| `./cssh --current -p` | Create a new window in the current tmux session. Existing windows keep their settings. |
| `./cssh --ssh-arg -o --ssh-arg ConnectTimeout=10 -d` | Pass two separate arguments to each SSH process. |

The default per-pane command is the system `ssh`, so your SSH aliases,
keys and configuration still apply. `--ssh-program PATH` substitutes a
different executable in every pane. Use one `--ssh-arg` per argument,
quoting values with spaces. The launcher passes arguments directly to
[tmux](https://man.openbsd.org/tmux), without building a shell command.

### External launchers and upgrades

The `tmux-cssh` script is no longer needed. A dotfile containing the
previous default path `$HOME/bin/tmux-cssh` automatically uses the built-in
launcher, without rewriting the file. Other saved launcher paths remain
active. Use `--launcher builtin` to override one for a single run.

To run an external launcher, use `--launcher PROGRAM` or set `CSSH_RUNNER`.
An explicit override can still run the old script. For example,
`./cssh --launcher echo -r -d` prints the arguments without opening SSH.
External launchers receive all targets in a single invocation. The built-in
tmux options apply only to `builtin`.

- With only the host name set, the argument is that name. This preserves SSH aliases.
- An IP overrides the name for connections. A username adds a `user@` prefix.
- An explicit port produces an SSH URI such as `ssh://ops@192.0.2.30:2222`.
  The launcher needs to accept that format. If it only accepts host names,
  leave the connection fields blank and use an existing SSH alias.

## Export, backup and import

Choose **6** in the menu and enter `.` to export into your current directory.
You can also run `./cssh export .`. For any existing directory, the app
creates a timestamped file such as `cssh-20261216-183015.csv` and prints its
full path. Exports within the same second get a numeric suffix if needed.
To choose your own filename, enter a new file path such as `inventory.csv`.

```bash
./cssh backup
./cssh export inventory.csv
./cssh --db review.db import inventory.csv
./cssh --db review.db group list
```

The default backup is a timestamped SQLite file beside the active database.
Open one using `./cssh --db BACKUP.db manage`. Backup and export leave
existing files untouched. You can set `CSSH_DB` to select a different database.
An explicit `--db` or `CSSH_DB` path can create a new database during normal
use. During installation, `--db` selects the source. The database prompt
selects where the installed copy will store its inventory.

The `@exclude_from_all` **row** sets exclusions under each group. The
`@exclude_from_all` **column** sets individual exclusions beside each host.
Enter `y` to exclude, or `n` or blank to clear that setting. Keep the
intersection of the row and column blank. Older CSV files without the
column import with individual exclusions off.

Optional host details appear in additional columns such as `@ip` and
`@customer` when used. To replace a populated inventory from an edited CSV,
back up first, then run `./cssh import inventory.csv --replace`. A failed
import rolls back. The menu reserves the SQLite writer while backing up
and replacing a populated inventory. A conflicting change during file
parsing cancels the import.

Keep all host cells, including trailing blanks, and every group cell in
the exclusion row. The importer accepts up to 32 MiB and 4096 columns.
Formula-like free text gets a leading backslash on export. A literal
leading backslash is doubled. Keep the `@text_escaped` row when present
so cssh can restore the text during import. Displayed fields flatten
terminal controls and direction overrides without changing stored values.

New files are staged privately and published with a hard link in the
destination directory. Use a filesystem that supports hard links.

## Run the development tests

Run `./cssh -h` or `./cssh --help` to find both checks. **Testing** runs
locally. **Live SSH check** contacts one inventory host you choose.

Run `./test.sh` from this directory. It runs the Go tests without reusing
cached results, runs Go vet and writes per-function statement coverage to
`.build/functions.txt`. It fails if any Go function in the application has
zero coverage. It also runs `./scan.sh` for ShellCheck, govulncheck and
a separate check of the SSH test dependency. The vulnerability checks
need access to the Go advisory database. The suite leaves the existing
executable and inventory alone.

The suite exercises the command line and all seven menu options using
temporary SQLite databases. It checks edits, rollback, CSVs, backups,
overlapping groups, host and group exclusions, upgrades from older databases,
confirmation prompts and launcher errors. A recording launcher checks
external arguments. Simulated tmux failures test cleanup of newly created
sessions and windows. If tmux 3.3+ is available, a separate test uses a
private socket, an empty configuration and a local recorder in place of
SSH. It verifies pane order, headings, synchronized input and isolation
from the original window. No test attaches to your tmux server.

The failure tests use temporary files, simulated startup failures and
SQLite fixtures with missing or malformed records. They check that failed
edits and imports roll back, invalid memberships block connections and
simultaneous exports get distinct filenames. The coverage percentage counts
Go statements executed during the run. It excludes shell scripts and the
external launcher.

The SSH test starts a temporary server on `127.0.0.1` with fresh keys. The
OpenSSH client authenticates, disconnects and also tests a denied login.
The server fails the test on any channel or other request after login.
The suite never connects to inventory hosts. Go downloads missing modules
on the first run. The SSH server library is used only by tests.

## Optional check of one live SSH connection

This check uses [check-ssh.sh](check-ssh.sh) from the source tree. The
binary installer leaves this optional development script out.
Only run it separately when you want to contact a real host. Replace
`HOST` with one host from `./cssh host list`. Preview the destination first.

```bash
./cssh connect --dry-run HOST
./cssh --launcher ./check-ssh.sh connect HOST
```

The check accepts one target, requires a trusted host key and uses
non-interactive public-key authentication. It asks for no shell, command,
terminal or forwarding. After authentication, it tells its own local SSH
client to exit. An authentication failure returns a nonzero exit code.
The server may log the connection.

The check ignores SSH configuration files to avoid configured commands and
proxies. Use a resolvable hostname or set the IP, username and port in the
inventory if an SSH alias normally supplies them. The default uses OpenSSH's
standard keys or your agent and existing known-hosts entries. To select a
specific identity or trusted host key file, set `CSSH_CHECK_KEY` or
`CSSH_CHECK_KNOWN_HOSTS` respectively. Selecting an identity disables the agent.

## Build

The Linux AMD64 and ARM64 binaries include SQLite. Running them requires
neither Go nor a separate SQLite installation. To rebuild from source use
`./build.sh`. Both building and testing require Bash, Go 1.26.12 or newer, the
OpenSSH client, ShellCheck, govulncheck and network access.
The build runs the tests and Go vet, then builds `cssh` with CGO disabled.
The build uses `.build/` under this directory for caches and test files.
Rebuilding leaves `cssh.db` alone.
