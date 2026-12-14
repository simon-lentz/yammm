package instance

import (
	"errors"
	"testing"

	"github.com/simon-lentz/yammm/schema"
)

// panickingConstraint panics in place of a nil dereference, whose recovery can end the process on Windows
// (golang/go#81238).
type panickingConstraint struct{ schema.Constraint }

func (panickingConstraint) Kind() schema.ConstraintKind { panic("no kind") }

// A loaded schema holds no constraint that makes the checker panic, so one is handed to the recovery directly.
func TestCheckValueRecovering_RecoversAPanicIntoAnInternalError(t *testing.T) {
	t.Parallel()
	for name, run := range map[string]func() error{
		"check":  func() error { return checkValueRecovering([]any{"x"}, panickingConstraint{}) },
		"coerce": func() error { _, err := coerceValueRecovering([]any{"x"}, panickingConstraint{}); return err },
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
