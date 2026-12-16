#!/usr/bin/env bash
# Build locally by default. Publish and version synchronization are explicit.
set -euo pipefail
cd -- "$(dirname -- "${BASH_SOURCE[0]}")"

fail() {
    printf 'Release stopped. %s\n' "$*" >&2
    exit 1
}

repo=TerminalAddict/cssh
tag_pattern='^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$'
check_source() {
    [[ $(git branch --show-current) == main ]] || fail 'Publish from main.'
    [[ $(git rev-parse HEAD) == "$commit" ]] || fail 'HEAD changed while building.'
    local state
    state=$(git status --porcelain --untracked-files=normal)
    [[ -z $state ]] || fail 'Review and commit your changes first. See git status.'
    case $(git remote get-url --push origin) in
        "git@github.com:$repo.git"|"https://github.com/$repo.git"|"https://github.com/$repo") ;;
        *) fail "Expected origin to point to github.com/$repo." ;;
    esac
}

# Announce only a live release. A failed upload must never advertise an
# unavailable binary. This second commit changes version.md alone.
sync_version() {
    local latest
    latest=$(gh api "repos/$repo/releases/latest" --jq .tag_name)
    [[ $latest =~ $tag_pattern ]] || fail "Unexpected GitHub tag $latest."
    [[ $# == 0 || $latest == "$1" ]] || fail "GitHub lists $latest as the latest release. Check the release before syncing."
    check_source
    if [[ -f version.md && $(<version.md) == "$latest" ]]; then
        printf 'version.md already lists %s\n' "$latest"
        return
    fi
    printf '%s\n' "$latest" > version.md
    git add -- version.md
    git commit --only -m "Mark $latest as the latest published release" -- version.md
    git push origin HEAD:refs/heads/main
}

if [[ $# == 1 && $1 == --sync-version ]]; then
    commit=$(git rev-parse --verify HEAD)
    sync_version
    exit 0
fi
version=${1:-}
publish=${2:-}
if [[ ! $version =~ $tag_pattern ]] || (( $# > 2 )) || [[ -n $publish && $publish != --publish ]]; then
    echo 'Usage: ./release.sh vMAJOR.MINOR.PATCH [--publish] | --sync-version' >&2
    exit 2
fi

if [[ $publish ]]; then
    commit=$(git rev-parse --verify HEAD)
    check_source
    gh auth status --hostname github.com >/dev/null 2>&1 || fail 'Sign in with gh auth login first.'
    if gh release view "$version" --repo "$repo" >/dev/null 2>&1; then
        fail "Release $version already exists. Check GitHub for published releases or drafts."
    fi
    if [[ -f version.md ]]; then
        previous=$(<version.md)
        if [[ ! $previous =~ $tag_pattern || $previous == "$version" ]] ||
                ! printf '%s\n' "$previous" "$version" | sort -V -C; then
            fail "Choose a version newer than $previous."
        fi
    fi
fi

out="$PWD/.build/releases/$version"
mkdir -p -- "$out"
assets=(cssh-linux-amd64 cssh-linux-arm64 install.sh)
./test.sh
(
    # Keep build settings and caches local without hiding GitHub credentials
    # from the publishing step.
    source ./go-env.sh
    go mod verify
    for arch in amd64 arm64; do
        GOOS=linux GOARCH="$arch" govulncheck ./...
        printf 'Building %s for Linux %s\n' "$version" "$arch"
        GOOS=linux GOARCH="$arch" go build -mod=readonly -trimpath -buildvcs=false \
            -ldflags="-s -w -X main.version=$version" -o "$out/cssh-linux-$arch" .
        printf 'Scanning final Linux %s executable\n' "$arch"
        govulncheck -mode=binary "$out/cssh-linux-$arch"
    done
)
sed "s/^release=latest$/release=$version/" install.sh > "$out/install.sh"
chmod 755 "$out/install.sh"
shellcheck --norc "$out/install.sh"
(
    cd -- "$out"
    sha256sum "${assets[@]}" > SHA256SUMS
    sha256sum --check SHA256SUMS
)
./test-release.sh "$out" "$version"
printf 'Release files in %s\n' "$out"
[[ $publish ]] || exit 0

check_source
# A single non-forced push fails if either reference would overwrite remote work.
git push --atomic origin "$commit:refs/heads/main" "$commit:refs/tags/$version"
git fetch --no-tags origin "refs/tags/$version:refs/tags/$version"
notes=()
if [[ -f releases/$version.md ]]; then
    notes=(--notes-file "releases/$version.md")
elif grep -Fxq "## $version" changelog.md; then
    # Use the new changelog entry for release notes without duplicating it.
    body=$(awk -v heading="## $version" '/^## / { show = ($0 == heading); next } show' changelog.md)
    notes=(--notes "$body")
else
    notes=(--generate-notes)
fi
gh release create "$version" --repo "$repo" --verify-tag --title "cssh $version" \
    "${notes[@]}" "$out/cssh-linux-amd64" "$out/cssh-linux-arm64" "$out/install.sh" "$out/SHA256SUMS"
sync_version "$version"
