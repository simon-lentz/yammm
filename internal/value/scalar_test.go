package value_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/internal/raceskip"
	"github.com/simon-lentz/yammm/internal/value"
)

func TestAbsent(t *testing.T) {
	t.Parallel()
	for name, r := range readings() {
		assert.Equal(t, r.strata == value.NilStrata, value.Absent(r.v), name)
	}
}

func TestScalar(t *testing.T) {
	t.Parallel()
	for name, r := range readings() {
		got, ok := value.Scalar(r.v)
		assert.Equal(t, r.scalar, got, name)
		assert.Equal(t, r.scalar != nil || r.strata == value.NilStrata, ok, name)
	}
}

// Each property of each row is read through these, so none of them allocates.
func TestReaders_AllocateNothing(t *testing.T) {
	raceskip.Skip(t)
	s := "x"
	m := map[string]any{"a": int64(1), "b": "x", "c": 2.5}
	var (
		str, namedStr, i, namedI, f, u, b any = s, namedString("x"), int64(1000), namedInt(1000), 2.5, uint16(1000), true
		n, pointer                        any = json.Number("12"), &s
		slice, props                      any = immutable.WrapSlice([]any{"a", "b"}), immutable.WrapProperties(m)
		otherSlice, otherProps            any = immutable.WrapSlice([]any{"a", "b"}), immutable.WrapProperties(m)
	)
	for name, read := range map[string]func(){
		"Absent of an int64":           func() { _ = value.Absent(i) },
		"Absent of a uint16":           func() { _ = value.Absent(u) },
		"Absent of a float64":          func() { _ = value.Absent(f) },
		"Absent of a string":           func() { _ = value.Absent(str) },
		"Absent of a bool":             func() { _ = value.Absent(b) },
		"Absent of a pointer":          func() { _ = value.Absent(pointer) },
		"GetInt64 of an int64":         func() { _, _ = value.GetInt64(i) },
		"GetInt64 of a named int":      func() { _, _ = value.GetInt64(namedI) },
		"GetInt64 of a literal":        func() { _, _ = value.GetInt64(n) },
		"GetInt64 of a pointer":        func() { _, _ = value.GetInt64(pointer) },
		"GetFloat64 of a float64":      func() { _, _ = value.GetFloat64(f) },
		"GetFloat64 of a literal":      func() { _, _ = value.GetFloat64(n) },
		"Order of two named ints":      func() { _, _ = value.Order(namedI, namedI) },
		"Order of two bools":           func() { _, _ = value.Order(b, b) },
		"Order of a literal and float": func() { _, _ = value.Order(n, f) },
		"Order of two uint16s":         func() { _, _ = value.Order(u, u) },
		"Equal of two named strings":   func() { _ = value.Equal(namedStr, namedStr) },
		"Equal of two pointers":        func() { _ = value.Equal(pointer, pointer) },
		"Equal of two Properties":      func() { _ = value.Equal(props, otherProps) },
	} {
		assert.Zero(t, testing.AllocsPerRun(100, read), name)
	}
	assert.True(t, value.Equal(props, otherProps))
	assert.True(t, value.Equal(slice, otherSlice))
}
