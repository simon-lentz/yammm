package neo4j

import (
	"errors"
	"fmt"
)

// unrepresentableError matches [ErrUnrepresentable] under its own message.
type unrepresentableError struct{ msg string }

func (e *unrepresentableError) Error() string { return e.msg }
func (e *unrepresentableError) Unwrap() error { return ErrUnrepresentable }

func unrepresentable(format string, a ...any) error {
	return &unrepresentableError{msg: fmt.Sprintf(format, a...)}
}

// markedError wraps an error and [ErrUnrepresentable] under the error's own message. The pair is an array, so
// a walk allocates nothing.
type markedError struct {
	errs [2]error
}

func (e *markedError) Error() string   { return e.errs[0].Error() }
func (e *markedError) Unwrap() []error { return e.errs[:] }

// markUnrepresentable returns err marked with [ErrUnrepresentable], or err itself when it is nil or already
// marked.
func markUnrepresentable(err error) error {
	if err == nil || errors.Is(err, ErrUnrepresentable) {
		return err
	}
	return &markedError{errs: [2]error{err, ErrUnrepresentable}}
}
