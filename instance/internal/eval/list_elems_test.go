package eval_test

import (
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/instance/internal/eval"
	"github.com/simon-lentz/yammm/internal/value"
)

// value.ListElems reads a slice or an immutable.Slice, and no Go array.
func TestArrayIsNotAList(t *testing.T) {
	t.Parallel()
	// A uuid.UUID is a [16]byte.
	var arr [4]int64

	if _, ok := value.ListElems(arr); ok {
		t.Fatal("ListElems accepted an array, so this file pins the wrong rule")
	}

	_, err := eval.NewEvaluator().Evaluate(t.Context(),
		makeBuiltinCall(lit(arr), "Len", nil, nil, nil), eval.EmptyScope())
	if err == nil {
		t.Fatal("Len answered on an array")
	}
	if !strings.Contains(err.Error(), "Len takes a string, a list or a map, and its receiver is") {
		t.Errorf("want the unsupported-type message; got %v", err)
	}
}

func TestListMessagesNameAList(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct{ name, builtin string }{
		{"a numeric receiver into a list builtin", "Sum"},
		{"a string receiver into a list builtin", "First"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := eval.NewEvaluator().Evaluate(t.Context(),
				makeBuiltinCall(lit(int64(42)), tc.builtin, nil, nil, nil), eval.EmptyScope())
			if err == nil {
				t.Fatalf("%s answered on a number", tc.builtin)
			}
			if strings.Contains(err.Error(), "slice or array") {
				t.Errorf("the message still names a shape the code refuses: %v", err)
			}
			if !strings.Contains(err.Error(), "takes a list, and its receiver is") {
				t.Errorf("want a message naming a list; got %v", err)
			}
		})
	}
}
