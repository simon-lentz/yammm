package markdown_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/schema/markdown"
)

func TestMarshal_PanicsOnAZeroSchema(t *testing.T) {
	t.Parallel()
	assert.PanicsWithValue(t, "markdown.Marshal: zero Schema", func() { _, _ = markdown.Marshal(schema.Schema{}) })
}
