package schema

import (
	"github.com/simon-lentz/yammm/location"
)

// TypeRef is a syntactic reference to a type, preserving what the schema source wrote. Compare types by
// [TypeID].
type TypeRef struct {
	qualifier string // import alias, empty for a local type
	name      string
	span      location.Span
}

func newTypeRef(qualifier, name string, span location.Span) TypeRef {
	return TypeRef{qualifier: qualifier, name: name, span: span}
}

func localTypeRef(name string, span location.Span) TypeRef {
	return TypeRef{name: name, span: span}
}

// Qualifier returns the import alias, or "" for a local type.
func (r TypeRef) Qualifier() string {
	return r.qualifier
}

func (r TypeRef) Name() string {
	return r.name
}

func (r TypeRef) Span() location.Span {
	return r.span
}

func (r TypeRef) IsZero() bool {
	return r.qualifier == "" && r.name == "" && r.span.IsZero()
}

// String returns the name as written, such as "parts.Wheel" or "Wheel".
func (r TypeRef) String() string {
	if r.qualifier != "" {
		return r.qualifier + "." + r.name
	}
	return r.name
}

// DataTypeRef is a syntactic reference to a data type alias, preserving what the schema source wrote.
type DataTypeRef struct {
	qualifier string // import alias, empty for a local data type
	name      string
	span      location.Span
}

// Qualifier returns the import alias, or "" for a local data type.
func (r DataTypeRef) Qualifier() string {
	return r.qualifier
}

func (r DataTypeRef) Name() string {
	return r.name
}

func (r DataTypeRef) Span() location.Span {
	return r.span
}

func (r DataTypeRef) IsZero() bool {
	return r.qualifier == "" && r.name == "" && r.span.IsZero()
}

// String returns the name as written, such as "common.Money" or "Money".
func (r DataTypeRef) String() string {
	if r.qualifier != "" {
		return r.qualifier + "." + r.name
	}
	return r.name
}
