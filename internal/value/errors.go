package value

import "fmt"

// CheckErrorKind tells a type error from a constraint violation.
type CheckErrorKind uint8

const (
	// KindTypeMismatch is a value of the wrong Go type.
	KindTypeMismatch CheckErrorKind = iota
	// KindConstraintFail is a value of the right type that breaks the constraint.
	KindConstraintFail
)

// CheckError is a value's refusal, with the kind that selects its diagnostic code.
type CheckError struct {
	Kind CheckErrorKind
	Msg  string
}

func (e *CheckError) Error() string { return e.Msg }

// UnorderedError reports a pair of values the total order does not rank. Inside a list, Left and Right are
// the pair of elements.
type UnorderedError struct {
	Left, Right any
}

func (e *UnorderedError) Error() string {
	return fmt.Sprintf("value: unsupported type comparison between %T and %T", e.Left, e.Right)
}
