package value_test

import (
	"errors"
	"testing"

	"github.com/simon-lentz/yammm/internal/schematest"
	"github.com/simon-lentz/yammm/internal/value"
)

// A Go array at a list or vector position is refused, as every value that is
// no non-nil slice is, and the refusal says a slice is wanted: check and
// coerce give one message.
func TestCheckCoerce_AnArrayIsRefusedAsNoSlice(t *testing.T) {
	t.Parallel()
	for _, row := range []struct {
		constraint string
		val        any
		want       string
	}{
		{"Vector[3]", [3]float64{1, 2, 3}, "expected a slice for vector, got [3]float64"},
		{"List<Integer>", [2]int64{1, 2}, "expected a slice for list, got [2]int64"},
		{"List<Integer>", "12", "expected a slice for list, got string"},
	} {
		c := schematest.Constraint(t, row.constraint)
		err := value.Check(row.val, c)
		ce, ok := errors.AsType[*value.CheckError](err)
		if !ok || ce.Kind != value.KindTypeMismatch || ce.Msg != row.want {
			t.Errorf("Check(%T, %s) = %v, want a type mismatch %q", row.val, row.constraint, err, row.want)
		}
		if row.constraint == "Vector[3]" {
			continue
		}
		if _, err := value.Coerce(row.val, c); err == nil || err.Error() != row.want {
			t.Errorf("Coerce(%T, %s) = %v, want %q", row.val, row.constraint, err, row.want)
		}
	}
}
