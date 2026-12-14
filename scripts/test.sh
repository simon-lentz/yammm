#!/usr/bin/env bash
# test.sh — run the module's test suite: the full gate's test definition, which `make gate`, `make test` and
# every CI test job run.
#
# The suite runs under -race, shuffled and uncached. Each package that only the plain build reads, and each test
# raceskip.Skip skipped, then runs without -race. internal/testsummary judges each run: every package must report
# a result, and a package over 70% of the -timeout is named.
#
# Last, every benchmark runs once, without -race and with no threshold, so that one that fails or passes
# TEST_BENCH_LIMIT fails the run. The limit is whole seconds, minutes or hours, as 90s or 2m, from one second to
# 24 hours; the default is two minutes.
#
# TEST_DURATIONS names a file that takes the seconds of every package and test of the -race run, a relative name
# read from the repository root.
#
# Usage: [TEST_DURATIONS=FILE] [TEST_BENCH_LIMIT=LIMIT] scripts/test.sh
set -euo pipefail

cd "$(git rev-parse --show-toplevel)"

. scripts/toolchain.sh

export CGO_ENABLED=1
export LC_ALL=C

# internal/mutants reads TEST_BENCH_LIMIT by the same rule (parseLimit).
bench_limit=${TEST_BENCH_LIMIT:-2m}
seconds=0
if [[ ${bench_limit} =~ ^([1-9][0-9]{0,5})([smh])$ ]]; then
	case ${BASH_REMATCH[2]} in
	s) seconds=${BASH_REMATCH[1]} ;;
	m) seconds=$((BASH_REMATCH[1] * 60)) ;;
	h) seconds=$((BASH_REMATCH[1] * 3600)) ;;
	esac
fi
if [ "${seconds}" -lt 1 ] || [ "${seconds}" -gt 86400 ]; then
	printf 'test: TEST_BENCH_LIMIT must be a whole number of seconds, minutes or hours from 1 up to 24 hours, with no leading zero, such as 90s or 2m, got "%s"\n' "${bench_limit}" >&2
	exit 2
fi

annotate=false
if [ "${GITHUB_ACTIONS:-}" = true ]; then
	annotate=true
fi

