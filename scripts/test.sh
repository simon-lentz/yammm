#!/usr/bin/env bash
# test.sh — run the module's test suite: the full gate's test definition, which `make gate`, `make test` and
# every CI test job run.
#
# The suite runs under -race, shuffled and uncached. Each package whose tests call raceskip.Skip then runs again
# without -race. Last, every benchmark runs once, with no threshold, so that one that fails fails the run.
#
# Usage: scripts/test.sh
set -euo pipefail

cd "$(git rev-parse --show-toplevel)"

. scripts/toolchain.sh

export CGO_ENABLED=1
export LC_ALL=C

list=$(scripts/packages.sh)
pkgs=()
while IFS= read -r pkg; do
	pkgs+=("${pkg}")
done <<<"${list}"

# shellcheck disable=SC2016 # the dollar names are the template's
list=$(go list -f '{{$p := .ImportPath}}{{range .TestImports}}{{$p}} {{.}}{{"\n"}}{{end}}{{range .XTestImports}}{{$p}} {{.}}{{"\n"}}{{end}}' "${pkgs[@]}" |
	tr -d '\r' | awk '$2 ~ /\/internal\/raceskip$/ { print $1 }' | sort -u)
# raceskip's own test fails if Skip would skip in this build.
skipping=(./internal/raceskip)
while IFS= read -r pkg; do
	skipping+=("${pkg}")
done <<<"${list}"

status=0
go test -race -shuffle=on -count=1 -timeout=10m "${pkgs[@]}" || status=1

printf 'test: the packages that skip a test under the race detector, without it\n'
go test -shuffle=on -count=1 -timeout=10m "${skipping[@]}" || status=1

printf 'test: every benchmark, once, without the race detector\n'
go test -run '^$' -bench . -benchtime 1x -count=1 "${pkgs[@]}" || status=1

if [ "${status}" -ne 0 ]; then
	printf 'test: FAILED\n' >&2
fi
exit "${status}"
