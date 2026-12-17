package cli

import (
	"context"
	"errors"
	"os"
	"runtime"
	"strings"
	"syscall"
	"testing"
)

// signalSelf sends sig to this process. It skips on Windows, where a process cannot signal itself.
func signalSelf(t *testing.T, sig os.Signal) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("Windows delivers no signal a process sends itself")
	}
	p, err := os.FindProcess(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Signal(sig); err != nil {
		t.Fatal(err)
	}
}

// It signals its own process, so it runs alone.
func TestNotifySignals_ASignalCancelsTheRunAndIsReturned(t *testing.T) {
	ctx, release := notifySignals(t.Context())
	signalSelf(t, syscall.SIGTERM)
	<-ctx.Done()
	err := release()
	if err == nil || err.Error() != "terminated signal received" {
		t.Fatalf("release() = %v, want the SIGTERM's cause", err)
	}
	if cause := context.Cause(ctx); cause == nil || cause.Error() != err.Error() {
		t.Errorf("the run's cause = %v, want %v", cause, err)
	}
}

func TestNotifySignals_ReleaseWithoutASignalReturnsNil(t *testing.T) {
	t.Parallel()
	ctx, release := notifySignals(t.Context())
	if err := release(); err != nil {
		t.Errorf("release() = %v, want nil", err)
	}
	if ctx.Err() == nil {
		t.Error("release left the run's context live")
	}
}

// causeList is an error type == cannot compare.
type causeList []string

func (c causeList) Error() string { return strings.Join(c, ", ") }

func TestNotifySignals_ACancelledParentIsNoSignal(t *testing.T) {
	t.Parallel()
	parent, cancel := context.WithCancelCause(t.Context())
	ctx, release := notifySignals(parent)
	cancel(causeList{"parent"})
	<-ctx.Done()
	if err := release(); err != nil {
		t.Errorf("release() = %v, want nil: no signal came", err)
	}
	if cause, ok := errors.AsType[causeList](context.Cause(ctx)); !ok || len(cause) != 1 || cause[0] != "parent" {
		t.Errorf("the run's cause = %v, want the parent's", context.Cause(ctx))
	}
}
