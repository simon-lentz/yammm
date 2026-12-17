package schema

import (
	"github.com/simon-lentz/yammm/location"
)

// DataType is a named constraint alias, which a property declaration references by name.
type DataType struct{ *dataTypeState }

// IsZero reports whether the handle names no record.
func (d DataType) IsZero() bool { return d.dataTypeState == nil }

type dataTypeState struct {
	name       string
	constraint Constraint
	span       location.Span
	doc        string
	sealed     bool
}

func newDataType(name string, constraint Constraint, span location.Span, doc string) DataType {
	return DataType{&dataTypeState{
		name:       name,
		constraint: constraint,
		span:       span,
		doc:        doc,
	}}
}

func (d DataType) Name() string {
	return d.name
}

func (d DataType) Constraint() Constraint {
	return d.constraint
}

func (d DataType) setConstraint(c Constraint) {
	if d.sealed {
		panic("datatype: cannot mutate sealed datatype")
	}
	d.constraint = c
}

func (d DataType) Span() location.Span {
	return d.span
}

func (d DataType) Documentation() string {
	return d.doc
}

func (d DataType) seal() {
	if d.sealed {
		panic("datatype: sealed twice")
	}
	d.sealed = true
}
