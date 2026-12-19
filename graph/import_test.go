package graph_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/internal/schematest"
	"github.com/simon-lentz/yammm/snapshot"
	"github.com/simon-lentz/yammm/snapshot/snapshottest"
)

func TestNewFromSnapshot_AZeroSnapshotPanics(t *testing.T) {
	t.Parallel()
	assert.PanicsWithValue(t, "graph.NewFromSnapshot: zero Snapshot", func() { graph.NewFromSnapshot(graph.Snapshot{}) })
}

func TestNewFromSnapshot_InstallsTheRecordsAsTheyStand(t *testing.T) {
	t.Parallel()
	s, g := issuesGraph(t)
	built := g.Snapshot()
	seeded := graph.NewFromSnapshot(built)
	snapshottest.DiffSnapshots(t, built, seeded.Snapshot())
	inst, ok := seeded.Snapshot().InstanceByKey(mustTypeID(t, s, "Issue"), `["i1"]`)
	require.True(t, ok)
	assert.Equal(t, 2, inst.ComposedCount("NOTES"))
	assert.ErrorIs(t, seeded.Check(t.Context()), diag.E_UNRESOLVED_REQUIRED)
}

func TestNewFromSnapshot_KeepsTheAddressAddStored(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "runs")
	g := graph.New(s)
	addValid(t, g, s, "Run", object{"at": rawInstant})
	assert.Equal(t, []string{`Run["` + canonInstant + `"]`}, instancesOf(graph.NewFromSnapshot(g.Snapshot()).Snapshot()))
}

// The seed's snapshot does not change.
func TestNewFromSnapshot_AnAddMeetsWhatTheSeedHolds(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "people")
	source := graph.New(s)
	addValid(t, source, s, "Company", object{"id": "c1"})
	addValid(t, source, s, "Person", object{"id": "alice", "employer": to("late")})
	seed := source.Snapshot()
	unresolved := []string{`Person["alice"] EMPLOYER Company["late"] target_missing required`}
	require.Equal(t, unresolved, unresolvedOf(seed))

	g := graph.NewFromSnapshot(seed)
	require.ErrorIs(t, g.Check(t.Context()), diag.E_UNRESOLVED_REQUIRED)
	addValid(t, g, s, "Person", object{"id": "bob", "employer": to("c1")})
	addValid(t, g, s, "Company", object{"id": "late"})
	require.ErrorIs(t, g.Add(t.Context(), schematest.Valid(t, s, "Company", object{"id": "c1"})), diag.E_DUPLICATE_PK)
	require.NoError(t, g.Check(t.Context()), "a duplicate is no Check finding")

	snap := g.Snapshot()
	assert.Equal(t, []string{`Company["c1"]`, `Company["late"]`, `Person["alice"]`, `Person["bob"]`}, instancesOf(snap))
	assert.Equal(t, []string{`Person["alice"] EMPLOYER Company["late"]`, `Person["bob"] EMPLOYER Company["c1"]`}, edgesOf(snap))
	assert.Empty(t, unresolvedOf(snap))
	assert.Equal(t, []string{`Company["c1"] of Company["c1"]`}, duplicatesOf(snap))

	assert.Equal(t, []string{`Company["c1"]`, `Person["alice"]`}, instancesOf(seed))
	assert.Empty(t, edgesOf(seed))
	assert.Equal(t, unresolved, unresolvedOf(seed))
	assert.Empty(t, duplicatesOf(seed))
}

// The resumed graph's snapshot writes in turn.
func TestNewFromSnapshot_ALoadedSnapshotSeedsAResume(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "people")
	first := graph.New(s)
	addValid(t, first, s, "Company", object{"id": "acme"})
	addValid(t, first, s, "Person", object{"id": "alice", "employer": to("acme")})
	data, err := snapshot.Marshal(t.Context(), first.Snapshot())
	require.NoError(t, err)
	loaded, err := snapshot.Unmarshal(t.Context(), data, s)
	require.NoError(t, err)

	g := graph.NewFromSnapshot(loaded)
	addValid(t, g, s, "Person", object{"id": "bob", "employer": to("acme")})
	require.NoError(t, g.Check(t.Context()))
	snap := g.Snapshot()
	assert.Equal(t, []string{`Person["alice"] EMPLOYER Company["acme"]`, `Person["bob"] EMPLOYER Company["acme"]`}, edgesOf(snap))
	snapshottest.AssertRoundTrip(t, snap)
}
