package neo4j_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/neo4j"
)

func TestErrors_NameThePackage(t *testing.T) {
	t.Parallel()
	require.EqualError(t, neo4j.ErrUnsupportedListElem, "neo4j: unsupported list element type")
	require.EqualError(t, neo4j.ErrUnrepresentable, "neo4j: the value cannot be stored as held")
	require.EqualError(t, neo4j.ErrZeroSnapshot, "neo4j: zero snapshot")
}
