package schema_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

func TestNewDataType(t *testing.T) {
	constraint := schema.TestNewStringConstraint()
	span := location.Span{
		Source: yammmtest.Must(location.NewSourceID("test://datatype")),
		Start:  location.Position{Line: 1, Column: 1, Offset: 0},
		End:    location.Position{Line: 1, Column: 10, Offset: 10},
	}
	doc := "Email address type"

	dt := schema.TestNewDataType("Email", constraint, span, doc)

	assert.False(t, dt.IsZero())
	assert.Equal(t, "Email", dt.Name())
	assert.Equal(t, constraint, dt.Constraint())
	assert.Equal(t, span, dt.Span())
	assert.Equal(t, doc, dt.Documentation())
}

func TestDataType_Name(t *testing.T) {
	dt := schema.TestNewDataType("PhoneNumber", nil, location.Span{}, "")

	assert.Equal(t, "PhoneNumber", dt.Name())
}

func TestDataType_Constraint(t *testing.T) {
	tests := []struct {
		name       string
		constraint schema.Constraint
	}{
		{"with string constraint", schema.TestNewStringConstraint()},
		{"with integer constraint", schema.TestNewIntegerConstraint()},
		{"with nil constraint", nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dt := schema.TestNewDataType("Test", tt.constraint, location.Span{}, "")
			assert.Equal(t, tt.constraint, dt.Constraint())
		})
	}
}

func TestDataType_Span(t *testing.T) {
	span := location.Span{
		Source: yammmtest.Must(location.NewSourceID("test://span")),
		Start:  location.Position{Line: 5, Column: 1, Offset: 40},
		End:    location.Position{Line: 5, Column: 20, Offset: 60},
	}

	dt := schema.TestNewDataType("Money", nil, span, "")

	result := dt.Span()
	assert.Equal(t, span.Source, result.Source)
	assert.Equal(t, 5, result.Start.Line)
	assert.Equal(t, 40, result.Start.Offset)
}

func TestDataType_Documentation(t *testing.T) {
	tests := []struct {
		name string
		doc  string
	}{
		{"with documentation", "A currency amount with precision"},
		{"empty documentation", ""},
		{"multiline documentation", "Line 1\nLine 2\nLine 3"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dt := schema.TestNewDataType("Test", nil, location.Span{}, tt.doc)
			assert.Equal(t, tt.doc, dt.Documentation())
		})
	}
}
