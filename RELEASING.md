# Releasing cssh

Run the release script from the repository root on Linux AMD64 or ARM64.
The version must have the form `vMAJOR.MINOR.PATCH`. The examples use a
future patch version. Pick a new version for each release.

## Build and test locally

The build needs Bash, Go 1.23+, the OpenSSH client, `file` and standard
Linux utilities including `sha256sum`. Have tmux 3.3+ on your path to
include the real pane tests. The first build downloads Go modules.

```bash
./release.sh v0.1.1
```

This runs the Go suite, coverage check, vet and module verification. It
cross-compiles two static binaries with the version embedded and pins the
installer to that release. The installer tests use local files and a
temporary home directory. They check CPU selection, corrupted downloads,
cleanup and installation on the build machine's architecture.

The output in `.build/releases/v0.1.1/` contains exactly four release assets.

| File | Purpose |
| --- | --- |
| `cssh-linux-amd64` | Standalone Intel and AMD x86-64 binary |
| `cssh-linux-arm64` | Standalone 64-bit ARM binary |
| `install.sh` | Bash downloader and interactive installer |
| `SHA256SUMS` | SHA-256 digests for the other three files |

This local build leaves Git branches, tags and GitHub unchanged.

## Publish to GitHub

Use a checkout of `TerminalAddict/cssh` with push access to `origin` and an
authenticated GitHub CLI (`gh auth status`). Start on `main`. Optionally
write release notes in `releases/v0.1.1.md`. When the file is absent,
GitHub generates the notes.

1. Review `git status` and stage the intended source, tests and docs.
   Keep inventories, exports, credentials and generated files private.
2. Review `git diff --cached` and commit the changes. The script publishes
   the current commit and refuses a dirty working tree.
3. Run the publishing command.

```bash
./release.sh v0.1.1 --publish
```

This repeats the local checks, pushes the commit to `main` and the matching
tag together, then publishes the four assets as a GitHub Release. The push
does not force updates. The script never commits files for you.

Open the [release page](https://github.com/TerminalAddict/cssh/releases)
and check the version, tag and downloads. To verify every published byte
against the local build, run these commands with a fresh download directory.

```bash
mkdir -p .build/verify/v0.1.1
gh release download v0.1.1 --dir .build/verify/v0.1.1
cmp .build/releases/v0.1.1/SHA256SUMS .build/verify/v0.1.1/SHA256SUMS
(cd .build/verify/v0.1.1 && sha256sum --check SHA256SUMS)
```

If a network failure interrupts publishing after the push, check the tag
and the GitHub Releases page. When the tag matches the same commit and
there is no release or draft, rerun the same command. If a draft exists,
review its assets and finish it on GitHub. Never move a published tag.
