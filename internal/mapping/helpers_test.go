package mapping_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/schema"
)

func load(t *testing.T, src string) schema.Schema {
	t.Helper()
	s, err := schema.LoadString(t.Context(), src, "mapping.yammm")
	require.NoError(t, err)
	return s
}
