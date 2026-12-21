package immutable_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/immutable"
)

func TestWrap_RefusesACyclicValue(t *testing.T) {
	t.Parallel()
	rows := map[string]func(){
		"Wrap":           func() { immutable.Wrap(selfReferencingMap()) },
		"WrapProperties": func() { immutable.WrapProperties(selfReferencingMap()) },
		"WrapSlice":      func() { immutable.WrapSlice([]any{selfReferencingMap()}) },
		"WrapKey":        func() { immutable.WrapKey([]any{selfReferencingMap()}) },
		"a cyclic slice": func() { immutable.Wrap(selfReferencingSlice()) },
		"a cyclic map with an int key": func() {
			m := map[int]any{}
			m[1] = m
			immutable.Wrap(m)
		},
		"a cyclic slice under a map with an int key": func() {
			immutable.WrapProperties(map[string]any{"a": map[int]any{1: selfReferencingSlice()}})
		},
	}
	for name, call := range rows {
		assert.PanicsWithValue(t, "immutable: cycle detected: a value refers to itself", call, name)
	}
}

func selfReferencingMap() map[string]any {
	m := map[string]any{"ok": 1}
	m["self"] = m
	return m
}

func selfReferencingSlice() []any {
	s := make([]any, 1)
	s[0] = s
	return s
}
