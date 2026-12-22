package graph_test

import (
	"fmt"
	"maps"
	"math/rand"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/graph/snapshot"
	"github.com/simon-lentz/yammm/graph/snapshot/snapshottest"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/diagnostictest"
	"github.com/simon-lentz/yammm/internal/schematest"
	"github.com/simon-lentz/yammm/schema"
)

// newsroom returns a graph over issues that holds Issuers a and b and Pages p1 and p2.
func newsroom(t *testing.T) (schema.Schema, *graph.Graph) {
	t.Helper()
	s := loadSchema(t, "issues")
	g := graph.New(s)
	addValid(t, g, s, "Issuer", object{"id": "a"}, object{"id": "b"})
	addValid(t, g, s, "Page", object{"id": "p1"}, object{"id": "p2"})
	return s, g
}

// issue is a valid Issue at id whose HOME and one LISTED_ON target are p1, unless fields says otherwise.
func issue(t *testing.T, s schema.Schema, id string, fields object) instance.ValidInstance {
	t.Helper()
	props := object{"id": id, "home": to("p1"), "listed_on": toAll("p1")}
	maps.Copy(props, fields)
	return schematest.Valid(t, s, "Issue", props)
}

func by(id, role string) object { return object{"_target_id": id, "role": role} }

func mustMerge(t *testing.T, g *graph.Graph, insts ...instance.ValidInstance) {
	t.Helper()
	for _, inst := range insts {
		merged, err := g.AddOrMerge(t.Context(), inst)
		require.NoError(t, err)
		require.True(t, merged, "%s was added", inst.PrimaryKey())
	}
}

func assertMergeRefused(t *testing.T, g *graph.Graph, inst instance.ValidInstance, code diagnostic.Code) {
	t.Helper()
	before := g.Snapshot()
	merged, err := g.AddOrMerge(t.Context(), inst)
	require.False(t, merged)
	require.ErrorIs(t, err, code)
	assert.Equal(t, edgesOf(before), edgesOf(g.Snapshot()), "a refused merge installs nothing")
	assert.Equal(t, unresolvedOf(before), unresolvedOf(g.Snapshot()), "a refused merge installs nothing")
}

func TestAddOrMerge_AddsAnInstanceTheGraphDoesNotHold(t *testing.T) {
	t.Parallel()
	s, g := newsroom(t)
	merged, err := g.AddOrMerge(t.Context(), issue(t, s, "i", object{"notes": []any{object{"id": "n"}}}))
	require.NoError(t, err)
	assert.False(t, merged)
	assert.Contains(t, instancesOf(g.Snapshot()), `Issue["i"]`)
}

// The held properties stand, and no duplicate is recorded.
func TestAddOrMerge_InstallsTheDuplicatesEdgesOnTheHeldRoot(t *testing.T) {
	t.Parallel()
	s, g := newsroom(t)
	mustAdd(t, g, issue(t, s, "i", object{"title": "held", "issued_by": []any{by("a", "lead")}}))
	mustMerge(t, g, issue(t, s, "i", object{"title": "other", "issued_by": []any{by("b", "co")}}))
	snap := g.Snapshot()
	assert.Equal(t, []string{
		`Issue["i"] HOME Page["p1"]`,
		`Issue["i"] ISSUED_BY Issuer["a"] map[role:lead]`,
		`Issue["i"] ISSUED_BY Issuer["b"] map[role:co]`,
		`Issue["i"] LISTED_ON Page["p1"]`,
	}, edgesOf(snap))
	held, ok := snap.InstanceByKey(mustTypeID(t, s, "Issue"), `["i"]`)
	require.True(t, ok)
	assert.Equal(t, object{"id": "i", "title": "held"}, held.Properties().Clone())
	assert.Empty(t, duplicatesOf(snap))
	assert.Equal(t, &graph.Attestation{Values: true, Associations: true}, snap.Attestation())
}

