#!/usr/bin/env bash
# The SSH tests are loopback-only. The scanner queries the Go advisory database.
set -euo pipefail
cd -- "$(dirname -- "${BASH_SOURCE[0]}")"
source ./go-env.sh

if (( $# )); then
    echo 'Usage: ./test.sh (no arguments, local tests only)' >&2
    exit 2
fi
printf 'Testing management, selections and isolated SSH on 127.0.0.1\n'
go test -count=1 -timeout=90s -coverprofile="$build/coverage.out" ./...
go vet ./...
go tool cover -func="$build/coverage.out" > "$build/functions.txt"

# Make new, completely untested functions visible during development.
total=0
missed=0
while read -r location name percent; do
    [[ $location == total: ]] && continue
    (( total += 1 ))
    if [[ $percent == 0.0% ]]; then
        printf 'Untested function %s in %s\n' "$name" "$location" >&2
        (( missed += 1 ))
    fi
done < "$build/functions.txt"
printf 'Exercised %d of %d Go functions. See .build/functions.txt for statement coverage.\n' "$((total-missed))" "$total"
(( total > 0 && missed == 0 ))
./scan.sh
