package mapping

import (
	"slices"
	"testing"
)

// A loop that breaks out of Types or LabeledTypes ends the walk: neither calls
// its loop body again.
func TestTypes_ALoopThatBreaksEndsTheWalk(t *testing.T) {
	t.Parallel()
	s := loadInline(t, "schema \"s\"\n\ntype A { id String primary }\n\ntype B { id String primary }\n")
	visited := 0
	for range Types(s) {
		visited++
		break
	}
	for range (Labels{}).LabeledTypes(s) {
		visited++
		break
	}
	if visited != 2 {
		t.Errorf("visited %d types, want one for each walk", visited)
	}
}

// Relationships reaches a type's own associations, then its inherited ones,
// then its compositions, and a relation an abstract parent declares once,
// however many types inherit it.
func TestRelationships_FollowTheWalk(t *testing.T) {
	t.Parallel()
	s := loadInline(t, `schema "s"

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
	for _, rel := range Relationships(s) {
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
	if !slices.EqualFunc(got, want, func(a, b row) bool { return a.typ == b.typ && slices.Equal(a.owners, b.owners) }) {
		t.Errorf("Relationships = %v, want %v", got, want)
	}
}
