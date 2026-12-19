package instance_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/instance/path"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
)

func TestProvenance_TheZeroHandleAnswersAsTheRoot(t *testing.T) {
	var zero instance.Provenance
	assert.True(t, zero.IsZero())
	assert.Empty(t, zero.SourceName())
	assert.Equal(t, path.Root, zero.Path())
	assert.Zero(t, zero.Span())
}

// The path is kept verbatim, and the empty path is not the root.
func TestProvenance_KeepsWhatItWasGiven(t *testing.T) {
	span := location.Span{
		Source: yammmtest.Must(location.NewSourceID("test://data.json")),
		Start:  location.Position{Line: 7, Column: 2, Offset: 40},
		End:    location.Position{Line: 7, Column: 9, Offset: 47},
	}
	for _, p := range []path.Path{path.Root.Key("Item").Index(5), `$["Item"]`, "$.Item[special=format]", ""} {
		prov := instance.NewProvenance("data.json", p, span)
		assert.False(t, prov.IsZero())
		assert.Equal(t, "data.json", prov.SourceName())
		assert.Equal(t, p, prov.Path())
		assert.Equal(t, span, prov.Span())
	}
}
