package mapping_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/internal/mapping"
)

func TestTypes_ALoopThatBreaksEndsTheWalk(t *testing.T) {
	t.Parallel()
	s := load(t, "schema \"s\"\n\ntype A { id String primary }\n\ntype B { id String primary }\n")
	visited := 0
	for range mapping.Types(s) {
		visited++
		break
	}
	for range (mapping.Labels{}).LabeledTypes(s) {
		visited++
		break
	}
	assert.Equal(t, 2, visited, "one type for each walk")
}

// A type's own associations come first, then its inherited ones, then its compositions, and a relation an
// abstract parent declares comes once, however many types inherit it.
func TestRelationships_FollowTheWalk(t *testing.T) {
	t.Parallel()
	s := load(t, `schema "s"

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
`)
	type row struct {
		typ    string
		owners []string
	}
	var got []row
	for _, rel := range mapping.Relationships(s) {
		r := row{typ: rel.Type}
		for _, relation := range rel.Relations {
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
