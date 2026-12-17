package gogen_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/schema/gogen"
)

func TestMarshal_PanicsOnAZeroSchema(t *testing.T) {
	t.Parallel()
	assert.PanicsWithValue(t, "gogen.Marshal: zero Schema", func() { _, _ = gogen.Marshal(schema.Schema{}) })
}
