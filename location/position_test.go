package location_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/location"
)

func TestPosition_IsValid(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name string
		pos  location.Position
		want bool
	}{
		{"the zero value", location.Position{}, false},
		{"an offset with no line", location.Position{Offset: 12}, false},
		{"a column with no line", location.Position{Column: 3}, false},
		{"a negative line", location.Position{Line: -1, Column: 1}, false},
		{"the first byte", location.Position{Line: 1, Column: 1, Offset: 0}, true},
		{"a later position", location.Position{Line: 10, Column: 5, Offset: 42}, true},
		{"a line with no column", location.Position{Line: 2}, true},
	} {
		assert.Equal(t, tt.want, tt.pos.IsValid(), tt.name)
	}
}

func TestPosition_String(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name string
		pos  location.Position
		want string
	}{
		{"the zero value", location.Position{}, "<unknown>"},
		{"an offset with no line", location.Position{Offset: 7}, "<unknown>"},
		{"the first byte", location.Position{Line: 1, Column: 1}, "1:1"},
		{"a later position", location.Position{Line: 10, Column: 5, Offset: 42}, "10:5"},
	} {
		assert.Equal(t, tt.want, tt.pos.String(), tt.name)
	}
}
