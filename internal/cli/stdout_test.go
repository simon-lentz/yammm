package cli

import (
	"bytes"
	"errors"
	"testing"
)

func TestStdout_KeepsTheFirstWriteError(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	ok := NewStdout(&buf)
	if _, err := ok.Write([]byte("x")); err != nil || ok.Err() != nil || buf.String() != "x" {
		t.Fatalf("a good write: err %v, Err %v, wrote %q", err, ok.Err(), buf.String())
	}

	first := errors.New("first")
	w := &switchingWriter{errs: []error{first, nil}}
	s := NewStdout(w)
	if _, err := s.Write([]byte("a")); !errors.Is(err, first) {
		t.Errorf("first write = %v, want %v", err, first)
	}
	if _, err := s.Write([]byte("b")); !errors.Is(err, first) || w.calls != 1 {
		t.Errorf("a write after a failure = %v after %d calls, want the first error and no call", err, w.calls)
	}
	err := s.Err()
	if code, _ := ExitCode(err); code != ExitRuntime || !errors.Is(err, first) {
		t.Errorf("Err() = %v (exit %d), want exit %d and the first error", err, code, ExitRuntime)
	}
}

type switchingWriter struct {
	errs  []error
	calls int
}

func (w *switchingWriter) Write(p []byte) (int, error) {
	err := w.errs[w.calls]
	w.calls++
	if err != nil {
		return 0, err
	}
	return len(p), nil
}
