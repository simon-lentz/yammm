#!/usr/bin/env bash
# lintconfig.sh — check .golangci.yml against the pinned linter's own schema, read from the module cache and not
# the network. `next` is the newest schema the module ships: its versioned files stop a release short.
#
# Usage: scripts/lintconfig.sh
set -euo pipefail

cd "$(git rev-parse --show-toplevel)"

. scripts/toolchain.sh

schema="$(go list -m -f '{{.Dir}}' github.com/golangci/golangci-lint/v2)/jsonschema/golangci.next.jsonschema.json"
if [ ! -f "${schema}" ]; then
	printf 'lintconfig: schema not found at %s\n' "${schema}" >&2
	exit 1
fi

. scripts/linter.sh
"${linter}" config verify --config=.golangci.yml --schema "${schema}"
