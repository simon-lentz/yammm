#!/usr/bin/env bash
# stagedtree.sh — refuse a working tree that is not the index. `make gate` runs it first: with --all-files
# pre-commit reads the index's file list and the working tree's bodies, so a green gate describes the tree a
# commit will hold only when the two are one.
#
# Usage: scripts/stagedtree.sh
set -euo pipefail

cd "$(git rev-parse --show-toplevel)"
export LC_ALL=C

work=$(mktemp -d)
trap 'rm -rf "${work}"' EXIT
git diff --name-only --no-renames -z >"${work}/changed"
git ls-files -z --others --exclude-standard >"${work}/untracked"
if [ ! -s "${work}/changed" ] && [ ! -s "${work}/untracked" ]; then
	exit 0
fi
count() { tr -cd '\0' <"$1" | wc -c | tr -d ' '; }
if [ -s "${work}/changed" ]; then
	printf 'stagedtree: the working tree differs from the index in %d tracked file(s):\n' "$(count "${work}/changed")" >&2
	tr '\0' '\n' <"${work}/changed" | sed 's/^/  /' >&2
fi
if [ -s "${work}/untracked" ]; then
	printf 'stagedtree: %d untracked file(s) git does not ignore:\n' "$(count "${work}/untracked")" >&2
	tr '\0' '\n' <"${work}/untracked" | sed 's/^/  /' >&2
fi
printf 'stagedtree: the full gate judges the index; stage each file, or stash it with git stash --include-untracked\n' >&2
exit 1
