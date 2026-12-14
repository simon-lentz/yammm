#!/usr/bin/env bash
# vet.sh — vet the module for this host, plain and under -race, and for every target in its cross list, so a call
# that a target lacks fails before a push. With --host, vet this host's build alone.
#
# The cross list is every pair the Makefile ships and each member of the unix family, whose syscalls differ, save
# ios, which links through cgo, and hurd, which this toolchain does not build. Every target but this host runs
# with cgo off.
#
# A full run also fails when no build of the test workflow reads a package from a tracked directory.
#
# Usage: scripts/vet.sh [--host]
set -euo pipefail

cd "$(git rev-parse --show-toplevel)"

. scripts/toolchain.sh

host="$(go env GOHOSTOS | tr -d '\r')/$(go env GOHOSTARCH | tr -d '\r')"
cross=(darwin/amd64 darwin/arm64 linux/amd64 linux/arm64 windows/amd64 windows/arm64
	aix/ppc64 android/arm64 dragonfly/amd64 freebsd/amd64 illumos/amd64 netbsd/amd64
	openbsd/amd64 solaris/amd64)
targets=("${host}")
if [ "${1:-}" != "--host" ]; then
	for target in "${cross[@]}"; do
		[ "${target}" = "${host}" ] || targets+=("${target}")
	done
fi

work=$(mktemp -d)
trap 'rm -rf "${work}"' EXIT

# packages <unbuilt> <target> [go list build flags...] prints the target's package list and writes the directories
# it reads nothing from to unbuilt.<unbuilt>.
packages() {
	local unbuilt=$1 target=$2
	shift 2
	GOOS="${target%%/*}" GOARCH="${target##*/}" YAMMM_PACKAGES_TRACKED="${work}/tracked" \
		scripts/packages.sh --unbuilt "${work}/unbuilt.${unbuilt}" "$@" 2>>"${work}/notes"
}

# notes prints each of packages.sh's notes once; a note is a line and the indented lines under it.
printed=0
notes() {
	awk -v from="${printed}" '
		function flush() { if (note != "" && !seen[note]++ && start > from) printf "%s", note; note = "" }
		!/^ / { flush(); start = NR }
		{ note = note $0 "\n" }
		END { flush() }' "${work}/notes" >&2
	printed=$(wc -l <"${work}/notes" | tr -d ' ')
}

failed=()
n=0
for target in "${targets[@]}"; do
	cgo=0
	[ "${target}" != "${host}" ] || cgo=${CGO_ENABLED:-}
	n=$((n + 1))
	if ! list=$(CGO_ENABLED=${cgo} packages "${n}" "${target}"); then
		notes
		exit 1
	fi
	pkgs=()
	while IFS= read -r pkg; do
		pkgs+=("${pkg}")
	done <<<"${list}"
	if [ "${target}" = "${host}" ]; then
		GOOS="${target%%/*}" GOARCH="${target##*/}" go vet "${pkgs[@]}" || failed+=("${target}")
	elif ! GOOS="${target%%/*}" GOARCH="${target##*/}" CGO_ENABLED=0 go vet "${pkgs[@]}"; then
		failed+=("${target}")
	fi
done
if ! list=$(CGO_ENABLED=1 packages host-race "${host}" -race); then
	notes
	exit 1
fi
pkgs=()
while IFS= read -r pkg; do
	pkgs+=("${pkg}")
done <<<"${list}"
if ! GOOS="${host%%/*}" GOARCH="${host##*/}" CGO_ENABLED=1 go vet -race "${pkgs[@]}"; then
	failed+=("${host} -race")
fi

# The test workflow's builds, one a line: target, CGO_ENABLED, GOEXPERIMENT, build flags and the one directory
# tested, "-" for none. GOFLAGS is cleared, as CI sets none.
unread=""
if [ "${1:-}" != "--host" ]; then
	builds=()
	for target in "${cross[@]}"; do
		# the cross-vet job
		[ "${target}" = linux/amd64 ] || builds+=("${target} 0 - - -")
	done
	for target in linux/amd64 windows/amd64 darwin/arm64; do
		# each test host's check job and test job
		builds+=("${target} 1 - - -" "${target} 1 - -tags=mermaid,neo4j_integration -" "${target} 1 - -race -")
	done
	builds+=(
		"linux/amd64 1 - -tags=mermaid schema/markdown"
		"linux/amd64 1 - -tags=neo4j_integration neo4j/integration"
		"linux/amd64 1 jsonv2 - -"
		"linux/amd64 1 jsonv2 -race -"
	)
	module=$(GOFLAGS='' go list -m | tr -d '\r')
	: >"${work}/read"
	for build in "${builds[@]}"; do
		read -r target cgo experiment flags dir <<<"${build}"
		[ "${experiment}" != - ] || experiment=""
		args=()
		[ "${flags}" = - ] || args=("${flags}")
		n=$((n + 1))
		CGO_ENABLED=${cgo} GOEXPERIMENT=${experiment} GOFLAGS='' packages "ci.${n}" "${target}" "${args[@]+"${args[@]}"}" >"${work}/list" || {
			notes
			exit 1
		}
		awk -v module="${module}" -v dir="${dir}" '{
			d = ($0 == module) ? "." : substr($0, length(module) + 2)
			if (dir == "-" || d == dir) print d
		}' "${work}/list" >>"${work}/read"
	done
	unread=$(sort -u "${work}/read" | comm -13 - <(sort -u "${work}/tracked"))
fi
notes

if [ -n "${unread}" ]; then
	printf 'vet: no build of the test workflow reads a package from these tracked directories:\n' >&2
	printf '%s\n' "${unread}" | sed 's/^/  /' >&2
	failed+=("every target")
fi

if [ "${#failed[@]}" -gt 0 ]; then
	printf 'vet: FAILED for %s (of %s, and %s -race)\n' "${failed[*]}" "${targets[*]}" "${host}" >&2
	exit 1
fi
printf 'vet: clean for %s, and %s -race\n' "${targets[*]}" "${host}"
