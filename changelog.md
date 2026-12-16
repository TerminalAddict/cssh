# Changelog

[Latest published version](version.md) · [All releases](https://github.com/TerminalAddict/cssh/releases)

## v0.3.2

Released 17 December 2026.

- Fixed a group creation error when the group name also appeared in **Aliases**. A group named `ssl` with shortcut `s` now saves as `-s, --ssl` even if you enter `ssl` again as an alias.
- The manager, command line and CSV import ignore repeated aliases within a group. Renaming a group to one of its aliases also works.
- The manager and `cssh group --help` explain that aliases are optional. Conflict messages now identify both groups sharing an option or tell you when cssh reserves it.

## v0.3.1

Released 17 December 2026.

**Bash completion users upgrading from v0.3.0** should [refresh the saved completion script](https://github.com/TerminalAddict/cssh/blob/v0.3.1/CSSH.md#bash-completion) after updating. The older script can run a different local executable when you press Tab. The binary updater leaves your shell files alone.

- The manager rejects stale changes and connection previews. Automatic backups and replacement imports now share one SQLite writer reservation.
- Completion runs only the trusted copy of cssh that generated the helper. Existing SQLite files are checked before use. Unrelated databases are left untouched.
- Imported text cannot insert terminal controls into inventory displays. CSV exports escape formula-like values reversibly. Truncated membership and exclusion rows are rejected.
- Installations, exports and backups publish complete files without overwriting existing ones. Installation and updates share a directory lock. Choose a private executable directory.
- Select a literal numeric name with `=2` or row two with `#2`. Older groups that conflict with new commands remain accessible through their `_hosts` flags.
- Updated the Go toolchain and SSH test dependency. Development and release checks run ShellCheck and govulncheck. Both Linux binaries are scanned before publication.

## v0.3.0

Released 17 December 2026.

- Bash completion now suggests commands, options, hostnames, group shortcuts, aliases and locations from your current inventory. Group membership suggestions change as you edit the database.
- `cssh --install` offers to install Bash completion and preserves any existing completion file. Shell startup files stay untouched.
- Tab completion opens an existing inventory read-only and never launches SSH.

**Upgrading from v0.2.0?** Run `cssh --update`, then `source <(cssh completion bash)` in Bash. See [Bash setup](https://github.com/TerminalAddict/cssh/blob/main/CSSH.md#bash-completion) to enable it permanently.

## v0.2.0

Released 16 December 2026.

- `cssh --version` now suggests the command for checking updates. It still works offline.
- `cssh --check-for-updates` compares your build with the latest published release and tells you when to run `cssh --update`.
- `cssh --update` downloads the matching Linux AMD64 or ARM64 binary, checks its SHA-256 digest and version, then replaces the executable in place. Your database and private settings stay where they are.
- The [README](https://github.com/TerminalAddict/cssh#readme) now includes a reproducible animation of the management menu and four synchronized tmux panes.

**Upgrading from v0.1.0** requires a [one-time manual upgrade](https://github.com/TerminalAddict/cssh#updates). New users can [install the latest release](https://github.com/TerminalAddict/cssh#install) directly.

## v0.1.0

Released 16 December 2026.

- First [Linux release](https://github.com/TerminalAddict/cssh/releases/tag/v0.1.0) with standalone AMD64 and ARM64 binaries and a Bash installer.
- Manage a local SQLite inventory through the interactive menu or command line. Import and export CSV files and back up the database.
- Select hosts by group, combine overlapping groups, preview connections and exclude hosts or groups from `--all`.
- Launch labelled tmux panes through OpenSSH, with synchronized input by default and `--no-sync` for independent typing.
