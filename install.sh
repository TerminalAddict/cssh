#!/usr/bin/env bash
# Run with "bash install.sh" so the interactive installer can read your answers.
set -euo pipefail

# release.sh pins this to the matching tag in the downloadable copy.
release=latest
url=https://github.com/TerminalAddict/cssh/releases
if [[ $release == latest ]]; then
    url+="/latest/download"
else
    url+="/download/$release"
fi

if (( $# )); then
    echo 'Usage: bash install.sh' >&2
    exit 2
fi

platform=$(uname -sm)
case "$platform" in
    'Linux x86_64'|'Linux amd64') asset=cssh-linux-amd64 ;;
    'Linux aarch64'|'Linux arm64') asset=cssh-linux-arm64 ;;
    *) printf 'Unsupported platform %s. Choose Linux AMD64 or ARM64, or build from source.\n' "$platform" >&2; exit 1 ;;
esac

for tool in curl sha256sum mktemp; do
    if ! command -v "$tool" >/dev/null; then
        printf 'Missing %s. Install it or download the binary manually.\n' "$tool" >&2
        exit 1
    fi
done

work=$(mktemp -d -- "${TMPDIR:-/tmp}/cssh-install.XXXXXXXX")
cleanup() {
    rm -f -- "$work/$asset" "$work/SHA256SUMS"
    rmdir -- "$work"
}
trap cleanup EXIT

printf 'Downloading %s (%s)\n' "$asset" "$release"
for name in SHA256SUMS "$asset"; do
    curl -q --proto '=https' --proto-redir '=https' -fsSL --retry 2 -o "$work/$name" "$url/$name"
done

# Check only the exact file we downloaded. Never treat manifest entries as paths.
actual=$(cd -- "$work" && sha256sum "$asset")
if ! grep -Fxq -- "$actual" "$work/SHA256SUMS"; then
    printf 'SHA-256 verification failed for %s. Installation stopped.\n' "$asset" >&2
    exit 1
fi

printf 'Verified %s\n' "$asset"
chmod 700 "$work/$asset"
"$work/$asset" --install
