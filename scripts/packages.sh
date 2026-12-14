#!/usr/bin/env bash
# packages.sh — print the module's packages that hold a git-tracked Go file and that one build reads, one import
# path per line. The gate scripts take their package set from here: `./...` alone also reaches gitignored trees,
# such as editors/vscode/node_modules, that CI's checkout does not hold.
#
# GOOS, GOARCH, CGO_ENABLED and GOEXPERIMENT choose the build, and the arguments are go list build flags.
#
# A package whose every Go file git ignores, and a tracked directory this build reads no package from, are left
# out and named on stderr. --unbuilt FILE also writes the second kind to FILE, one directory a line.
#
# The run stops with go list's exit status when go list fails, with exit 2 for an argument it cannot use, and
# with exit 1 when no package holds a tracked Go file or when the checkout is not what CI checks out:
#  - an untracked Go file sits in a tracked package, where the go command would compile it;
#  - an untracked Go file that git does not ignore sits where a tracked package can import it;
#  - a tracked Go file's nearest go.mod is not tracked;
#  - a go.work is in effect.
# --check makes these refusals alone, and lists nothing.
#
# YAMMM_PACKAGES_TRACKED names a file that the first of several runs over one tree fills with the tracked
# directories. A later run reads it and skips the refusals above, save the go.work one.
#
# Usage: scripts/packages.sh --check
#        [YAMMM_PACKAGES_TRACKED=FILE] scripts/packages.sh [--unbuilt FILE] [go list build flags...]
set -euo pipefail

unbuilt=""
check=no
if [ "${1:-}" = "--check" ]; then
	if [ "$#" -ne 1 ]; then
		printf 'packages: --check takes no other argument\n' >&2
		exit 2
	fi
	check=yes
	shift
elif [ "${1:-}" = "--unbuilt" ]; then
	if [ "$#" -lt 2 ] || [ -z "$2" ]; then
		printf 'packages: --unbuilt needs a file\n' >&2
		exit 2
	fi
	unbuilt=$2
	shift 2
