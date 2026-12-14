#!/usr/bin/env bash
# covercheck.sh — fail when a package subtree's statement coverage drops below a recorded baseline.
#
# Usage:
#   scripts/covercheck.sh before ./neo4j   # record the baseline
#   scripts/covercheck.sh after  ./neo4j   # compare; exit 1 on a drop
#
# Profiles and totals are stored under $COVERCHECK_DIR (default /tmp/covercheck).
set -euo pipefail

usage() {
  echo "usage: $0 before|after <pkg>   (e.g. $0 before ./neo4j)" >&2
  exit 2
}

mode="${1:-}"
pkg="${2:-}"
[[ "$mode" == "before" || "$mode" == "after" ]] || usage
[[ -n "$pkg" ]] || usage

# The script appends /... itself: './x/.../...' matches only the subpackages of ./x.
case "$pkg" in
*/...) echo "covercheck: pass a package directory without '/...' (got $pkg)" >&2; usage ;;
./*) ;;
*) echo "covercheck: package must be ./-prefixed (got $pkg)" >&2; usage ;;
esac

# '_' for a separator and '-' for '.', so that './a/b' and './a_b' name two files.
slug="${pkg#./}"
slug="${slug//\//_}"
slug="${slug//./-}"
dir="${COVERCHECK_DIR:-/tmp/covercheck}"
mkdir -p "$dir"
profile="$dir/$slug.$mode.out"

go test "${pkg%/}/..." -covermode=atomic -coverprofile="$profile" >/dev/null

total="$(go tool cover -func="$profile" | awk '/^total:/ {print $3}')"
[[ -n "$total" ]] || { echo "covercheck: no total in $profile" >&2; exit 2; }
printf '%s\n' "$total" >"$dir/$slug.$mode.total"
echo "covercheck[$mode] $pkg total=$total"

if [[ "$mode" == "after" ]]; then
  before_file="$dir/$slug.before.total"
  if [[ ! -f "$before_file" ]]; then
    echo "covercheck: no baseline for $pkg — run '$0 before $pkg' first" >&2
    exit 2
  fi
  before="$(cat "$before_file")"
  if awk -v a="${total%\%}" -v b="${before%\%}" 'BEGIN { exit (a + 0 >= b + 0) ? 0 : 1 }'; then
    echo "covercheck: OK (before=$before after=$total)"
  else
    echo "covercheck: REGRESSION (before=$before after=$total)" >&2
    exit 1
  fi
fi
