package instance

import (
	"errors"
	"testing"

	"github.com/simon-lentz/yammm/schema"
)

// TestCheckValueRecovering_RecoversAPanicIntoAnInternalError pins the recovery
// the validator runs the checker under. A loaded schema holds no constraint
// that makes the checker panic; the lever is a List with no element handed to
// the recovery directly, whose element check dereferences it.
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
