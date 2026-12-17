package immutable

import (
	"iter"
	"maps"
	"slices"
	"sync"
)

// Properties holds a string-keyed map immutably, such as an instance's or an edge's properties. Its iterators
// visit the names in sorted order.
type Properties struct {
	entries map[string]Value

	// view is shared by every copy, and is nil exactly when entries is.
	view *propertiesView
}

// propertiesView sorts one entry set's names once, at the first sorted read.
type propertiesView struct {
	sortOnce   sync.Once
	sortedKeys []string
}

// newProperties takes ownership of entries.
func newProperties(entries map[string]Value) Properties {
	return Properties{entries: entries, view: &propertiesView{}}
}

func (p Properties) sorted() []string {
	if p.view == nil {
		return nil
	}
	p.view.sortOnce.Do(func() {
		p.view.sortedKeys = slices.Sorted(maps.Keys(p.entries))
	})
	return p.view.sortedKeys
}

// WrapProperties returns props held immutably, each value wrapped as [Wrap] does. A nil map gives the zero
// Properties.
func WrapProperties(props map[string]any) Properties {
	if props == nil {
		return Properties{}
	}
	entries := make(map[string]Value, len(props))
	for k, v := range props {
		entries[k] = Value{val: wrapValue(v)}
	}
	return newProperties(entries)
}

// Get returns the value of the property name, matched exactly, or false when there is none.
func (p Properties) Get(name string) (Value, bool) {
	v, ok := p.entries[name]
	return v, ok
}

func (p Properties) Len() int {
	return len(p.entries)
}

// Keys returns an iterator over the property names in sorted order.
func (p Properties) Keys() iter.Seq[string] {
	// One closure and no other statement keeps Keys inlinable, so a range over it allocates nothing.
	return func(yield func(string) bool) {
		for _, k := range p.sorted() {
			if !yield(k) {
				return
			}
		}
	}
}

// All returns an iterator over the name-value pairs in sorted name order.
func (p Properties) All() iter.Seq2[string, Value] {
	// Inlinable, as Keys is.
	return func(yield func(string, Value) bool) {
		for _, k := range p.sorted() {
			if !yield(k, p.entries[k]) {
				return
			}
		}
	}
}

// Clone returns the properties as a new map[string]any, each value as [Value.Clone] returns it. The zero
// Properties clones to nil, and any other Properties to a non-nil map.
func (p Properties) Clone() map[string]any {
	if p.entries == nil {
		return nil
	}

	result := make(map[string]any, len(p.entries))
	for k, v := range p.entries {
		result[k] = cloneValue(v)
	}
	return result
}
