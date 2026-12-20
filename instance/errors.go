package instance

import (
	"errors"
	"fmt"
	"runtime/debug"

	"github.com/simon-lentz/yammm/diag"
)

var (
	// E_INSTANCE_TYPE_NOT_FOUND indicates a type referenced in instance data cannot be found.
	E_INSTANCE_TYPE_NOT_FOUND = diag.NewCode("E_INSTANCE_TYPE_NOT_FOUND")

	// E_ABSTRACT_TYPE indicates an attempt to instantiate an abstract type, an empty batch under its name
	// included.
	E_ABSTRACT_TYPE = diag.NewCode("E_ABSTRACT_TYPE")

	// E_PART_TYPE_DIRECT indicates an attempt to directly instantiate a part type, an empty batch under its
	// name included.
	E_PART_TYPE_DIRECT = diag.NewCode("E_PART_TYPE_DIRECT")

	E_TYPE_MISMATCH = diag.NewCode("E_TYPE_MISMATCH")

	E_MISSING_REQUIRED = diag.NewCode("E_MISSING_REQUIRED")

	E_UNKNOWN_FIELD = diag.NewCode("E_UNKNOWN_FIELD")

	E_CONSTRAINT_FAIL = diag.NewCode("E_CONSTRAINT_FAIL")

	E_INVARIANT_FAIL = diag.NewCode("E_INVARIANT_FAIL")

	E_EVAL_ERROR = diag.NewCode("E_EVAL_ERROR")

	// E_MISSING_FK_TARGET indicates an edge object that holds none of its target's `_target_` foreign-key
	// fields.
	E_MISSING_FK_TARGET = diag.NewCode("E_MISSING_FK_TARGET")

	E_PARTIAL_COMPOSITE_FK = diag.NewCode("E_PARTIAL_COMPOSITE_FK")

	E_UNKNOWN_EDGE_FIELD = diag.NewCode("E_UNKNOWN_EDGE_FIELD")

	// E_EDGE_SHAPE_MISMATCH indicates an edge's or a composition's value has a shape its relation does not
	// take.
	E_EDGE_SHAPE_MISMATCH = diag.NewCode("E_EDGE_SHAPE_MISMATCH")

	E_UNRESOLVED_REQUIRED_COMPOSITION = diag.NewCode("E_UNRESOLVED_REQUIRED_COMPOSITION")

	// E_COMPOSITION_DEPTH_EXCEEDED indicates composed nesting deeper than [MaxComposedDepth].
	E_COMPOSITION_DEPTH_EXCEEDED = diag.NewCode("E_COMPOSITION_DEPTH_EXCEEDED")

	// E_DUPLICATE_COMPOSED_PK indicates two children of one (many) composition that share a primary key, or a
	// (one) composition given several children.
	E_DUPLICATE_COMPOSED_PK = diag.NewCode("E_DUPLICATE_COMPOSED_PK")

	// E_DUPLICATE_EDGE indicates a (many) association that names one target twice for one source. A .ys document
	// that repeats a target draws E_SNAPSHOT_MALFORMED instead.
	E_DUPLICATE_EDGE = diag.NewCode("E_DUPLICATE_EDGE")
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