fi
# A relative name is the caller's. A Windows drive or UNC path is absolute.
case "${unbuilt}" in
"" | /* | [A-Za-z]:[\\/]* | [\\/][\\/]*) ;;
*) unbuilt="$(pwd)/${unbuilt}" ;;
esac

cd "$(git rev-parse --show-toplevel)"
export LC_ALL=C

work=$(go env GOWORK | tr -d '\r')
if [ -n "${work}" ] && [ "${work}" != off ]; then
	printf 'packages: the go command reads the workspace %s, so its package list is not this module'"'"'s alone; set GOWORK=off\n' "${work}" >&2
	exit 1
fi

tracked=$(mktemp)
untracked=$(mktemp)
listed=$(mktemp)
excluded=$(mktemp)
suite=$(mktemp)
built=$(mktemp)
modules=$(mktemp)
shadowed=$(mktemp)
nested=$(mktemp)
roots=$(mktemp)
trap 'rm -f "${tracked}" "${untracked}" "${listed}" "${excluded}" "${suite}" "${built}" "${modules}" "${shadowed}" "${nested}" "${roots}"' EXIT

# dirs reads NUL-separated file paths and prints, once each and "." for the root, the directory of each Go file
# that `./...` reads, go.mod's ignore directive included. With an argument it writes there each directory it
# passes over for a go.mod git does not track.
dirs() {
	local patterns dir nested d out=${1:-}
	# go mod edit -json writes a newline in a pattern as "\n", so one line is one pattern.
	patterns=$(go mod edit -json | awk '
		/^\t"Ignore": \[/ { in_ignore = 1; next }
		in_ignore && /^\t\]/ { in_ignore = 0 }
		in_ignore && /"Path":/ { sub(/^[^:]*: *"/, ""); sub(/",?$/, ""); print }')
	tr '\0' '\n' | IGNORE_PATTERNS=${patterns} awk -F/ -v OFS=/ '
		function hex(h,    v, i) {
			v = 0
			for (i = 1; i <= length(h); i++) v = v * 16 + index("0123456789abcdef", substr(tolower(h), i, 1)) - 1
			return v
		}
		# LC_ALL=C makes %c write one byte.
		function utf8(v) {
			if (v < 128) return sprintf("%c", v)
			if (v < 2048) return sprintf("%c%c", 192 + int(v / 64), 128 + v % 64)
			return sprintf("%c%c%c", 224 + int(v / 4096), 128 + int(v / 64) % 64, 128 + v % 64)
		}
		function unjson(s,    out, c, k) {
			out = ""
			while ((k = index(s, "\\")) > 0) {
				out = out substr(s, 1, k - 1)
				c = substr(s, k + 1, 1)
				if (c == "u") {
					out = out utf8(hex(substr(s, k + 2, 4)))
					s = substr(s, k + 6)
				} else {
					out = out (c == "t" ? "\t" : c == "n" ? "\n" : c == "r" ? "\r" : c == "b" ? "\b" : c == "f" ? "\f" : c)
					s = substr(s, k + 2)
				}
			}
			return out s
		}
		function ignored(path,    j) {
			for (j = 1; j <= n; j++) {
				if (p[j] == "") continue
				if (relative[j] ? index(path, p[j]) == 1 : index(path, p[j]) > 0) return 1
			}
			return 0
		}
		BEGIN {
			n = split(ENVIRON["IGNORE_PATTERNS"], p, "\n")
			for (j = 1; j <= n; j++) {
				if (p[j] == "") continue
				p[j] = unjson(p[j])
				relative[j] = sub(/^\.\//, "", p[j])
				if (p[j] !~ /^\//) p[j] = "/" p[j]
				if (p[j] !~ /\/$/) p[j] = p[j] "/"
			}
			root_ignored = ignored("/./")
		}
		root_ignored || $NF ~ /^[._]/ { next }
		{
			NF--
			for (i = 1; i <= NF; i++) {
				if ($i == "testdata" || $i ~ /^[._]/ || (i < NF && $i == "vendor")) next
			}
			if (NF && ignored("/" $0 "/")) next
			print (NF ? $0 : ".")
		}' | sort -u | while IFS= read -r dir; do
		nested=no
		d=${dir}
		while [ "${d}" != . ]; do
			if [ -f "${d}/go.mod" ]; then
				nested=yes
				if [ -n "${out}" ] && ! grep -qxF -- "${d}/go.mod" "${modules}"; then
					printf '%s\n' "${dir}" >>"${out}"
				fi
				break
			fi
			# Parameter expansion, since Git Bash on Windows starts a process slowly.
			case ${d} in
			*/*) d=${d%/*} ;;
			*) d=. ;;
			esac
		done
		[ "${nested}" = yes ] || printf '%s\n' "${dir}"
	done
}

module=$(go list -m | tr -d '\r')

# gomods prints each directory from dir up to the root that holds a go.mod, and "/" for one git tracks.
gomods() {
	local d=$1
	while [ "${d}" != . ]; do
		if [ -f "${d}/go.mod" ]; then
			if grep -qxF -- "${d}/go.mod" "${modules}"; then
				printf '/\n'
			else
				printf '%s\n' "${d}"
			fi
		fi
		case ${d} in
		*/*) d=${d%/*} ;;
		*) d=. ;;
		esac
	done
}
# refuse writes the tracked directories to ${tracked} and makes the header's refusals, save the go.work one.
refuse() {
	refused=no
	git ls-files -z -- 'go.mod' '*/go.mod' | tr '\0' '\n' >"${modules}"
	git ls-files -z -- '*.go' | dirs "${shadowed}" >"${tracked}"
	if [ ! -s "${tracked}" ] && [ ! -s "${shadowed}" ]; then
		printf 'packages: no package holds a tracked Go file\n' >&2
			exit 1
	fi

	if [ -s "${shadowed}" ]; then
		printf 'packages: %d tracked director(ies) below a go.mod git does not track, which go reads as another module and no commit holds; remove each go.mod:\n' "$(wc -l <"${shadowed}" | tr -d ' ')" >&2
		sed 's/^/  /' "${shadowed}" >&2
		refused=yes
	fi

	pathspecs=()
	while IFS= read -r dir; do
		if [ "${dir}" = . ]; then
			pathspecs+=(':(glob)*.go')
		else
			pathspecs+=(":(glob)$(printf '%s' "${dir}" | sed 's/[][*?\\]/\\&/g')/*.go")
		fi
	done < <(cat "${tracked}" "${shadowed}")
	if [ "${#pathspecs[@]}" -gt 0 ]; then
		git ls-files -z --others -- "${pathspecs[@]}" | tr '\0' '\n' | awk -F/ '$NF !~ /^[._]/' >"${untracked}"
	fi
	if [ -s "${untracked}" ]; then
		printf 'packages: %d untracked Go file(s) in a tracked package, which a go command building it compiles and no commit holds; add or remove each:\n' "$(wc -l <"${untracked}" | tr -d ' ')" >&2
		sed 's/^/  /' "${untracked}" >&2
		refused=yes
	fi

	# A tracked package can import one of these, at once or when the go.mod files above it are removed.
	git ls-files -z --others --exclude-standard -- '*.go' | dirs "${nested}" | comm -23 - "${tracked}" >"${untracked}"
	if [ -s "${nested}" ] && [ -s "${shadowed}" ]; then
		while IFS= read -r dir; do
			mods=$(gomods "${dir}")
			if ! printf '%s\n' "${mods}" | grep -qxF /; then
				printf '%s\n' "${mods}"
			fi
		done <"${shadowed}" | sort -u >"${roots}"
		while IFS= read -r dir; do
			mods=$(gomods "${dir}")
			if [ -s "${roots}" ] && ! printf '%s\n' "${mods}" | grep -qvxF -f "${roots}"; then
				printf '%s\n' "${dir}"
			fi
		done < <(sort -u "${nested}" | comm -23 - "${shadowed}") >>"${untracked}"
		sort -u -o "${untracked}" "${untracked}"
	fi
	if [ -s "${untracked}" ]; then
		printf 'packages: %d untracked package(s) that git does not ignore, which a tracked package can import and no commit holds; add or remove each:\n' "$(wc -l <"${untracked}" | tr -d ' ')" >&2
		sed 's/^/  /' "${untracked}" >&2
		refused=yes
	fi
	if [ "${refused}" = yes ]; then
			exit 1
	fi

}

