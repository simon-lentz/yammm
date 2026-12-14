package instance

import (
	"errors"
	"fmt"
	"runtime/debug"
)

// internalErrorKind names the pass that panicked. The zero value names none.
type internalErrorKind int

const (
	// kindInvariantPanic indicates a panic during invariant evaluation.
	kindInvariantPanic internalErrorKind = iota + 1
	// kindConstraintPanic indicates a panic during constraint checking.
	kindConstraintPanic
)

// String returns a human-readable name for the error kind.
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

// internalError is a panic recovered inside the validator, which each check
// site reports as a Fatal E_INTERNAL.
type internalError struct {
	Kind  internalErrorKind
	Cause error
	Stack string // Stack trace from panic recovery, empty otherwise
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

// wrapPanicValue wraps a recovered panic value, which is not nil, with a stack
// trace.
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
