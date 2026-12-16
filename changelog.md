# Changelog

[Latest published version](version.md) · [All releases](https://github.com/TerminalAddict/cssh/releases)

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
