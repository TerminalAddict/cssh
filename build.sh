#!/usr/bin/env bash
# Build and test without using the user's shared Go caches or system temp folder.
set -euo pipefail
cd -- "$(dirname -- "${BASH_SOURCE[0]}")"
source ./go-env.sh
go test -count=1 ./...
go vet ./...
go build -trimpath -buildvcs=false -ldflags="-s -w" -o cssh .
printf 'Built %s/cssh\n' "$PWD"
