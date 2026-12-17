#!/usr/bin/env bash
# vulncheck.sh — fail when the module's code reaches a symbol with a known vulnerability. govulncheck reads one
# GOOS per run, so each system the Makefile ships is checked, with cgo off as it ships.
#
# The advisories come from vuln.go.dev, so a red run can name a commit that changed nothing.
#
# Usage: scripts/vulncheck.sh
set -euo pipefail

cd "$(git rev-parse --show-toplevel)"

. scripts/toolchain.sh

tool_dir=$(mktemp -d)
trap 'rm -rf "${tool_dir}"' EXIT
host_os="$(go env GOHOSTOS | tr -d '\r')"
host_arch="$(go env GOHOSTARCH | tr -d '\r')"
if ! GOOS="${host_os}" GOARCH="${host_arch}" go build -o "${tool_dir}/" golang.org/x/vuln/cmd/govulncheck; then
	printf 'vulncheck: go cannot build the pinned govulncheck\n' >&2
	exit 2
fi

targets=(linux/amd64 darwin/arm64 windows/amd64)
failed=()
for target in "${targets[@]}"; do
	printf '==> %s\n' "${target}"
	GOOS="${target%%/*}" GOARCH="${target##*/}" CGO_ENABLED=0 "${tool_dir}/govulncheck" ./... || failed+=("${target}")
done

if [ "${#failed[@]}" -gt 0 ]; then
	printf 'vulncheck: FAILED for %s (of %s)\n' "${failed[*]}" "${targets[*]}" >&2
	exit 1
fi
printf 'vulncheck: clean for %s\n' "${targets[*]}"
