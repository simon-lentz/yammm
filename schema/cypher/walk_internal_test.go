package cypher

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/schema"
)

// A type's own associations come first, then its inherited ones, then its compositions, and a relation an
// abstract parent declares comes once, however many types inherit it.
func TestRelationships_FollowTheWalk(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadString(t.Context(), `schema "s"

type P { id String primary }

part type Piece { name String primary }

abstract type Base {
	id String primary
	--> SHARED (_:many) P
}

type T1 extends Base {
	--> R1 (_:many) P
	*-> R2 (_:many) Piece
}

type T2 extends Base {
	--> R2 (_:many) P
}
`, "source.yammm")
	require.NoError(t, err)
	type row struct {
		typ    string
		owners []string
	}
	var got []row
	for _, rel := range relationships(s) {
		r := row{typ: rel.name}
		for _, relation := range rel.relations {
			r.owners = append(r.owners, relation.OwnerID().Name())
		}
		got = append(got, r)
	}
	want := []row{
		{"R1", []string{"T1"}},
		{"SHARED", []string{"Base"}},
		{"R2", []string{"T1", "T2"}},
	}
	assert.Equal(t, want, got)
}
