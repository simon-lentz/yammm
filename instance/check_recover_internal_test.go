package instance

import (
	"errors"
	"testing"

	"github.com/simon-lentz/yammm/schema"
)

// A loaded schema holds no constraint that makes the checker panic, so a List with no element is handed to
// the recovery directly.
func TestCheckValueRecovering_RecoversAPanicIntoAnInternalError(t *testing.T) {
	t.Parallel()
	for name, run := range map[string]func() error{
		"check":  func() error { return checkValueRecovering([]any{"x"}, schema.ListConstraint{}) },
		"coerce": func() error { _, err := coerceValueRecovering([]any{"x"}, schema.ListConstraint{}); return err },
	} {
		err := run()
		internal, ok := errors.AsType[*internalError](err)
		if !ok {
			t.Errorf("%s: error is %T, want *internalError", name, err)
			continue
		}
		if internal.Kind != kindConstraintPanic {
			t.Errorf("%s: kind = %v, want kindConstraintPanic", name, internal.Kind)
		}
	}
}
