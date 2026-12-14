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

module=$(go list -m | tr -d '\r')
failed=()
for target in "${targets[@]}"; do
	cgo=0
	[ "${target}" != "${host}" ] || cgo=${CGO_ENABLED:-}
	list=$(GOOS="${target%%/*}" GOARCH="${target##*/}" CGO_ENABLED=${cgo} scripts/packages.sh)
	# golangci-lint reads a bare argument as a directory under ./.
	dirs=()
	while IFS= read -r pkg; do
		if [ "${pkg}" = "${module}" ]; then
			dirs+=(.)
		else
			dirs+=("./${pkg#"${module}"/}")
		fi
	done <<<"${list}"
	if [ "${target}" = "${host}" ]; then
		GOOS="${target%%/*}" GOARCH="${target##*/}" "${linter}" run "$@" "${dirs[@]}" || failed+=("${target}")
	elif ! GOOS="${target%%/*}" GOARCH="${target##*/}" CGO_ENABLED=0 "${linter}" run "$@" "${dirs[@]}"; then
		failed+=("${target}")
	fi
done

if [ "${#failed[@]}" -gt 0 ]; then
	printf 'lint: FAILED for %s (of %s)\n' "${failed[*]}" "${targets[*]}" >&2
	exit 1
fi
printf 'lint: clean for %s\n' "${targets[*]}"
