package instance

import (
	"errors"
	"fmt"
	"runtime/debug"

	"github.com/simon-lentz/yammm/diag"
)

// internalError is a panic recovered inside the validator.
type internalError struct {
	message string
	stack   string
}

// recovered returns the [internalError] of the panic value r. It reads the stack, so the deferred function
// that recovered r calls it.
func recovered(pass string, r any) *internalError {
	return &internalError{message: fmt.Sprintf("%s panic: %v", pass, r), stack: string(debug.Stack())}
}

// isInternal reports whether err is a recovered panic, which stops the instance or the edge target that drew it.
func isInternal(err error) bool {
	_, ok := errors.AsType[*internalError](err)
	return ok
}

func (e *internalError) Error() string { return e.message }

func (e *internalError) issue() *diag.IssueBuilder {
	return diag.NewIssue(diag.Fatal, diag.E_INTERNAL, e.message).WithDetail(diag.DetailKeyStackTrace, e.stack)
}
