package instance

import (
	"github.com/simon-lentz/yammm/internal/value"
	"github.com/simon-lentz/yammm/schema"
)

// checkValueRecovering runs value.Check and returns a panic as an internalError of kindConstraintPanic.
func checkValueRecovering(val any, c schema.Constraint) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = wrapPanicValue(r, kindConstraintPanic)
		}
	}()
	//nolint:wrapcheck // the checker's error is the contract; callers classify CheckError vs internalError
	return value.Check(val, c)
}

// coerceValueRecovering runs value.Coerce under [checkValueRecovering]'s recovery rule.
func coerceValueRecovering(val any, c schema.Constraint) (result any, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = wrapPanicValue(r, kindConstraintPanic)
		}
	}()
	//nolint:wrapcheck // the checker's error is the contract; callers classify CheckError vs internalError
	return value.Coerce(val, c)
}
