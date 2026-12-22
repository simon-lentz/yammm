package cli

import (
	"context"
	"io/fs"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/internal/diagnosticbuild"
)

// untilDone returns op's value, or ctx's cause when ctx ends first, leaving op to end with the process. op
// runs on its own goroutine: a pipe, a FIFO or a terminal can hold it until another process acts, and no
// deadline reaches such a file on every host.
func untilDone[T any](ctx context.Context, op func() T) (T, error) {
	var zero T
	if ctx.Err() != nil {
		return zero, context.Cause(ctx)
	}
	done := make(chan T, 1)
	go func() { done <- op() }()
	select {
	case v := <-done:
		return v, nil
	case <-ctx.Done():
		return zero, context.Cause(ctx)
	}
}

// stopped returns the failure of an op on the file name that the run's end stopped, with cause: one
// E_CONTEXT_CANCELLED issue, as a cancelled parse or validation reports.
func stopped(op, name string, cause error) error {
	failure := &fs.PathError{Op: op, Path: name, Err: cause}
	c := diagnostic.NewCollector(diagnostic.NoLimit)
	c.Collect(diagnosticbuild.Cancelled(failure, failure.Error()).Build())
	return c.Err()
}
