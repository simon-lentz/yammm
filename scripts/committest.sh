#!/usr/bin/env bash
# committest.sh — run the module's tests as the commit gate does: with go test's result cache and without the
# race detector. scripts/test.sh is the full gate's definition.
#
# Usage: scripts/committest.sh
set -euo pipefail

cd "$(git rev-parse --show-toplevel)"

. scripts/toolchain.sh

export CGO_ENABLED=1
export LC_ALL=C

# go test's result cache does not see the index that git reads in a child process, so a test that lists the
# tracked files reads this digest of their names (internal/gittree).
YAMMM_TRACKED_FILES=$(git ls-files -z | git hash-object --stdin)
export YAMMM_TRACKED_FILES

list=$(scripts/packages.sh)
pkgs=()
while IFS= read -r pkg; do
	pkgs+=("${pkg}")
done <<<"${list}"

go test "${pkgs[@]}"
