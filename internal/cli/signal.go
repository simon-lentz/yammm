package cli

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"
)

// signalGrace is how long a run may outlive the signal that cancelled it. A blocking read can ignore its
// context, so the process then ends by the signal.
const signalGrace = 5 * time.Second

// signalError is the cause of a run that a trapped signal stopped.
type signalError struct{ signal os.Signal }

func (e *signalError) Error() string { return e.signal.String() + " signal received" }

// trapSignals returns a copy of parent that an interrupt or termination signal the process does not ignore
// cancels, with a [*signalError] cause, and stop, which releases the trap. A second signal, or [signalGrace]
// after the first, ends the process by the signal.
func trapSignals(parent context.Context) (ctx context.Context, stop func()) {
	ctx, cancel := context.WithCancelCause(parent)
	var trapped []os.Signal
	for _, sig := range []os.Signal{os.Interrupt, syscall.SIGTERM} {
		if !signal.Ignored(sig) {
			trapped = append(trapped, sig)
		}
	}
	if len(trapped) == 0 {
		return ctx, func() { cancel(nil) }
	}
	// One slot per trapped signal. A signal that repeats before the runtime delivers it arrives once.
	ch := make(chan os.Signal, 2)
	signal.Notify(ch, trapped...)
	done, released := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(released)
		defer signal.Stop(ch)
		var sig os.Signal
		select {
		case sig = <-ch:
		case <-done:
			return
		}
		cancel(&signalError{signal: sig})
		grace := time.NewTimer(signalGrace)
		defer grace.Stop()
		select {
		case sig = <-ch:
		case <-grace.C:
		case <-done:
			return
		}
		Raise(sig)
		os.Exit(ExitRuntime)
	}()
	var once sync.Once
	return ctx, func() {
		once.Do(func() {
			close(done)
			<-released
			cancel(nil)
		})
	}
}

// CaughtSignal returns the signal that stopped the command ctx belongs to.
func CaughtSignal(ctx context.Context) (os.Signal, bool) {
	if e, ok := errors.AsType[*signalError](context.Cause(ctx)); ok {
		return e.signal, true
	}
	return nil, false
}

// signalFailure returns the runtime failure of a run that a trapped signal stopped, or nil.
func signalFailure(ctx context.Context) error {
	if e, ok := errors.AsType[*signalError](context.Cause(ctx)); ok {
		return Runtime(e)
	}
	return nil
}
