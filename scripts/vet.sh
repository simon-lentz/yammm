#!/usr/bin/env bash
# vet.sh — vet the module for this host, plain and under -race, and for every target in its cross list, so a call
# that a target lacks fails before a push. With --host, vet this host's build alone. With --cross=k/n, vet every
# nth other target from the kth on, so that --host and the shares 1/n to n/n vet each target once.
#
# The cross list is every pair the Makefile ships and each member of the unix family, whose syscalls differ, save
# ios, which links through cgo, and hurd, which this toolchain does not build. Every target but this host runs
# with cgo off.
#
# Usage: scripts/vet.sh [--host | --cross=<k>/<n>]
set -euo pipefail

cd "$(git rev-parse --show-toplevel)"

. scripts/toolchain.sh

host="$(go env GOHOSTOS | tr -d '\r')/$(go env GOHOSTARCH | tr -d '\r')"
cross=(darwin/amd64 darwin/arm64 linux/amd64 linux/arm64 windows/amd64 windows/arm64
	aix/ppc64 android/arm64 dragonfly/amd64 freebsd/amd64 illumos/amd64 netbsd/amd64
	openbsd/amd64 solaris/amd64)
others=()
for target in "${cross[@]}"; do
	[ "${target}" = "${host}" ] || others+=("${target}")
done

targets=()
case "$*" in
"") targets=("${host}" "${host} -race" "${others[@]}") ;;
--host) targets=("${host}" "${host} -race") ;;
--cross=[1-9]/[1-9])
	share="${1#--cross=}"
	for i in "${!others[@]}"; do
		[ $((i % ${share#*/} + 1)) -ne "${share%/*}" ] || targets+=("${others[i]}")
	done
	;;
esac
if [ "${#targets[@]}" -eq 0 ]; then
	printf 'vet: no target for %s\n' "$*" >&2
	exit 2
fi

failed=()
for target in "${targets[@]}"; do
	case "${target}" in
	"${host}") GOOS="${host%%/*}" GOARCH="${host##*/}" go vet ./... ;;
	"${host} -race") GOOS="${host%%/*}" GOARCH="${host##*/}" CGO_ENABLED=1 go vet -race ./... ;;
	*) GOOS="${target%%/*}" GOARCH="${target##*/}" CGO_ENABLED=0 go vet ./... ;;
	esac || failed+=("${target}")
done

if [ "${#failed[@]}" -gt 0 ]; then
	printf 'vet: FAILED for %s (of %s)\n' "${failed[*]}" "${targets[*]}" >&2
	exit 1
fi
printf 'vet: clean for %s\n' "${targets[*]}"
