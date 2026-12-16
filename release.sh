#!/usr/bin/env bash
# Build locally by default. Only --publish pushes the reviewed commit and tag.
set -euo pipefail
cd -- "$(dirname -- "${BASH_SOURCE[0]}")"

fail() {
    printf 'Release stopped. %s\n' "$*" >&2
    exit 1
}

version=${1:-}
publish=${2:-}
if [[ ! $version =~ ^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]] ||
   (( $# > 2 )) || [[ -n $publish && $publish != --publish ]]; then
    echo 'Usage: ./release.sh vMAJOR.MINOR.PATCH [--publish]' >&2
    exit 2
fi

repo=TerminalAddict/cssh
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

if [[ $publish ]]; then
    commit=$(git rev-parse --verify HEAD)
    check_source
    gh auth status --hostname github.com >/dev/null 2>&1 || fail 'Sign in with gh auth login first.'
    if gh release view "$version" --repo "$repo" >/dev/null 2>&1; then
        fail "Release $version already exists. Check GitHub for published releases or drafts."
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
        printf 'Building %s for Linux %s\n' "$version" "$arch"
        GOOS=linux GOARCH="$arch" go build -mod=readonly -trimpath -buildvcs=false \
            -ldflags="-s -w -X main.version=$version" -o "$out/cssh-linux-$arch" .
    done
)
sed "s/^release=latest$/release=$version/" install.sh > "$out/install.sh"
chmod 755 "$out/install.sh"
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
else
    notes=(--generate-notes)
fi
gh release create "$version" --repo "$repo" --verify-tag --title "cssh $version" \
    "${notes[@]}" "$out/cssh-linux-amd64" "$out/cssh-linux-arm64" "$out/install.sh" "$out/SHA256SUMS"
