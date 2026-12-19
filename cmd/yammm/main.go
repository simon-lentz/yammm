// Package main provides the entry point for the yammm CLI.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/simon-lentz/yammm/internal/cli/root"
)

// version is set by ldflags. [resolveVersion] falls back to the build-info version for `go install
// pkg@tag` builds, which receive none.
var version = "dev"

func main() {
	// A write to a closed pipe on standard output or standard error would end the process. Ignored, the write
	// fails, and the run reports the failure.
	signal.Ignore(syscall.SIGPIPE)
	os.Exit(root.Run(context.Background(), resolveVersion(version), os.Args[1:], os.Stdout, os.Stderr))
}
