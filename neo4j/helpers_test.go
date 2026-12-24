package neo4j_test

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/neo4j/neo4j-go-driver/v6/neo4j/dbtype"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/internal/moduleroot"
	"github.com/simon-lentz/yammm/internal/schematest"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/schema"
)

// loadFixture loads testdata/name.yammm.
func loadFixture(t *testing.T, name string) schema.Schema {
	t.Helper()
	yammmtest.RequireNoModuleRoot(t, moduleroot.Find)
	s, err := schema.Load(t.Context(), filepath.Join("testdata", name+".yammm"))
	require.NoError(t, err)
	return s
}

// typeID returns the identity of a type s declares.
func typeID(t *testing.T, s schema.Schema, name string) schema.TypeID {
	t.Helper()
	ty, ok := s.Type(name)
	require.True(t, ok, name)
	return ty.ID()
}

func loadString(t *testing.T, src string) schema.Schema {
	t.Helper()
	s, err := schema.LoadString(t.Context(), src, "source.yammm")
	require.NoError(t, err)
	return s
}

// object is one JSON object, or one statement's parameters.
type object = map[string]any

type node struct {
	typeName string
	props    object
}

// snapshotOf returns the graph of nodes, each validated.
func snapshotOf(t *testing.T, s schema.Schema, nodes ...node) graph.Snapshot {
	t.Helper()
	g := graph.New(s)
	for _, n := range nodes {
		require.NoError(t, g.Add(t.Context(), schematest.Valid(t, s, n.typeName, n.props)))
	}
	return g.Snapshot()
}

func rows(rows ...object) object {
	return object{"rows": rows}
}

// instant is the time.Time the driver sends as text's instant at its offset.
func instant(text string) time.Time {
	t := yammmtest.Must(time.Parse(time.RFC3339, text))
	_, offset := t.Zone()
	return t.In(time.FixedZone("Offset", offset))
}

func date(text string) dbtype.Date {
	return dbtype.Date(yammmtest.Must(time.Parse(time.DateOnly, text)))
}

// sent compares driver values as the driver writes them: a time.Time with its offset and its location's name.
var sent = cmp.Options{
	cmpopts.EquateComparable(schema.TypeID{}),
	cmp.Comparer(sameInstant),
	cmp.Comparer(func(a, b dbtype.Date) bool { return sameInstant(time.Time(a), time.Time(b)) }),
}

func sameInstant(a, b time.Time) bool {
	aName, aOffset := a.Zone()
	bName, bOffset := b.Zone()
	return a.Equal(b) && aName == bName && aOffset == bOffset && a.Location().String() == b.Location().String()
}
