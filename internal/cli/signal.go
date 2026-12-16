package cli

import (
	"context"
	"os"
	"os/signal"
	"syscall"
)

// notifySignals returns a copy of parent that the first SIGTERM, or SIGINT unless the process ignores it,
// cancels, and release, which releases the signals and returns that signal's cause, or nil when none came. The
// first signal releases them too, so a second takes its default action.
func notifySignals(parent context.Context) (ctx context.Context, release func() error) {
	// The runtime keeps an inherited ignore of SIGHUP and SIGINT alone, so SIGTERM is never ignored here.
	sigs := []os.Signal{syscall.SIGTERM}
	if !signal.Ignored(os.Interrupt) {
		sigs = append(sigs, os.Interrupt)
	}
	ctx, cancel := context.WithCancelCause(parent)
	// Only a signal or stop can end notified, so a cause other than stop's context.Canceled is a signal's.
	notified, stop := signal.NotifyContext(context.Background(), sigs...)
	context.AfterFunc(notified, func() {
		stop()
		cancel(context.Cause(notified))
	})
	return ctx, func() error {
		stop()
		cancel(nil)
		if cause := context.Cause(notified); cause != context.Canceled { //nolint:errorlint // a signal's cause also matches context.Canceled under errors.Is
			return cause
		}
		return nil
	}
}
