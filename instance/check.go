package instance

import (
	"errors"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/value"
	"github.com/simon-lentz/yammm/schema"
)

// storedValue returns val in the form an instance stores it under c, or the refusal of [value.Check]. A panic
// becomes an [internalError].
func storedValue(val any, c schema.Constraint) (stored any, err error) {
	defer func() {
		if r := recover(); r != nil {
			stored, err = nil, recovered("constraint checking", r)
		}
	}()
	if err := value.Check(val, c); err != nil {
		return nil, err //nolint:wrapcheck // checkIssue reads the checker's own error
	}
	return value.Coerce(val, c) //nolint:wrapcheck // checkIssue reads the checker's own error
}

// checkIssue is the issue of a [storedValue] refusal: a recovered panic is a Fatal E_INTERNAL, and any other
// is E_CONSTRAINT_FAIL or E_TYPE_MISMATCH led by message.
func checkIssue(err error, message string) *diag.IssueBuilder {
	if internalErr, ok := errors.AsType[*internalError](err); ok {
		return internalErr.issue()
	}
	code := diag.E_TYPE_MISMATCH
	if checkErr, ok := errors.AsType[*value.CheckError](err); ok && checkErr.Kind == value.KindConstraintFail {
		code = diag.E_CONSTRAINT_FAIL
	}
	return diag.NewIssue(diag.Error, code, message+": "+err.Error())
}
