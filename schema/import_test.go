package schema_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestImport_AnswersWhatItsSourceStates(t *testing.T) {
	t.Parallel()
	s := loadModel(t)
	imp := modelParts(t, s)
	assert.False(t, imp.IsZero())
	assert.Equal(t, "./parts", imp.Path())
	assert.Equal(t, "parts", imp.Alias())
	assert.Equal(t, "parts", imp.Schema().Name())
	assert.Equal(t, imp.Schema().SourceID(), imp.ResolvedSourceID())
	assert.NotEqual(t, s.SourceID(), imp.ResolvedSourceID())
	assert.Equal(t, `import "./parts" as parts`, modelText(t, s, imp.Span()))
}
