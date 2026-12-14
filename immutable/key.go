package immutable

import (
	"encoding/json"
	"fmt"
	"iter"
	"slices"
)

// Key holds the components of a primary or foreign key immutably. It is not comparable, so a map keyed by it
// uses [Key.String].
type Key struct {
	components []Value

	// Empty only for the zero Key.
	str string
}

// WrapKey returns components held immutably as a key, each wrapped as [Wrap] does. It panics if encoding/json
// refuses what [Key.Clone] returns for a component: a channel, a function, a complex number, a cyclic value,
// a NaN or infinite float, or a time.Time outside years 0 to 9999. A nil slice gives the zero Key.
func WrapKey(components []any) Key {
	if components == nil {
		return Key{}
	}

	wrapped := make([]Value, len(components))
	for i, c := range components {
		wrapped[i] = Value{val: wrapValue(c)}
	}
	return Key{components: wrapped, str: computeKeyString(wrapped)}
}

// At returns the component at index i. It panics if i is out of range.
func (k Key) At(i int) Value {
	return k.components[i]
}

func (k Key) Len() int {
	return len(k.components)
}

func (k Key) Values() iter.Seq[Value] {
	return slices.Values(k.components)
}

// Clone returns the components as a new []any, each as [Value.Clone] returns it. The zero Key clones to nil,
// and any other Key to a non-nil slice.
func (k Key) Clone() []any {
	if k.components == nil {
		return nil
	}

	result := make([]any, len(k.components))
	for i, c := range k.components {
		result[i] = cloneValue(c)
	}
	return result
}

// String returns the key as a canonical JSON array, such as ["us",12345], computed at the wrap. The zero Key
// and an empty one both give "[]". For any other key it equals [graph.FormatKey] of [Key.Clone]'s components,
// unless data a component refers to changed after the wrap.
func (k Key) String() string {
	if k.str == "" {
		return "[]"
	}
	return k.str
}

// computeKeyString panics if a component cannot be marshaled as JSON.
func computeKeyString(wrapped []Value) string {
	if len(wrapped) == 0 {
		return "[]"
	}

	// Marshal what Clone returns, so String equals FormatKey(Clone()...) by construction.
	raw := make([]any, len(wrapped))
	for i, c := range wrapped {
		raw[i] = cloneValue(c)
	}

	data, err := json.Marshal(raw)
	if err != nil {
		panic(fmt.Sprintf("immutable: key component is not JSON-marshalable: %v", err))
	}
	return string(data)
}
