# shellcheck shell=bash
# Shared environment for build.sh and test.sh, both run in the project directory.
build="$PWD/.build"
export HOME="$build/home" GOPATH="$build/gopath" GOMODCACHE="$build/gopath/pkg/mod"
export GOCACHE="$build/cache" TMPDIR="$build/tmp" GOTMPDIR="$build/tmp"
export XDG_CONFIG_HOME="$HOME/config" XDG_CACHE_HOME="$HOME/cache"
export GOENV=off GOWORK=off GOTOOLCHAIN=auto CGO_ENABLED=0
mkdir -p "$HOME" "$GOPATH" "$GOCACHE" "$TMPDIR"
unset CSSH_DB CSSH_RUNNER CSSH_CHECK_KEY CSSH_CHECK_KNOWN_HOSTS SSH_AUTH_SOCK