// The target is named by an edge or by an unresolved record, and the held edge's properties stand.
func TestAddOrMerge_ATargetAlreadyNamedAddsNothing(t *testing.T) {
	t.Parallel()
	s, g := newsroom(t)
	mustAdd(t, g, issue(t, s, "i", object{"lead": to("a"), "issued_by": []any{by("a", "lead"), by("late", "held")}}))
	mustMerge(t, g, issue(t, s, "i", object{"lead": to("a"), "issued_by": []any{by("a", "other"), by("late", "other"), to("b")}}))
	snap := g.Snapshot()
	assert.Equal(t, []string{
		`Issue["i"] HOME Page["p1"]`,
		`Issue["i"] ISSUED_BY Issuer["a"] map[role:lead]`,
		`Issue["i"] ISSUED_BY Issuer["b"]`,
		`Issue["i"] LEAD Issuer["a"]`,
		`Issue["i"] LISTED_ON Page["p1"]`,
	}, edgesOf(snap))
	assert.Equal(t, []string{`Issue["i"] ISSUED_BY Issuer["late"] target_missing map[role:held]`}, unresolvedOf(snap))
}

// An edge and a held forward reference each count as the (one) target, in a graph a snapshot seeded too. An
// "absent" record does not.
func TestAddOrMerge_RefusesASecondTargetOnAOneAssociation(t *testing.T) {
	t.Parallel()
	s, g := newsroom(t)
	mustAdd(
		t, g,
		issue(t, s, "edge", object{"lead": to("a")}),
		issue(t, s, "pending", object{"lead": to("late")}),
		issue(t, s, "none", nil),
		issue(t, s, "absent", object{"home": nil}),
	)
	seeded := graph.NewFromSnapshot(g.Snapshot())
	for _, g := range []*graph.Graph{g, seeded} {
		assertMergeRefused(t, g, issue(t, s, "edge", object{"lead": to("b"), "issued_by": toAll("a")}), graph.E_GRAPH_CARDINALITY)
		assertMergeRefused(t, g, issue(t, s, "pending", object{"lead": to("b")}), graph.E_GRAPH_CARDINALITY)
		mustMerge(
			t, g,
			issue(t, s, "edge", object{"lead": to("a"), "issued_by": toAll("b")}),
			issue(t, s, "pending", object{"lead": to("late")}),
			issue(t, s, "none", object{"lead": to("a")}),
			issue(t, s, "absent", object{"home": to("p2")}),
		)
		snap := g.Snapshot()
		assert.Equal(t, []string{
			`Issue["absent"] HOME Page["p2"]`,
			`Issue["absent"] LISTED_ON Page["p1"]`,
			`Issue["edge"] HOME Page["p1"]`,
			`Issue["edge"] ISSUED_BY Issuer["b"]`,
			`Issue["edge"] LEAD Issuer["a"]`,
			`Issue["edge"] LISTED_ON Page["p1"]`,
			`Issue["none"] HOME Page["p1"]`,
			`Issue["none"] LEAD Issuer["a"]`,
			`Issue["none"] LISTED_ON Page["p1"]`,
			`Issue["pending"] HOME Page["p1"]`,
			`Issue["pending"] LISTED_ON Page["p1"]`,
		}, edgesOf(snap))
		assert.Equal(t, []string{`Issue["pending"] LEAD Issuer["late"] target_missing`}, unresolvedOf(snap))
	}
}

// A collector that keeps one issue keeps the one that arrives first, so the order must not vary.
func TestAddOrMerge_RefusesEveryOneAssociationItWouldOverfill(t *testing.T) {
	t.Parallel()
	s, _ := newsroom(t)
	incoming := validAt(t, s, "Issue", rowAt(5), object{"id": "i", "home": to("p2"), "lead": to("b"), "listed_on": toAll("p1")})
	for range 50 {
		g := graph.New(s)
		mustAdd(t, g, validAt(t, s, "Issue", rowAt(2), object{"id": "i", "home": to("p1"), "lead": to("a"), "listed_on": toAll("p1")}))
		before := edgesOf(g.Snapshot())
		merged, err := g.AddOrMerge(t.Context(), incoming)
		require.False(t, merged)
		require.Equal(t, before, edgesOf(g.Snapshot()))
		refused := diagnostictest.Failures(t, err)
		require.Equal(t, 2, refused.Len(), "%v", err)
		for i, relation := range []string{"HOME", "LEAD"} {
			is := slices.Collect(refused.Issues())[i]
			require.Equal(t, graph.E_GRAPH_CARDINALITY, is.Code())
			assert.Equal(t, `association "`+relation+`" on type "Issue" is (one), and Issue[["i"]] already holds a target the duplicate does not name`, is.Message())
			assert.Equal(t, map[string]string{diagnostic.DetailKeyType: "Issue", diagnostic.DetailKeyPK: `["i"]`, diagnostic.DetailKeyRelation: relation}, detailsOf(t, is))
			assertPlacedAt(t, is, rowAt(5))
			assert.Equal(t, []diagnostic.RelatedInfo{{Span: rowAt(2).Span(), SourceName: "people.json", Path: "$.Person[2]", Message: "first declared here"}}, is.Related())
		}
		capped := diagnostic.NewCollector(1)
		capped.Merge(refused)
		assert.Equal(t, "HOME", detailsOf(t, slices.Collect(capped.Result().Issues())[0])[diagnostic.DetailKeyRelation])
	}
	unplaced := graph.New(s)
	mustAdd(t, unplaced, issue(t, s, "i", object{"lead": to("a")}))
	_, err := unplaced.AddOrMerge(t.Context(), issue(t, s, "i", object{"lead": to("b")}))
	assert.Empty(t, onlyIssue(t, err, graph.E_GRAPH_CARDINALITY).Related(), "a held root that states no place")
}

