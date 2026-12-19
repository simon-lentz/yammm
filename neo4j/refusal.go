package neo4j

import "errors"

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
