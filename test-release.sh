#!/usr/bin/env bash
# Run by release.sh. Exercise the packaged installer without GitHub or live SSH.
set -euo pipefail
umask 077
export ASSETS=$1 TAG=$2
case $(uname -sm) in
    'Linux x86_64'|'Linux amd64') native=amd64 ;;
    'Linux aarch64'|'Linux arm64') native=arm64 ;;
    *) echo 'Run the release checks on Linux AMD64 or ARM64.' >&2; exit 1 ;;
esac

[[ $(file -b "$ASSETS/cssh-linux-amd64") == *x86-64*"statically linked"* ]]
[[ $(file -b "$ASSETS/cssh-linux-arm64") == *aarch64*"statically linked"* ]]
work=$(mktemp -d "$PWD/.build/release-test.XXXXXXXX")
trap 'rm -r -- "$work"' EXIT
export HOME="$work/home" TMPDIR="$work/tmp"
unset CSSH_DB CSSH_RUNNER SSH_AUTH_SOCK
mkdir -p "$HOME/bin" "$TMPDIR" "$work/tools"
# The installer checks writable PATH entries. Only expose disposable
# directories, even when the calling user can write to a system PATH entry.
for tool in bash chmod cmp cp grep ls mktemp rm rmdir sha256sum; do
    ln -s "$(type -P "$tool")" "$work/tools/$tool"
done

# Record the chosen asset and require both URLs to refer to this release.
cat > "$work/tools/uname" <<'SH'
#!/bin/sh
echo "$PLATFORM"
SH
cat > "$work/tools/curl" <<'SH'
#!/bin/sh
set -eu
while [ "$1" != -o ]; do shift; done
out=$2
name=${out##*/}
[ "$3" = "https://github.com/TerminalAddict/cssh/releases/download/$TAG/$name" ]
cp "$ASSETS/$name" "$out"
if [ "$name" != SHA256SUMS ]; then
    echo "$name" > "$HOME/asset"
    if [ "${CORRUPT:-}" = yes ]; then printf 'bad' >> "$out"; fi
fi
SH
chmod +x "$work/tools/uname" "$work/tools/curl"
export PATH="$HOME/bin:$work/tools"
for cpu in x86_64 aarch64; do
    if PLATFORM="Linux $cpu" CORRUPT=yes bash "$ASSETS/install.sh" </dev/null >"$work/log" 2>&1; then
        echo 'Installer accepted a corrupted download.' >&2
        exit 1
    fi
    grep -Fq 'SHA-256 verification failed' "$work/log"
    if [[ $cpu == x86_64 ]]; then
        grep -Fxq cssh-linux-amd64 "$HOME/asset"
    else
        grep -Fxq cssh-linux-arm64 "$HOME/asset"
    fi
    [[ ! -e "$HOME/bin/cssh" && -z $(ls -A "$TMPDIR") ]]
done

if PLATFORM='Linux unsupported' bash "$ASSETS/install.sh" </dev/null >"$work/log" 2>&1; then
    exit 1
fi
grep -Fq 'Unsupported platform' "$work/log"

export PLATFORM="Linux $native"
printf '%s\n%s\nbuiltin\ny\ny\n' "$HOME/bin" "$HOME/bin/cssh.db" | bash "$ASSETS/install.sh"
[[ -z $(ls -A "$TMPDIR") ]]
cmp "$ASSETS/cssh-linux-$native" "$HOME/bin/cssh"
info=$("$HOME/bin/cssh" --version)
[[ ${info%%$'\n'*} == "cssh $TAG" && $info == *"cssh --check-for-updates"* ]]
[[ -f "$HOME/bin/cssh.db" ]]
completion="$HOME/.local/share/bash-completion/completions/cssh"
cmp "$completion" <("$HOME/bin/cssh" completion bash)
# shellcheck source=completion.bash
source "$completion"
complete -p cssh >/dev/null
"$HOME/bin/cssh" host add demo
[[ $("$HOME/bin/cssh" --dry-run --all) == demo ]]
COMP_WORDS=(cssh connect de)
COMP_CWORD=2
_cssh_complete
[[ ${COMPREPLY[0]} == demo ]]
printf 'Release installer passed on Linux %s\n' "$native"
