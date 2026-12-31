#!/usr/bin/env bash
# test.sh — run the module's test suite: the full gate's test definition, which `make gate`, `make test` and
# every CI host run.
#
# The suite runs under -race, shuffled and uncached. Each package whose tests call raceskip.Skip then runs again
# without -race. Last, every benchmark runs once, with no threshold, so that one that fails fails the run.
#
# A program built with -race sleeps for one second at its exit, so that a goroutine that still runs can show a race.
# The tests start many such programs, so the suite sets 50 ms. A value in the caller's GORACE wins.
#
# With an argument it runs one part: `race` is the suite under -race, and `plain` is the rest.
#
# Usage: scripts/test.sh [race|plain]
set -euo pipefail

part="${*:-all}"
case "${part}" in
all | race | plain) ;;
*)
	printf 'test: no part has the name %s\n' "${part}" >&2
	exit 2
	;;
esac

cd "$(git rev-parse --show-toplevel)"

. scripts/toolchain.sh

export CGO_ENABLED=1
export LC_ALL=C

# shellcheck disable=SC2016 # the dollar names are the template's
list=$(go list -f '{{$p := .ImportPath}}{{range .TestImports}}{{$p}} {{.}}{{"\n"}}{{end}}{{range .XTestImports}}{{$p}} {{.}}{{"\n"}}{{end}}' ./... |
	tr -d '\r' | awk '$2 ~ /\/internal\/raceskip$/ { print $1 }' | sort -u)
# raceskip's own test fails if Skip would skip in this build.
skipping=(./internal/raceskip)
while IFS= read -r pkg; do
	skipping+=("${pkg}")
done <<<"${list}"

status=0
if [ "${part}" != plain ]; then
	GORACE="atexit_sleep_ms=50 ${GORACE:-}" go test -race -shuffle=on -count=1 -timeout=10m ./... || status=1
fi

if [ "${part}" != race ]; then
	printf 'test: the packages that skip a test under the race detector, without it\n'
	go test -shuffle=on -count=1 -timeout=10m "${skipping[@]}" || status=1

	printf 'test: every benchmark, once, without the race detector\n'
	list=$(git grep -l '^func Benchmark' -- '*_test.go' | xargs -n 1 dirname | sort -u)
	benchmarks=()
	while IFS= read -r dir; do
		benchmarks+=("./${dir}")
	done <<<"${list}"
	go test -run '^$' -bench . -benchtime 1x -count=1 "${benchmarks[@]}" || status=1
fi

if [ "${status}" -ne 0 ]; then
	printf 'test: FAILED\n' >&2
fi
exit "${status}"
