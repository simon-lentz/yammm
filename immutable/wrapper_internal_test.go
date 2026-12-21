package immutable

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// wrapperSink keeps the compiler from dropping a conversion an allocation test measures.
var wrapperSink wrapper

func TestAsWrapper_AllocatesNothing(t *testing.T) {
	nilSlice := WrapSlice(nil)
	for name, v := range map[string]any{
		"literal nil":                         nil,
		"a nil Go map":                        map[string]any(nil),
		"a nil Go slice":                      []any(nil),
		"a pointer to a nil Slice":            &nilSlice,
		"a nil pointer to a Properties":       (*Properties)(nil),
		"a Value that holds nothing":          Wrap(nil),
		"a Value that holds a nil Slice":      Wrap([]any(nil)),
		"a struct embedding a nil Slice":      struct{ Slice }{},
		"a struct embedding a nil Properties": struct{ Properties }{},
		"a struct embedding a nil Key":        struct{ Key }{},
		"a Slice":                             WrapSlice([]any{"a"}),
		"a Properties":                        WrapProperties(map[string]any{"a": "b"}),
		"a Key":                               WrapKey([]any{"a"}),
	} {
		assert.Zero(t, testing.AllocsPerRun(10, func() { wrapperSink, _ = asWrapper(v) }), name)
	}
}