func TestAddOrMerge_CarriesAForwardReference(t *testing.T) {
	t.Parallel()
	s, g := newsroom(t)
	mustAdd(t, g, issue(t, s, "i", nil))
	mustMerge(t, g, issue(t, s, "i", object{"issued_by": []any{by("late", "r")}, "listed_on": toAll("gone")}))
	assert.Equal(t, []string{
		`Issue["i"] ISSUED_BY Issuer["late"] target_missing map[role:r]`,
		`Issue["i"] LISTED_ON Page["gone"] target_missing required`,
	}, unresolvedOf(g.Snapshot()))
	assert.False(t, g.Snapshot().Attestation().Associations)
	assert.Equal(t, "listed_on", detailsOf(t, onlyIssue(t, g.Check(t.Context()), graph.E_UNRESOLVED_REQUIRED))[diagnostic.DetailKeyJSONField])

	addValid(t, g, s, "Issuer", object{"id": "late"})
	addValid(t, g, s, "Page", object{"id": "gone"})
	assert.Equal(t, []string{
		`Issue["i"] HOME Page["p1"]`,
		`Issue["i"] ISSUED_BY Issuer["late"] map[role:r]`,
		`Issue["i"] LISTED_ON Page["gone"]`,
		`Issue["i"] LISTED_ON Page["p1"]`,
	}, edgesOf(g.Snapshot()))
	assert.Empty(t, unresolvedOf(g.Snapshot()))
	require.NoError(t, g.Check(t.Context()))
}

// A merge that names a target retires the "absent" or "empty" record of that association alone. One that
// names none files no record beside an edge.
func TestAddOrMerge_RetiresTheRecordOfAnAssociationItFills(t *testing.T) {
	t.Parallel()
	s, g := newsroom(t)
	mustAdd(
		t, g,
		issue(t, s, "absent home", object{"home": nil, "listed_on": nil}),
		issue(t, s, "absent pages", object{"home": nil, "listed_on": nil}),
		issue(t, s, "empty", object{"listed_on": []any{}}),
		issue(t, s, "held", nil),
	)
	require.Equal(t, []string{
		`Issue["absent home"] HOME Page absent required`,
		`Issue["absent home"] LISTED_ON Page absent required`,
		`Issue["absent pages"] HOME Page absent required`,
		`Issue["absent pages"] LISTED_ON Page absent required`,
		`Issue["empty"] LISTED_ON Page empty required`,
	}, unresolvedOf(g.Snapshot()))
	mustMerge(
		t, g,
		issue(t, s, "absent home", object{"home": nil}),
		issue(t, s, "absent pages", object{"listed_on": nil}),
		issue(t, s, "empty", object{"home": nil, "listed_on": toAll("p1", "p2", "gone")}),
		issue(t, s, "held", object{"listed_on": []any{}}),
		issue(t, s, "held", object{"home": nil}),
	)
	assert.Equal(t, []string{
		`Issue["absent home"] HOME Page absent required`,
		`Issue["absent pages"] LISTED_ON Page absent required`,
		`Issue["empty"] LISTED_ON Page["gone"] target_missing required`,
	}, unresolvedOf(g.Snapshot()))
	snapshottest.AssertRoundTrip(t, g.Snapshot())

	mustMerge(t, g, issue(t, s, "absent home", nil), issue(t, s, "absent pages", nil))
	addValid(t, g, s, "Page", object{"id": "gone"})
	assert.Empty(t, unresolvedOf(g.Snapshot()))
	assert.True(t, g.Snapshot().Attestation().Associations)
	require.NoError(t, g.Check(t.Context()))
	snapshottest.AssertRoundTrip(t, g.Snapshot())
}

