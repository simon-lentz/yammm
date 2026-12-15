//go:build !unix

package cli

import "os"

// Raise does nothing off Unix, where a process cannot end by a signal it re-raises: a run a signal stopped
// exits 3.
func Raise(os.Signal) {}
