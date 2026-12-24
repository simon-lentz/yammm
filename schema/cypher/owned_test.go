package cypher_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/schema/cypher"
)

// The emitters and the ownership set read one walk, so a plan never drops an object another call emits. The
// separator is one schema index_test allows, as it would refuse "_".
func TestOwnership_HoldsEveryEmittedLabelAndType(t *testing.T) {
	t.Parallel()
	for _, fixture := range []string{"indexes", "relationships", "imports/main"} {
		for _, c := range []cypher.Config{{}, {LabelPrefix: "app_", LabelSeparator: "Z"}} {
			s := loadFixture(t, fixture)
			owned := c.Ownership(s)
			for _, idx := range indexesOf(t, c, s) {
				got, _ := owned.Lookup("NODE", []string{idx.Label})
				assert.Equal(t, idx.Label, got, "%s: an index on an unowned label", fixture)
				assert.True(t, strings.HasPrefix(idx.Label, c.LabelPrefix+"index_test"+c.LabelSeparator), idx.Label)
			}
			elements, _ := graphTypeOf(t, c, s)
			assert.NotEmpty(t, elements)
			for _, e := range elements {
				got, _ := owned.Lookup(e.EntityType, []string{e.LabelOrType})
				assert.Equal(t, e.LabelOrType, got, "%s: a %s element on an unowned name", fixture, e.EntityType)
			}
			for _, con := range constraintsOf(t, c, s) {
				got, _ := owned.Lookup("NODE", []string{con.Label})
				assert.Equal(t, con.Label, got, "%s: a constraint on an unowned label", fixture)
			}
		}
	}
}

// A relationship type is owned when a non-abstract type of the closure writes it, an inherited relation and a
// composition with no property included. It is owned apart from the labels, whatever either spells.
func TestOwnership_Lookup(t *testing.T) {
	t.Parallel()
	owned := cypher.Config{}.Ownership(loadString(t, `schema "R"

abstract type Base {
	id String primary
	--> T (_:one) EL
}

type EL {
	id String primary
	--> R__EL (_:one) EL
}

type Whole extends Base {
	*-> PARTS (_:many) Piece
}

part type Piece { name String primary }
`))
	for _, tc := range []struct {
		entity string
		names  []string
		want   string
	}{
		{"NODE", []string{"R__Whole"}, "R__Whole"},
		{"node", []string{"R__Piece"}, "R__Piece"},
		{"Node", []string{"R__EL"}, "R__EL"},
		{"RELATIONSHIP", []string{"T"}, "T"},
		{"relationship", []string{"PARTS"}, "PARTS"},
		{"Relationship", []string{"R__EL"}, "R__EL"},
		{"NODE", []string{"unowned", "R__Whole", "R__EL"}, "R__Whole"},
		{"NODE", []string{"R__EL", "R__Whole"}, "R__EL"},
		{"NODE", []string{"T", "PARTS"}, ""},
		{"RELATIONSHIP", []string{"R__Whole"}, ""},
		{"NODE", []string{"R__Base", "other__Whole"}, ""},
		{"NODE", nil, ""},
		{"", []string{"T", "R__EL"}, ""},
		{"EDGE", []string{"T", "R__EL"}, ""},
	} {
		got, ok := owned.Lookup(tc.entity, tc.names)
		assert.Equal(t, tc.want, got, "Lookup(%q, %q)", tc.entity, tc.names)
		assert.Equal(t, tc.want != "", ok, "Lookup(%q, %q)", tc.entity, tc.names)
	}
}

// A database may still hold objects on such a label from an earlier configuration, and they are the schema's
// to report.
func TestOwnership_HoldsALabelTheEmittersRefuse(t *testing.T) {
	t.Parallel()
	_, ok := cypher.Config{LabelSeparator: "-"}.Ownership(loadFixture(t, "indexes")).Lookup("NODE", []string{"index_test-Document"})
	assert.True(t, ok)
}

func TestOwnership_NilAndZeroOwnNothing(t *testing.T) {
	t.Parallel()
	for _, owned := range []*cypher.Ownership{nil, {}} {
		for _, entity := range []string{"NODE", "RELATIONSHIP"} {
			_, ok := owned.Lookup(entity, []string{"a", ""})
			assert.False(t, ok)
		}
	}
}
