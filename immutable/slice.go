package immutable

import (
	"iter"
	"slices"
)

// Slice holds a list immutably, such as a List or Vector value.
type Slice struct {
	elements []Value
}

// WrapSlice returns s held immutably, each element wrapped as [Wrap] does. A nil slice gives the zero Slice.
func WrapSlice(s []any) Slice {
	if s == nil {
		return Slice{}
	}
	elements := make([]Value, len(s))
	for i, v := range s {
		elements[i] = Value{val: wrapValue(v)}
	}
	return Slice{elements: elements}
}

// At returns the element at index i. It panics if i is out of range.
func (s Slice) At(i int) Value {
	return s.elements[i]
}

func (s Slice) Len() int {
	return len(s.elements)
}

func (s Slice) Values() iter.Seq[Value] {
	return slices.Values(s.elements)
}

// Clone returns the elements as a new []any, each as [Value.Clone] returns it. The zero Slice clones to nil.
func (s Slice) Clone() []any {
	if s.elements == nil {
		return nil
	}

	result := make([]any, len(s.elements))
	for i, v := range s.elements {
		result[i] = cloneValue(v)
	}
	return result
}
