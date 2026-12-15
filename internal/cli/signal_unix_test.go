//go:build unix

package cli

import (
	"syscall"
	"testing"
)

// It signals its own process, so it runs alone.
func TestTrapSignals_CancelsWithTheSignal(t *testing.T) {
	ctx, stop := trapSignals(t.Context())
	defer stop()
	if err := syscall.Kill(syscall.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	<-ctx.Done()
	if sig, ok := CaughtSignal(ctx); !ok || sig != syscall.SIGTERM {
		t.Errorf("CaughtSignal = %v, %t, want SIGTERM", sig, ok)
	}
}