# macOS mktemp -d ignores TMPDIR without a template.
work=$(mktemp -d "${TMPDIR:-/tmp}/test.XXXXXXXX")
trap 'rm -rf "${work}"' EXIT
# go test starts the -exec runner from each package's directory, so its path must not be relative.
case ${work} in
/*) ;;
*) work="$(pwd)/${work}" ;;
esac

runner="${work}/mutants$(go env GOEXE | tr -d '\r')"
# go test splits -exec at white space, and a field that opens on a quote runs to the same quote.
case ${runner} in
*[[:space:]]*"'"*'"'* | *[[:space:]]*'"'*"'"* | *"'"*[[:space:]]*'"'* | *'"'*[[:space:]]*"'"* | *"'"*'"'*[[:space:]]* | *'"'*"'"*[[:space:]]*) exec_value="" ;;
*[[:space:]]*"'"* | *"'"*[[:space:]]*) exec_value="\"${runner}\" -supervise" ;;
*[[:space:]]*) exec_value="'${runner}' -supervise" ;;
*) exec_value="${runner} -supervise" ;;
esac
if [ -z "${exec_value}" ]; then
	printf 'test: the runner'"'"'s path %s holds white space and both quote characters, which no -exec value can hold; set TMPDIR to another directory\n' "${runner}" >&2
	exit 2
fi

# Each list's notes print once; a note is a line and the indented lines under it.
status=0
YAMMM_PACKAGES_TRACKED="${work}/tracked" scripts/packages.sh -race >"${work}/race" 2>"${work}/notes" || status=$?
if [ "${status}" -eq 0 ]; then
	YAMMM_PACKAGES_TRACKED="${work}/tracked" scripts/packages.sh >"${work}/plain" 2>>"${work}/notes" || status=$?
fi
awk 'function flush() { if (note != "" && !seen[note]++) printf "%s", note; note = "" }
	!/^ / { flush() }
	{ note = note $0 "\n" }
	END { flush() }' "${work}/notes" >&2
if [ "${status}" -ne 0 ]; then
	exit "${status}"
fi
pkgs=()
while IFS= read -r pkg; do
	pkgs+=("${pkg}")
done <"${work}/race"
plain=()
while IFS= read -r pkg; do
	plain+=("${pkg}")
done <"${work}/plain"
only=()
while IFS= read -r pkg; do
	only+=("${pkg}")
done < <(comm -13 "${work}/race" "${work}/plain")

summary="${work}/testsummary$(go env GOEXE | tr -d '\r')"
go build -o "${summary}" ./internal/testsummary

set +e
go test -json -race -shuffle=on -count=1 -timeout=10m "${pkgs[@]}" 2>&1 |
	"${summary}" -race-skips="${work}/race-skips" -durations="${TEST_DURATIONS:-}" -slowest=5 -timeout=10m -annotate="${annotate}" "${pkgs[@]}"
codes=("${PIPESTATUS[@]}")
set -e
if [ "${codes[0]}" -ne 0 ] || [ "${codes[1]}" -ne 0 ]; then
	status=1
fi

# rerun <package> <test>... runs the named tests again without -race. -run selects by top-level test, and the
# summary requires each named one.
rerun() {
	local pkg=$1 name tops="" shown="" codes
	local required=()
	shift
	for name in "$@"; do
		case "|${tops}|" in *"|${name%%/*}|"*) ;; *) tops="${tops:+${tops}|}${name%%/*}" ;; esac
		shown="${shown:+${shown},}${name}"
		required+=("-require=${name}")
	done
	printf 'test: %s in %s, again without the race detector\n' "${shown}" "${pkg}"
	set +e
	go test -json -shuffle=on -count=1 -timeout=10m -run "^(${tops})\$" "${pkg}" 2>&1 |
		"${summary}" -timeout=10m -annotate="${annotate}" "${required[@]}" "${pkg}"
	codes=("${PIPESTATUS[@]}")
	set -e
	if [ "${codes[0]}" -ne 0 ] || [ "${codes[1]}" -ne 0 ]; then
		status=1
	fi
}

if [ "${#only[@]}" -gt 0 ]; then
	printf 'test: %s, which only the build without the race detector reads, without it\n' "${only[*]}"
	set +e
	go test -json -shuffle=on -count=1 -timeout=10m "${only[@]}" 2>&1 |
		"${summary}" -timeout=10m -annotate="${annotate}" "${only[@]}"
	codes=("${PIPESTATUS[@]}")
	set -e
	if [ "${codes[0]}" -ne 0 ] || [ "${codes[1]}" -ne 0 ]; then
		status=1
	fi
fi

# Each line is a package, a tab and a test's name, grouped by package.
if [ -s "${work}/race-skips" ]; then
	last=""
	names=()
	while IFS=$'\t' read -r -u 3 pkg name; do
		if [ -n "${last}" ] && [ "${pkg}" != "${last}" ]; then
			rerun "${last}" "${names[@]}"
			names=()
		fi
		last="${pkg}"
		names+=("${name}")
	done 3<"${work}/race-skips"
	rerun "${last}" "${names[@]}"
fi

# go test's -timeout bounds no benchmark, so internal/mutants, as the -exec runner, stops each binary at the
# limit.
printf 'test: every benchmark, once, without the race detector\n'
go build -o "${runner}" ./internal/mutants
mkdir "${work}/bench-records"
set +e
YAMMM_MUTANTS_RECORD="${work}/bench-records" YAMMM_MUTANTS_LIMIT="${bench_limit}" \
	go test -run '^$' -bench . -benchtime 1x -count=1 -timeout=2m -exec "${exec_value}" "${plain[@]}" >"${work}/bench.out" 2>&1
code=$?
set -e
if [ "${code}" -ne 0 ]; then
	cat "${work}/bench.out"
	status=1
fi

if [ "${status}" -ne 0 ]; then
	printf 'test: FAILED\n' >&2
fi
exit "${status}"
