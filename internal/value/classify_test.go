package value_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/internal/value"
)

func TestClassify(t *testing.T) {
	t.Parallel()
	for name, r := range readings() {
		kind, norm := value.Classify(r.v)
		assert.Equal(t, r.kind, kind, name)
		sameValue(t, r.norm, norm, name)
	}
}

func TestKind_String(t *testing.T) {
	t.Parallel()
	for kind, want := range map[value.Kind]string{
		value.UnspecifiedKind: "UnspecifiedKind",
		value.StringKind:      "StringKind",
		value.IntKind:         "IntKind",
		value.FloatKind:       "FloatKind",
		value.BoolKind:        "BoolKind",
		99:                    "UnknownKind",
	} {
		assert.Equal(t, want, kind.String())
	}
}
