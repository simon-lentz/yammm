#!/usr/bin/env bash
# linter.sh — set `linter` to a build of the module's pinned golangci-lint. SOURCE it after scripts/toolchain.sh,
# from the repository root.
#
# YAMMM_GOLANGCI_LINT names a build to take. With none, the linter is built into a directory of this run's own,
# which the EXIT trap removes: another run may still be writing the one `go tool -n` names, and Linux refuses to
# execute such a file.
#
# GOEXPERIMENT is cleared for the build, since it would change the linter itself. The run stops with exit 2 when
# the go env file sets one, when go cannot build the linter, and when the named path holds no executable.
#
# Usage: . scripts/linter.sh

if [ -n "${YAMMM_GOLANGCI_LINT:-}" ]; then
	linter=${YAMMM_GOLANGCI_LINT}
else
	experiment=$(GOEXPERIMENT='' go env GOEXPERIMENT | tr -d '\r')
	if [ -n "${experiment}" ]; then
		printf 'linter: the go env file sets GOEXPERIMENT=%s, which would reach the linter'"'"'s build; run go env -u GOEXPERIMENT\n' "${experiment}" >&2
		exit 2
	fi
	linter_dir=$(mktemp -d)
	trap 'rm -rf "${linter_dir}"' EXIT
	linter="${linter_dir}/golangci-lint$(GOOS="$(go env GOHOSTOS | tr -d '\r')" go env GOEXE | tr -d '\r')"
	if ! GOEXPERIMENT='' GOOS="$(go env GOHOSTOS | tr -d '\r')" GOARCH="$(go env GOHOSTARCH | tr -d '\r')" \
		go build -o "${linter}" github.com/golangci/golangci-lint/v2/cmd/golangci-lint; then
		printf 'linter: go cannot build the pinned golangci-lint\n' >&2
		exit 2
	fi
fi
if [ ! -f "${linter}" ] || [ ! -x "${linter}" ]; then
	printf 'linter: %s holds no linter this run can execute\n' "${linter}" >&2
	exit 2
fi
