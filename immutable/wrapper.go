package immutable

// wrapper is what each of this package's containers implements. A container is a struct, so a reflect kind
// cannot tell it apart.
type wrapper interface {
	cloneToAny() any
}

// asWrapper returns v as one of this package's containers.
func asWrapper(v any) (wrapper, bool) {
	// Asserted from v, so the answer allocates nothing. A pointer to a container and a struct that embeds one
	// also implement wrapper, so the type is checked.
	w, ok := v.(wrapper)
	if !ok {
		return nil, false
	}
	switch v.(type) {
	case Slice, Properties, Key:
		return w, true
	}
	return nil, false
}

// IsNilContainer reports whether v is a [Slice], a [Properties] or a [Key] that holds nil. An empty container
// is not nil, and a pointer to a container or a struct that embeds one is no container.
func IsNilContainer(v any) bool {
	switch w := v.(type) {
	case Slice:
		return w.elements == nil
	case Properties:
		return w.entries == nil
	case Key:
		return w.components == nil
	}
	return false
}

func (s Slice) cloneToAny() any { return s.Clone() }

func (p Properties) cloneToAny() any { return p.Clone() }

func (k Key) cloneToAny() any { return k.Clone() }