func TestAddOrMerge_RefusesADuplicateThatComposesChildren(t *testing.T) {
	t.Parallel()
	s, g := newsroom(t)
	mustAdd(t, g, issue(t, s, "i", nil))
	assertMergeRefused(t, g, issue(t, s, "i", object{"issued_by": toAll("a"), "notes": []any{object{"id": "n"}}}), graph.E_DUPLICATE_PK)
	assert.Equal(t, []string{`Issue["i"] of Issue["i"]`}, duplicatesOf(g.Snapshot()))
}

func TestAdd_RefusesAHeldKeyWhereAddOrMergeMerges(t *testing.T) {
	t.Parallel()
	s, g := newsroom(t)
	mustAdd(t, g, issue(t, s, "i", nil))
	before := edgesOf(g.Snapshot())
	listing := issue(t, s, "i", object{"issued_by": toAll("a")})
	require.ErrorIs(t, g.Add(t.Context(), listing), graph.E_DUPLICATE_PK)
	assert.Equal(t, before, edgesOf(g.Snapshot()))
	assert.Len(t, duplicatesOf(g.Snapshot()), 1)
	mustMerge(t, g, listing)
	assert.Contains(t, edgesOf(g.Snapshot()), `Issue["i"] ISSUED_BY Issuer["a"]`)
}

// The first merge indexes the graph's records by their source, and every later call keeps that index. A graph
// seeded from a snapshot indexes them anew, so both must answer each call alike.
func TestAddOrMerge_AKeptIndexAnswersAsANewOne(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "issues")
	var refusals, merges, resolved int
	for seed := range int64(40) {
		r := rand.New(rand.NewSource(seed)) //nolint:gosec // a seeded sequence repeats
		pick := func(kind string, n int) object { return to(kind + strconv.Itoa(r.Intn(n))) }
		kept, anew := graph.New(s), graph.New(s)
		for call := range 60 {
			var inst instance.ValidInstance
			switch r.Intn(5) {
			case 0:
				inst = schematest.Valid(t, s, "Issuer", object{"id": "a" + strconv.Itoa(r.Intn(6))})
			case 1:
				inst = schematest.Valid(t, s, "Page", object{"id": "p" + strconv.Itoa(r.Intn(4))})
			default:
				props := object{"id": strconv.Itoa(r.Intn(4))}
				if r.Intn(2) == 0 {
					props["home"] = pick("p", 4)
				}
				if r.Intn(2) == 0 {
					props["lead"] = pick("a", 6)
				}
				if r.Intn(2) == 0 {
					props["listed_on"] = []any{pick("p", 4)}
				}
				if r.Intn(2) == 0 {
					props["issued_by"] = []any{pick("a", 6)}
				}
				inst = schematest.Valid(t, s, "Issue", props)
			}
			waiting := len(unresolvedOf(kept.Snapshot()))
			anew = graph.NewFromSnapshot(anew.Snapshot())
			wantMerged, wantErr := anew.AddOrMerge(t.Context(), inst)
			merged, err := kept.AddOrMerge(t.Context(), inst)
			require.Equal(t, wantMerged, merged, "seed %d, call %d", seed, call)
			require.Equal(t, diagnostictest.Failures(t, wantErr).String(), diagnostictest.Failures(t, err).String(), "seed %d, call %d", seed, call)
			require.Equal(t, edgesOf(anew.Snapshot()), edgesOf(kept.Snapshot()), "seed %d, call %d", seed, call)
			require.Equal(t, unresolvedOf(anew.Snapshot()), unresolvedOf(kept.Snapshot()), "seed %d, call %d", seed, call)
			switch {
			case err != nil:
				refusals++
			case merged:
				merges++
			case len(unresolvedOf(kept.Snapshot())) < waiting:
				resolved++
			}
		}
	}
	require.NotZero(t, refusals)
	require.NotZero(t, merges)
	require.NotZero(t, resolved)
}