if [ "${check}" = no ] && [ -n "${YAMMM_PACKAGES_TRACKED:-}" ] && [ -s "${YAMMM_PACKAGES_TRACKED}" ]; then
	cp "${YAMMM_PACKAGES_TRACKED}" "${tracked}"
else
	refuse
	if [ "${check}" = no ] && [ -n "${YAMMM_PACKAGES_TRACKED:-}" ]; then
		cp "${tracked}" "${YAMMM_PACKAGES_TRACKED}"
	fi
fi

if [ "${check}" = yes ]; then
	exit 0
fi

go list "$@" ./... | tr -d '\r' >"${listed}"

awk -v module="${module}" -v excluded="${excluded}" -v built="${built}" '
	NR == FNR { tracked[$0] = 1; next }
	{
		rel = ($0 == module) ? "." : substr($0, length(module) + 2)
		print rel > built
		if (rel in tracked) print; else print > excluded
	}' "${tracked}" "${listed}" | sort -u >"${suite}"

if [ -s "${excluded}" ]; then
	printf 'packages: leaving out %d package(s) that git ignores:\n' "$(wc -l <"${excluded}" | tr -d ' ')" >&2
	sed 's/^/  /' "${excluded}" >&2
fi
missing=$(sort -u "${built}" | comm -23 "${tracked}" -)
if [ -n "${missing}" ]; then
	printf 'packages: this build (%s/%s%s) reads no package from %d tracked director(ies):\n' \
		"$(go env GOOS | tr -d '\r')" "$(go env GOARCH | tr -d '\r')" "${*:+ $*}" "$(printf '%s\n' "${missing}" | wc -l | tr -d ' ')" >&2
	printf '%s\n' "${missing}" | sed 's/^/  /' >&2
	if [ -n "${unbuilt}" ]; then
		printf '%s\n' "${missing}" >>"${unbuilt}"
	fi
fi
if [ ! -s "${suite}" ]; then
	printf 'packages: no package holds a tracked Go file\n' >&2
	exit 1
fi
cat "${suite}"
