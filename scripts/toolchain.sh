#!/usr/bin/env bash
# toolchain.sh — hold a run to the toolchain that go.mod's `go` directive names, so a local run and CI read one
# standard library. SOURCE it from the repository root.
#
# It sets GOTOOLCHAIN when the caller chose none, and stops the run when the version in effect is another. It turns
# off a go.work, whose modules would replace the ones go.mod names.
#
# Usage: source scripts/toolchain.sh

modfile=go.mod
if [ ! -f "${modfile}" ]; then
	echo "toolchain: no go.mod in $(pwd)" >&2
	exit 2
fi

# A CRLF checkout leaves a CR on the directive.
want=$(awk '$1 == "go" { sub(/\r$/, "", $2); print $2; exit }' "${modfile}")
if [ -z "${want}" ]; then
	echo "toolchain: ${modfile} names no go directive" >&2
	exit 2
fi

if [ -z "${GOTOOLCHAIN:-}" ]; then
	export GOTOOLCHAIN="go${want}"
fi

export GOWORK=off

have=$(go env GOVERSION)
if [ "${have}" != "go${want}" ]; then
	echo "toolchain: ${modfile} pins go${want} and this run is ${have}" >&2
	echo "toolchain: GOTOOLCHAIN=${GOTOOLCHAIN:-<unset>}; unset it to take the pinned toolchain" >&2
	exit 2
fi
