package cli

import "io"

// Stdout is the CLI's standard output. It keeps its first write error, and each later write returns that
// error without writing, as [bufio.Writer] does, so a run checks the stream once, after its last write.
type Stdout struct {
	w   io.Writer
	err error
}

// NewStdout returns a Stdout that writes to w.
func NewStdout(w io.Writer) *Stdout { return &Stdout{w: w} }

func (s *Stdout) Write(p []byte) (int, error) {
	if s.err != nil {
		return 0, s.err
	}
	n, err := s.w.Write(p)
	s.err = err
	return n, err
}

// Err returns the first write error as a runtime failure that names standard output, or nil.
func (s *Stdout) Err() error {
	if s.err == nil {
		return nil
	}
	return Runtimef("write standard output: %w", bare(s.err))
}