// The records each merge meets come from an Add, a merge and a resolution that followed the first merge.
func TestAddOrMerge_FindsTheRecordsInstalledAfterTheFirstMerge(t *testing.T) {
	t.Parallel()
	s, g := newsroom(t)
	mustAdd(t, g, issue(t, s, "i0", nil))
	mustMerge(t, g, issue(t, s, "i0", object{"issued_by": toAll("late")}))

	mustAdd(
		t, g,
		issue(t, s, "i1", object{"issued_by": toAll("a", "gone"), "lead": to("a")}),
		issue(t, s, "i2", object{"lead": to("nobody")}),
		issue(t, s, "i3", object{"listed_on": nil}),
	)
	mustMerge(t, g, issue(t, s, "i1", object{"issued_by": toAll("a", "gone")}), issue(t, s, "i3", nil))
	assertMergeRefused(t, g, issue(t, s, "i1", object{"lead": to("b")}), graph.E_GRAPH_CARDINALITY)
	assertMergeRefused(t, g, issue(t, s, "i2", object{"lead": to("b")}), graph.E_GRAPH_CARDINALITY)

	addValid(t, g, s, "Issuer", object{"id": "late"})
	mustMerge(
		t, g,
		issue(t, s, "i0", object{"issued_by": toAll("late")}),
		issue(t, s, "i0", object{"issued_by": toAll("a"), "lead": to("a")}),
		issue(t, s, "i0", object{"issued_by": toAll("a")}),
	)
	assertMergeRefused(t, g, issue(t, s, "i0", object{"lead": to("b")}), graph.E_GRAPH_CARDINALITY)

	assert.Equal(t, []string{
		`Issue["i0"] HOME Page["p1"]`,
		`Issue["i0"] ISSUED_BY Issuer["a"]`,
		`Issue["i0"] ISSUED_BY Issuer["late"]`,
		`Issue["i0"] LEAD Issuer["a"]`,
		`Issue["i0"] LISTED_ON Page["p1"]`,
		`Issue["i1"] HOME Page["p1"]`,
		`Issue["i1"] ISSUED_BY Issuer["a"]`,
		`Issue["i1"] LEAD Issuer["a"]`,
		`Issue["i1"] LISTED_ON Page["p1"]`,
		`Issue["i2"] HOME Page["p1"]`,
		`Issue["i2"] LISTED_ON Page["p1"]`,
		`Issue["i3"] HOME Page["p1"]`,
		`Issue["i3"] LISTED_ON Page["p1"]`,
	}, edgesOf(g.Snapshot()))
	assert.Equal(t, []string{
		`Issue["i1"] ISSUED_BY Issuer["gone"] target_missing`,
		`Issue["i2"] LEAD Issuer["nobody"] target_missing`,
	}, unresolvedOf(g.Snapshot()))
}

// Run it under -race: the graph's own lock is all that guards a merge.
func TestAddOrMerge_ConcurrentCallsLoseNothing(t *testing.T) {
	t.Parallel()
	s, g := newsroom(t)
	const workers, each = 8, 100
	var merges atomic.Int64
	start := make(chan struct{})
	var wg sync.WaitGroup
	for w := range workers {
		var batch []instance.ValidInstance
		for i := range each {
			id := fmt.Sprintf("x%d-%02d", w, i)
			batch = append(batch, schematest.Valid(t, s, "Issuer", object{"id": id}), issue(t, s, "shared", object{"issued_by": toAll(id)}))
		}
		wg.Go(func() {
			<-start
			for _, inst := range batch {
				merged, err := g.AddOrMerge(t.Context(), inst)
				assert.NoError(t, err) //nolint:testifylint // require stops only the test's goroutine
				if merged {
					merges.Add(1)
				}
			}
		})
	}
	close(start)
	wg.Wait()
	instances := []string{`Issue["shared"]`, `Issuer["a"]`, `Issuer["b"]`}
	edges := []string{`Issue["shared"] HOME Page["p1"]`}
	for w := range workers {
		for i := range each {
			issuer := "Issuer" + graph.FormatKey(fmt.Sprintf("x%d-%02d", w, i))
			instances = append(instances, issuer)
			edges = append(edges, `Issue["shared"] ISSUED_BY `+issuer)
		}
	}
	snap := g.Snapshot()
	assert.Equal(t, append(instances, `Page["p1"]`, `Page["p2"]`), instancesOf(snap))
	assert.Equal(t, append(edges, `Issue["shared"] LISTED_ON Page["p1"]`), edgesOf(snap))
	assert.Empty(t, duplicatesOf(snap))
	assert.EqualValues(t, workers*each-1, merges.Load(), "the first listing adds and every other merges")
}

