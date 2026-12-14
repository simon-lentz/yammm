#!/usr/bin/env bash
# vet.sh — vet the module for this host, plain and under -race, and for every target in its cross list, so a call
# that a target lacks fails before a push. With --host, vet this host's build alone.
#
# The cross list is every pair the Makefile ships and each member of the unix family, whose syscalls differ, save
# ios, which links through cgo, and hurd, which this toolchain does not build. Every target but this host runs
# with cgo off.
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

failed=()
for target in "${targets[@]}"; do
	if [ "${target}" = "${host}" ]; then
		GOOS="${target%%/*}" GOARCH="${target##*/}" go vet ./... || failed+=("${target}")
	elif ! GOOS="${target%%/*}" GOARCH="${target##*/}" CGO_ENABLED=0 go vet ./...; then
		failed+=("${target}")
	fi
done
GOOS="${host%%/*}" GOARCH="${host##*/}" CGO_ENABLED=1 go vet -race ./... || failed+=("${host} -race")

if [ "${#failed[@]}" -gt 0 ]; then
	printf 'vet: FAILED for %s (of %s, and %s -race)\n' "${failed[*]}" "${targets[*]}" "${host}" >&2
	exit 1
fi
printf 'vet: clean for %s, and %s -race\n' "${targets[*]}" "${host}"
