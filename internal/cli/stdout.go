package cli

import (
	"bytes"
	"context"
	"errors"
	"io"

	"github.com/simon-lentz/yammm/diagnostic"
)

// Stdout is the CLI's standard output. It keeps its first write error, and each later write returns that
// error without writing, as [bufio.Writer] does, so a run checks the stream once, after its last write.
type Stdout struct {
	w   io.Writer
	err error
	ctx context.Context //nolint:containedctx // the run's: a write still waiting when it ends fails
}

// NewStdout returns a Stdout that writes to w.
func NewStdout(w io.Writer) *Stdout { return &Stdout{w: w} }

func (s *Stdout) Write(p []byte) (int, error) {
	if s.err != nil {
		return 0, s.err
	}
	n, err := s.write(p)
	s.err = err
	return n, err
}

// write writes a copy of p, since a write the run's end stops goes on after Write returns.
func (s *Stdout) write(p []byte) (int, error) {
	if s.ctx == nil {
		return s.w.Write(p)
	}
	type written struct {
		n   int
		err error
	}
	held := bytes.Clone(p)
	w, stop := untilDone(s.ctx, func() written {
		n, err := s.w.Write(held)
		return written{n, err}
	})
	if stop != nil {
		return 0, stopped("write", "standard output", stop)
	}
	return w.n, w.err
}

// Err returns the first write error as a runtime failure that names standard output, or nil. A write the
// run's end stopped is its *[diagnostic.ResultError].
func (s *Stdout) Err() error {
	if _, ok := errors.AsType[*diagnostic.ResultError](s.err); ok || s.err == nil {
		return s.err
	}
	return Runtimef("write standard output: %w", bare(s.err))
}
