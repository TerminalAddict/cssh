#!/usr/bin/env bash
# Mandatory development and release checks. Never connect to an inventory host.
set -euo pipefail
cd -- "$(dirname -- "${BASH_SOURCE[0]}")"
source ./go-env.sh

for tool in shellcheck govulncheck; do
    command -v "$tool" >/dev/null || { printf 'Missing development tool %s\n' "$tool" >&2; exit 1; }
done

printf 'Checking Bash and POSIX shell scripts with ShellCheck\n'
shellcheck --norc -x ./*.sh ./*.bash demo/*.sh
printf 'Checking Go code and tests against the Go vulnerability database\n'
govulncheck -show=version -test ./...
# Some scanner versions omit modules imported exclusively by _test.go files.
govulncheck -scan=package golang.org/x/crypto/ssh
