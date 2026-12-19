package instance_test

import (
	"maps"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/instance"
)

func TestValidInstance_HoldsWhatWasValidated(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "keys")
	raw := rowAt(object{"region": "eu", "opened": "2024-01-05", "owner": "8f14e45f-ceea-467a-9575-1c2b5b5c3b7a", "label": "l"}, 2)
	inst, issues := outcomeRaw(t, instance.NewValidator(s), "Account", raw)
	require.Empty(t, issues)

	typ, _ := s.Type("Account")
	assert.True(t, inst.Type() == typ) //nolint:testifylint // one handle of the validator's load
	assert.Equal(t, "Account", inst.TypeName())
	assert.Equal(t, `["eu","2024-01-05","8f14e45f-ceea-467a-9575-1c2b5b5c3b7a"]`, inst.PrimaryKey().String())
	assert.Equal(t, raw.Provenance, inst.Provenance())
	assert.Equal(t, raw.Properties, inst.Properties().Clone())
	label, ok := inst.Property("label")
	assert.True(t, ok)
	assert.Equal(t, "l", label.Any())
	_, ok = inst.Property("Label")
	assert.False(t, ok)
}

func TestValidInstance_AnEdgeHoldsItsTargets(t *testing.T) {
	t.Parallel()
	inst, issues := outcome(t, instance.NewValidator(loadSchema(t, "people")), "Person", with(person, object{
		"clients":  []any{},
		"site":     object{"_target_region": "r", "_target_number": "1"},
		"employer": with(to("c"), object{"role": "r", "grade": 3}),
	}))
	require.Empty(t, issues)

	edges := maps.Collect(inst.Edges())
	assert.Equal(t, []string{"CLIENTS", "EMPLOYER", "LEAD", "PARTNERS", "SITE"}, slices.Sorted(maps.Keys(edges)))
	for declared, field := range map[string]string{"CLIENTS": "clients", "EMPLOYER": "employer", "SITE": "site"} {
		for _, name := range []string{declared, field} {
			edge, ok := inst.Edge(name)
			assert.True(t, ok, name)
			assert.Equal(t, edges[declared], edge, name)
		}
	}
	for _, absent := range []string{"BACKUP", "backup", "Employer", "ghost"} {
		edge, ok := inst.Edge(absent)
		assert.False(t, ok, absent)
		assert.True(t, edge.IsZero(), absent)
	}

	assert.False(t, edges["CLIENTS"].IsZero())
	assert.True(t, edges["CLIENTS"].IsEmpty())
	assert.Empty(t, slices.Collect(edges["CLIENTS"].Targets()))

	assert.False(t, edges["EMPLOYER"].IsEmpty())
	employer := slices.Collect(edges["EMPLOYER"].Targets())
	require.Len(t, employer, 1)
	assert.Equal(t, `["c"]`, employer[0].TargetKey().String())
	assert.True(t, employer[0].HasProperties())
	assert.Equal(t, object{"role": "r", "grade": int64(3)}, employer[0].Properties().Clone())
	grade, ok := employer[0].Property("grade")
	assert.True(t, ok)
	assert.Equal(t, int64(3), grade.Any())
	_, ok = employer[0].Property("note")
	assert.False(t, ok)

	site := slices.Collect(edges["SITE"].Targets())
	require.Len(t, site, 1)
	assert.Equal(t, `["r","1"]`, site[0].TargetKey().String())
	assert.False(t, site[0].HasProperties())
	assert.Zero(t, site[0].Properties().Len())
}

func TestValidInstance_ComposedYieldsTheChildrenInOrder(t *testing.T) {
	t.Parallel()
	inst, issues := outcome(t, instance.NewValidator(loadSchema(t, "documents")), "Doc", object{"id": "d", "lines": []any{line("2"), line("1")}})
	require.Empty(t, issues)
	for _, name := range []string{"LINES", "lines"} {
		assert.Equal(t, []string{`Line["2"]`, `Line["1"]`}, childrenOf(inst, name))
		for child := range inst.Composed(name) {
			assert.Equal(t, `["2"]`, child.PrimaryKey().String())
			break // a range may stop early
		}
	}
	for _, name := range []string{"CELLS", "NEXT", "ghost"} {
		assert.Empty(t, childrenOf(inst, name), name)
	}
}

// A writer looks up and ranges each relation of every record.
func TestValidInstance_ALookupOfARelationAllocatesNothing(t *testing.T) {
	v := instance.NewValidator(loadSchema(t, "documents"))
	inst, issues := outcome(t, v, "Doc", object{"id": "d", "next": []any{to("a")}, "lines": []any{line("1")}})
	require.Empty(t, issues)
	for _, name := range []string{"NEXT", "next", "LINES", "lines", "ghost"} {
		assert.Zero(t, testing.AllocsPerRun(10, func() { _, _ = inst.Edge(name) }), "Edge(%q)", name)
		assert.Zero(t, testing.AllocsPerRun(10, func() {
			for child := range inst.Composed(name) {
				_ = child
			}
		}), "a range over Composed(%q)", name)
	}
}

func TestValidRecords_TheZeroHandlesHoldNothing(t *testing.T) {
	t.Parallel()
	var inst instance.ValidInstance
	assert.True(t, inst.IsZero())
	assert.Empty(t, inst.TypeName())
	assert.True(t, inst.Type().IsZero())
	assert.Zero(t, inst.PrimaryKey())
	assert.Zero(t, inst.Properties())
	assert.True(t, inst.Provenance().IsZero())
	_, ok := inst.Property("x")
	assert.False(t, ok)
	edge, ok := inst.Edge("X")
	assert.False(t, ok)
	assert.Empty(t, maps.Collect(inst.Edges()))
	assert.Empty(t, childrenOf(inst, "X"))

	assert.True(t, edge.IsZero())
	assert.True(t, edge.IsEmpty())
	assert.Empty(t, slices.Collect(edge.Targets()))
}
