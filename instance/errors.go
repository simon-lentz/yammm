package instance

import (
	"errors"
	"fmt"
	"runtime/debug"
)

// internalErrorKind names the pass that panicked.
type internalErrorKind int

const (
	kindInvariantPanic internalErrorKind = iota + 1
	kindConstraintPanic
)

func (k internalErrorKind) String() string {
	switch k {
	case kindInvariantPanic:
		return "invariant evaluation panic"
	case kindConstraintPanic:
		return "constraint checking panic"
	default:
		return fmt.Sprintf("internalErrorKind(%d)", int(k))
	}
}

// internalError is a panic recovered inside the validator, reported as a Fatal E_INTERNAL.
type internalError struct {
	Kind  internalErrorKind
	Cause error
	Stack string
}

func (e *internalError) Error() string {
	kindStr := e.Kind.String()
	if e.Cause != nil {
		return kindStr + ": " + e.Cause.Error()
	}
	return kindStr
}

func (e *internalError) Unwrap() error {
	return e.Cause
}

func wrapPanicValue(r any, kind internalErrorKind) *internalError {
	var cause error
	switch v := r.(type) {
	case error:
		cause = v
	case string:
		cause = errors.New(v)
	default:
		cause = fmt.Errorf("panic: %v", v)
	}
	return &internalError{
		Kind:  kind,
		Cause: cause,
		Stack: string(debug.Stack()),
	}
}
