//go:build !unix || aix || solaris

package cli

// platformTargetCases returns no case: the host or its syscall package has no Mkfifo.
func platformTargetCases() []writeTargetCase { return nil }
