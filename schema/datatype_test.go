package schema_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDataType_AnswersWhatItsSourceStates(t *testing.T) {
	t.Parallel()
	s := loadModel(t)
	code, ok := s.DataType("Code")
	require.True(t, ok)
	assert.False(t, code.IsZero())
	assert.Equal(t, "Code", code.Name())
	assert.Equal(t, "A short code.", code.Documentation())
	assert.Equal(t, constraintOf(t, "String[1, 8]"), code.Constraint())
	assert.Equal(t, "type Code = String[1, 8]", modelText(t, s, code.Span()))

	money, ok := modelParts(t, s).Schema().DataType("Money")
	require.True(t, ok)
	assert.Empty(t, money.Documentation())
}
