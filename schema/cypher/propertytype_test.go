package cypher_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/schema/cypher"
)

func TestPropertyType(t *testing.T) {
	t.Parallel()
	s := loadString(t, `schema "s"

type Name = String
type Embedding = Vector[768]

type T {
	id String primary
	uuid UUID
	kind Enum["a", "b"]
	code Pattern["^[A-Z]+$"]
	name Name
	count Integer
	ratio Float
	done Boolean
	at Timestamp
	on Date
	embedding Vector[4]
	aliased Embedding
	widest Vector[4096]
	wide Vector[4097]
	names List<Name>
	days List<Date>
	nested List<List<String>>
	vectors List<Vector[4]>
}
`)
	ty, ok := s.Type("T")
	require.True(t, ok)
	for name, want := range map[string]string{
		"id": "STRING", "uuid": "STRING", "kind": "STRING", "code": "STRING", "name": "STRING",
		"count": "INTEGER", "ratio": "FLOAT", "done": "BOOLEAN", "at": "ZONED DATETIME", "on": "DATE",
		"embedding": "VECTOR<FLOAT NOT NULL>(4)", "aliased": "VECTOR<FLOAT NOT NULL>(768)", "widest": "VECTOR<FLOAT NOT NULL>(4096)",
		"names": "LIST<STRING NOT NULL>", "days": "LIST<DATE NOT NULL>",
	} {
		p, ok := ty.Property(name)
		require.True(t, ok, name)
		got, err := cypher.PropertyType(p.Constraint())
		require.NoError(t, err, name)
		assert.Equal(t, want, got, name)
	}
	for name, want := range map[string]string{
		"nested": "list element kind List", "vectors": "list element kind Vector", "wide": "vector dimension 4097 exceeds the 4096 that Neo4j stores",
	} {
		p, ok := ty.Property(name)
		require.True(t, ok, name)
		_, err := cypher.PropertyType(p.Constraint())
		require.EqualError(t, err, want, name)
	}
	assert.PanicsWithValue(t, "cypher.PropertyType: nil Constraint", func() { _, _ = cypher.PropertyType(nil) })
}