// A snapshot holds whole listings, at least those that returned before it was asked for. One taken mid-run
// seeds a graph that takes every listing again and ends with each edge once.
func TestAddOrMerge_AMidRunSnapshotSeedsAResume(t *testing.T) {
	t.Parallel()
	s, g := newsroom(t)
	ctx := t.Context()
	const listings, every = 40, 10
	// A listing names two issuers, so a merge that is not atomic can show half of one.
	sides := []string{"a", "b"}
	batch := make([]instance.ValidInstance, listings)
	for i := range listings {
		var targets []any
		for _, side := range sides {
			id := fmt.Sprint(side, i)
			addValid(t, g, s, "Issuer", object{"id": id})
			targets = append(targets, by(id, fmt.Sprint("r", i)))
		}
		batch[i] = issue(t, s, "shared", object{"issued_by": targets})
	}
	// edgesAt renders the shared issue's edges once it holds the first k listings.
	edgesAt := func(k int) []string {
		if k == 0 {
			return nil
		}
		out := []string{`Issue["shared"] HOME Page["p1"]`, `Issue["shared"] LISTED_ON Page["p1"]`}
		for i := range k {
			for _, side := range sides {
				out = append(out, fmt.Sprintf(`Issue["shared"] ISSUED_BY Issuer["%s%d"] map[role:r%d]`, side, i, i))
			}
		}
		slices.Sort(out)
		return out
	}

	// At least lo listings had returned before the snapshot was asked for. midRun keeps the first snapshot
	// seen at each partial count.
	midRun := make(map[int]graph.Snapshot)
	var fault string
	var taken, checked int
	check := func(snap graph.Snapshot, lo int) {
		checked++
		// The first listing brings HOME and LISTED_ON beside its two issuers.
		got := edgesOf(snap)
		k := max(0, (len(got)-2)/2)
		switch {
		case fault != "":
		case !slices.Equal(got, edgesAt(k)):
			fault = fmt.Sprintf("a snapshot holds edges %q: not the first listings, each whole", got)
		case k < lo:
			fault = fmt.Sprintf("a snapshot holds %d listings, and %d had returned before it was asked for", k, lo)
		case k > 0 && k < listings && midRun[k].IsZero():
			midRun[k] = snap
		}
	}

	var returned atomic.Int64
	tick, done := make(chan struct{}), make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() {
		defer close(done)
		for i, listing := range batch {
			if _, err := g.AddOrMerge(ctx, listing); err != nil {
				t.Error(err)
				return
			}
			returned.Add(1)
			// The snapshot before the second tick ran whole during this wait, so it holds exactly n listings.
			if n := i + 1; n%every == 0 && n < listings {
				<-tick
				<-tick
			}
		}
	})
	wg.Go(func() {
		// No check runs between the snapshots of one batch, and at most one batch waits unchecked.
		type sample struct {
			snap graph.Snapshot
			lo   int
		}
		samples := make([]sample, 0, 64)
		flush := func() {
			for _, sm := range samples {
				check(sm.snap, sm.lo)
			}
			samples = samples[:0]
		}
		defer flush()
		for {
			if len(samples) == cap(samples) {
				flush()
			}
			lo := int(returned.Load())
			samples = append(samples, sample{g.Snapshot(), lo})
			taken++
			select {
			case <-done:
				return
			case tick <- struct{}{}:
			default:
			}
		}
	})
	wg.Wait()
	require.Empty(t, fault)
	require.Equal(t, taken, checked, "a snapshot went unchecked")
	require.GreaterOrEqual(t, len(midRun), listings/every-1, "snapshots that fell mid-run")

	want := edgesAt(listings)
	require.NoError(t, g.Check(ctx))
	require.Equal(t, want, edgesOf(g.Snapshot()))

	for k, snap := range midRun {
		data, err := snapshot.Marshal(ctx, snap)
		require.NoError(t, err)
		loaded, err := snapshot.Unmarshal(ctx, data, s)
		require.NoError(t, err)
		resumed := graph.NewFromSnapshot(loaded)
		require.Equal(t, edgesAt(k), edgesOf(resumed.Snapshot()), "seeded from %d listings", k)
		mustMerge(t, resumed, batch...)
		require.NoError(t, resumed.Check(ctx))
		require.Equal(t, want, edgesOf(resumed.Snapshot()), "resumed from %d listings", k)
		require.Empty(t, duplicatesOf(resumed.Snapshot()), "resumed from %d listings", k)
	}
}
