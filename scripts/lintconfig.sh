#!/usr/bin/env bash
# lintconfig.sh — check .golangci.yml against the schema the pinned linter holds.
#
# Usage: scripts/lintconfig.sh
set -euo pipefail

cd "$(git rev-parse --show-toplevel)"

. scripts/toolchain.sh
. scripts/linter.sh

"${linter}" config verify --config=.golangci.yml
