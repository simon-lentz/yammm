package schema_test

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

func TestSources_HoldsEachSourceTheLoadRead(t *testing.T) {
	t.Parallel()
	s := loadModel(t)
	parts := modelParts(t, s)
	sources := s.Sources()
	assert.False(t, sources.IsZero())
	assert.Equal(t, []location.SourceID{s.SourceID(), parts.ResolvedSourceID()}, sources.SourceIDs())
	for path, span := range map[string]location.Span{
		modelPath:                    s.Span(),
		"testdata/model/parts.yammm": parts.Schema().Span(),
	} {
		want, err := os.ReadFile(path)
		require.NoError(t, err)
		content, ok := sources.ContentBySource(span.Source)
		assert.True(t, ok)
		assert.Equal(t, want, content)
		content, ok = sources.Content(span)
		assert.True(t, ok)
		assert.Equal(t, want, content)
	}
}

func TestSources_AMissHoldsNothing(t *testing.T) {
	t.Parallel()
	for name, sources := range map[string]schema.Sources{"loaded": loadModel(t).Sources(), "zero": {}} {
		other := loadOK(t, "schema \"s\"\n")
		content, ok := sources.ContentBySource(other.SourceID())
		assert.False(t, ok, name)
		assert.Nil(t, content, name)
		content, ok = sources.Content(other.Span())
		assert.False(t, ok, name)
		assert.Nil(t, content, name)
	}
	assert.Nil(t, schema.Sources{}.SourceIDs())
}
