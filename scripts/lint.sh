#!/usr/bin/env bash
# lint.sh — lint the module for this host and for windows/amd64, the pair CI's Windows job lints, since
# golangci-lint type-checks one GOOS and GOARCH per run. With --host first, lint this host's build alone.
#
# The linter is scripts/linter.sh's. The arguments are flags of `golangci-lint run`; a path among them adds to
# the package list and does not narrow it.
#
# Usage: scripts/lint.sh [--host] [run arguments...]
set -euo pipefail

cd "$(git rev-parse --show-toplevel)"

. scripts/toolchain.sh

host="$(go env GOHOSTOS | tr -d '\r')/$(go env GOHOSTARCH | tr -d '\r')"
targets=("${host}")
if [ "${1:-}" = "--host" ]; then
	shift
elif [ "${host}" != windows/amd64 ]; then
	targets+=(windows/amd64)
fi

. scripts/linter.sh

failed=()
for target in "${targets[@]}"; do
	if [ "${target}" = "${host}" ]; then
		GOOS="${target%%/*}" GOARCH="${target##*/}" "${linter}" run "$@" ./... || failed+=("${target}")
	elif ! GOOS="${target%%/*}" GOARCH="${target##*/}" CGO_ENABLED=0 "${linter}" run "$@" ./...; then
		failed+=("${target}")
	fi
done

if [ "${#failed[@]}" -gt 0 ]; then
	printf 'lint: FAILED for %s (of %s)\n' "${failed[*]}" "${targets[*]}" >&2
	exit 1
fi
printf 'lint: clean for %s\n' "${targets[*]}"
