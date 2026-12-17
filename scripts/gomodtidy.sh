#!/usr/bin/env bash
# gomodtidy.sh — assert that every tracked module is tidy, and refuse an untracked go.mod that git does not
# ignore.
#
# `go mod tidy -diff` exits non-zero for a diff and for a failure alike, so the output decides: some output means
# untidy, and none with a non-zero status means that the command failed.
#
# Usage: scripts/gomodtidy.sh
set -euo pipefail
# An exported CDPATH makes `cd` print the directory it chose, which would read as a diff.
unset CDPATH

root=$(git rev-parse --show-toplevel)
cd "${root}"

. scripts/toolchain.sh

status=0
errfile=$(mktemp)
trap 'rm -f "${errfile}"' EXIT

modules=$(git ls-files --full-name -- 'go.mod' '*/go.mod') || {
	printf 'gomodtidy: git ls-files failed; the module list is unknown\n' >&2
	exit 1
}
if [ -z "${modules}" ]; then
	printf 'gomodtidy: no tracked go.mod found under %s; the gate would pass over nothing\n' "${root}" >&2
	exit 1
fi

while IFS= read -r modfile; do
	dir=$(dirname "${modfile}")
	set +e
	output=$(cd "${dir}" && go mod tidy -diff 2>"${errfile}")
	rc=$?
	set -e
	if [ -n "${output}" ]; then
		printf '%s: go mod tidy would change this module\n%s\n' "${dir}" "${output}"
		status=1
	elif [ "${rc}" -ne 0 ]; then
		printf '%s: go mod tidy -diff failed to run (exit %d)\n' "${dir}" "${rc}" >&2
		cat "${errfile}" >&2
		status=1
	fi
done <<<"${modules}"

untracked=$(git ls-files --others --exclude-standard -- 'go.mod' '*/go.mod')
if [ -n "${untracked}" ]; then
	printf 'gomodtidy: untracked go.mod, which CI will not see:\n%s\n' "${untracked}" >&2
	status=1
fi

exit "${status}"
