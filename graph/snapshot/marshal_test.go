package snapshot_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/graph/snapshot"
	"github.com/simon-lentz/yammm/graph/snapshot/snapshottest"
	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/instance/path"
	"github.com/simon-lentz/yammm/internal/diagnostictest"
	"github.com/simon-lentz/yammm/internal/schematest"
	"github.com/simon-lentz/yammm/internal/snapparts"
	"github.com/simon-lentz/yammm/internal/snappartstest"
	"github.com/simon-lentz/yammm/internal/value"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

func TestMarshal_ReadsBackAsTheSnapshotItWrote(t *testing.T) {
	t.Parallel()
	s, es, cs := loadSchema(t, "test"), loadSchema(t, "test_edge_props"), loadSchema(t, "test_comp")
	acme := mustValidInstance(t, s, "Company", []any{"c1"}, map[string]any{"title": "Acme"})
	edgeProps := map[string]any{"role": "Engineer", "since": int64(2020)}
	for name, c := range map[string]struct {
		snap                    graph.Snapshot
		edges, dups, unresolved int
	}{
		"empty": {snap: buildSnapshot(t, s)},
		"an edge": {snap: buildSnapshot(t, s, acme,
			mustValidInstanceWithEdge(t, s, "Person", []any{"p1"}, map[string]any{"name": "Alice"}, "EMPLOYER", [][]any{{"c1"}})), edges: 1},
		"a composition": {snap: buildSnapshot(t, cs, schematest.Valid(t, cs, "Parent", map[string]any{
			"id": "p1", "name": "Dad", "children": []any{map[string]any{"id": "ch1", "value": "hello"}},
		}))},
		"a duplicate": {snap: buildSnapshot(t, s, acme,
			mustValidInstance(t, s, "Company", []any{"c1"}, map[string]any{"title": "Acme Corp"})), dups: 1},
		"an unresolved edge": {snap: buildSnapshot(t, s,
			mustValidInstanceWithEdge(t, s, "Person", []any{"p1"}, map[string]any{"name": "Alice"}, "EMPLOYER", [][]any{{"c99"}})), unresolved: 1},
		"edge properties resolved and unresolved": {snap: buildSnapshot(t, es,
			mustValidInstance(t, es, "Company", []any{"c1"}, map[string]any{"title": "Acme"}),
			mustValidInstanceWithEdgeProps(t, es, "Person", []any{"pA"}, map[string]any{"name": "Alice"}, "EMPLOYER", []any{"c1"}, edgeProps),
			mustValidInstanceWithEdgeProps(t, es, "Person", []any{"pB"}, map[string]any{"name": "Bob"}, "EMPLOYER", []any{"missing"}, edgeProps),
		), edges: 1, unresolved: 1},
	} {
		require.Len(t, slices.Collect(c.snap.Edges()), c.edges, name)
		require.Len(t, slices.Collect(c.snap.Duplicates()), c.dups, name)
		require.Len(t, slices.Collect(c.snap.Unresolved()), c.unresolved, name)
		for indentName, indent := range map[string]string{"compact": "", "a tab": "\t", "a carriage return and a line feed": "\r\n"} {
			t.Run(name+" "+indentName, func(t *testing.T) {
				t.Parallel()
				data := mustMarshal(t, c.snap, snapshot.WithIndent(indent))
				again := mustMarshal(t, c.snap, snapshot.WithIndent(indent))
				assert.Equal(t, string(data), string(again), "two marshals differ")
				loaded, err := snapshot.Unmarshal(t.Context(), data, c.snap.Schema())
				require.NoError(t, err)
				snapshottest.DiffSnapshots(t, c.snap, loaded)
			})
		}
	}
}

func TestMarshal_ReadsBackEachPropertyKind(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		decl     string
		in, want any
	}{
		"an integer past exact float":      {"Integer", int64(9007199254740993), int64(9007199254740993)},
		"the largest integer":              {"Integer", int64(math.MaxInt64), int64(math.MaxInt64)},
		"a float in exponent form":         {"Float", 1.5e10, 1.5e10},
		"a whole float":                    {"Float", float64(1), float64(1)},
		"true":                             {"Boolean", true, true},
		"false":                            {"Boolean", false, false},
		"text past ASCII":                  {"String", "café ☕ 你好", "café ☕ 你好"},
		"a list":                           {"List<String>", []any{"a", "b", "c"}, []any{"a", "b", "c"}},
		"an empty list":                    {"List<String>", []any{}, []any{}},
		"a vector":                         {"Vector[3]", []any{0.1, 0.2, 0.3}, []any{0.1, 0.2, 0.3}},
		"an enum":                          {`Enum["active", "inactive"]`, "active", "active"},
		"a date":                           {"Date", "2026-03-15", "2026-03-15"},
		"a timestamp":                      {"Timestamp", "2026-01-01T00:00:00Z", "2026-01-01T00:00:00Z"},
		"a timestamp given as a time.Time": {"Timestamp", time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), "2026-01-01T00:00:00Z"},
		"a date given as a time.Time":      {"Date", time.Date(2026, 3, 15, 12, 0, 0, 0, time.UTC), "2026-03-15"},
		"a UUID given as a uuid.UUID":      {"UUID", uuid.MustParse("0A35EF0F-9D40-4B6B-A0A1-0D1A5A0E1F2B"), "0a35ef0f-9d40-4b6b-a0a1-0d1a5a0e1f2b"},
		"a pattern":                        {`Pattern["^[^@]+@[^@]+$"]`, "test@example.com", "test@example.com"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s, err := schema.LoadString(t.Context(), "schema \"PropTest\"\ntype Item {\n\tid String primary\n\tval "+c.decl+"\n}\n", "proptest.yammm")
			require.NoError(t, err)
			snap := buildSnapshot(t, s, schematest.Valid(t, s, "Item", map[string]any{"id": "x", "val": c.in}))
			data := mustMarshal(t, snap)
			loaded, err := snapshot.Unmarshal(t.Context(), data, s)
			require.NoError(t, err)
			item, _ := s.Type("Item")
			inst, ok := loaded.InstanceByKey(item.ID(), `["x"]`)
			require.True(t, ok, "no Item x in %s", data)
			assert.Equal(t, c.want, inst.Properties().Clone()["val"], "read back from %s", data)
		})
	}
}

func TestMarshal_GoldenBytes(t *testing.T) {
	s := loadSchema(t, "test")
	snap := buildSnapshot(
		t, s,
		mustValidInstance(t, s, "Person", []any{"p1"}, map[string]any{"name": "Alice"}),
		mustValidInstance(t, s, "Company", []any{"c1"}, map[string]any{"title": "Acme"}),
		mustValidInstanceWithEdge(t, s, "Person", []any{"p2"}, map[string]any{"name": "Bob"},
			"EMPLOYER", [][]any{{"c1"}}),
		mustValidInstanceWithEdge(t, s, "Person", []any{"p3"}, map[string]any{"name": "Cara"},
			"EMPLOYER", [][]any{{"c-missing"}}),
	)

	for golden, opts := range map[string][]snapshot.Option{
		"marshal_representative.ys":            {snapshot.WithIndent("\t")},
		"marshal_representative_two_spaces.ys": {snapshot.WithIndent("  ")},
		"marshal_representative_compact.ys":    {snapshot.WithMetadata(map[string]string{"run": "r1", "phase": "link"})},
	} {
		t.Run(golden, func(t *testing.T) {
			data := mustMarshal(t, snap, opts...)
			yammmtest.Golden(t, golden, data)
		})
	}
}

// fixtureEdge is one edge of fixture.json.
type fixtureEdge struct {
	Label      string         `json:"label"`
	TargetKey  string         `json:"target_key"`
	Properties map[string]any `json:"properties"`
}

type fixtureFile struct {
	Edges []fixtureEdge `json:"edges"`
}

// loadFixture reads the committed fixture, which is hand-curated input and has no regeneration path.
func loadFixture(t *testing.T) fixtureFile {
	t.Helper()
	path := filepath.Join("testdata", "unresolved_edge_props", "fixture.json")
	data, err := os.ReadFile(path)
	require.NoError(t, err, "read fixture")

	// UseNumber hands normalizeFixtureProps each number as its text, as the .ys reader reads it.
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var ff fixtureFile
	require.NoError(t, dec.Decode(&ff), "decode fixture")
	return ff
}

// One edge marshals to the same property bytes resolved and unresolved. The fixture holds two classes of
// encoder drift: several scalar keys, and HTML escapes beside UTF-8.
func TestMarshal_WritesAnEdgesPropertiesAlikeResolvedOrNot(t *testing.T) {
	s := loadSchema(t, "test_edge_props")
	fixture := loadFixture(t)

	for _, edge := range fixture.Edges {
		t.Run(edge.Label, func(t *testing.T) {
			// Without this step a json.Number would be written where production holds an int64 or a float64.
			propsForTarget := immutable.WrapProperties(normalizeFixtureProps(edge.Properties)).Clone()

			// Snapshot A: the target is present.
			targetCompany := mustValidInstance(t, s, "Company",
				[]any{edge.TargetKey}, map[string]any{"id": edge.TargetKey, "title": "t"})
			personA := buildPersonWithEdgeProps(t, s, "pA", edge.TargetKey, propsForTarget)
			snapResolved := buildSnapshot(t, s, targetCompany, personA)
			require.Len(t, slices.Collect(snapResolved.Edges()), 1, "expected resolved edge")
			require.Empty(t, slices.Collect(snapResolved.Unresolved()), "snapshot A: no unresolved edge expected")

			// Snapshot B: the target is absent.
			personB := buildPersonWithEdgeProps(t, s, "pB", edge.TargetKey, propsForTarget)
			snapUnresolved := buildSnapshot(t, s, personB)
			require.Empty(t, slices.Collect(snapUnresolved.Edges()), "snapshot B: no resolved edge expected")
			require.Len(t, slices.Collect(snapUnresolved.Unresolved()), 1, "expected unresolved edge")

			dataR := mustMarshal(t, snapResolved)
			dataU := mustMarshal(t, snapUnresolved)

			resolvedProps := extractResolvedEdgeProperties(t, dataR, "EMPLOYER")
			unresolvedProps := extractUnresolvedEdgeProperties(t, dataU)

			require.Equal(t, string(resolvedProps), string(unresolvedProps),
				"resolved and unresolved property payloads must be byte-identical")
		})
	}
}

func buildPersonWithEdgeProps(t *testing.T, s schema.Schema, personID, targetKey string, props map[string]any) instance.ValidInstance {
	t.Helper()
	return mustValidInstanceWithEdgeProps(t, s, "Person",
		[]any{personID}, map[string]any{"id": personID, "name": personID},
		"EMPLOYER", []any{targetKey}, props)
}

// normalizeFixtureProps reads each json.Number by the value rule, as the .ys reader does.
func normalizeFixtureProps(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = value.Read(v)
	}
	return out
}

func extractResolvedEdgeProperties(t *testing.T, data []byte, relation string) []byte {
	t.Helper()
	var doc struct {
		Instances []struct {
			Items []struct {
				Edges map[string][]struct {
					Properties json.RawMessage `json:"properties"`
				} `json:"edges"`
			} `json:"items"`
		} `json:"instances"`
	}
	require.NoError(t, json.Unmarshal(data, &doc))

	for _, group := range doc.Instances {
		for _, inst := range group.Items {
			edges := inst.Edges[relation]
			if len(edges) > 0 {
				return []byte(edges[0].Properties)
			}
		}
	}
	require.Fail(t, "no resolved edge", "relation %q", relation)
	return nil
}

func extractUnresolvedEdgeProperties(t *testing.T, data []byte) []byte {
	t.Helper()
	var doc struct {
		Diagnostics struct {
			Unresolved []struct {
				Properties json.RawMessage `json:"properties"`
			} `json:"unresolved"`
		} `json:"diagnostics"`
	}
	require.NoError(t, json.Unmarshal(data, &doc))
	require.NotEmpty(t, doc.Diagnostics.Unresolved, "no unresolved entry in marshaled data")
	return []byte(doc.Diagnostics.Unresolved[0].Properties)
}

// marshalDuplicates adds one root and then a rejected copy of it per provenance, in the order given.
func marshalDuplicates(t *testing.T, s schema.Schema, provs []instance.Provenance) []byte {
	t.Helper()
	g := graph.New(s)
	v := instance.NewValidator(s)
	add := func(prov instance.Provenance) {
		t.Helper()
		valid, err := v.ValidateOne(t.Context(), "Thing", instance.RawInstance{Properties: map[string]any{"id": "k"}, Provenance: prov})
		require.False(t, valid.IsZero(), "validate: %v", err)
		if err := g.Add(t.Context(), valid); !errors.Is(err, graph.E_DUPLICATE_PK) {
			require.NoError(t, err)
		}
	}
	add(instance.NewProvenance("root.json", path.Root, location.Span{}))
	for _, prov := range provs {
		add(prov)
	}
	data := mustMarshal(t, g.Snapshot())
	return data
}

// A document writes a duplicate's source name and path and no span, so those two decide its place.
func TestMarshal_DuplicateOrderIgnoresAddOrder(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "attwire")
	for name, span := range map[string]location.Span{
		"no span":  {},
		"one span": {Start: location.Position{Line: 1, Column: 1}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var provs []instance.Provenance
			for i := range 30 {
				provs = append(provs, instance.NewProvenance("rows.json", path.Root.Index(i), span))
			}
			want := marshalDuplicates(t, s, provs)
			slices.Reverse(provs)
			assert.Equal(t, string(want), string(marshalDuplicates(t, s, provs)), "the document moved with Add's order")
		})
	}
}

// A load holds no span, so a document's order must be one a load derives again.
func TestMarshal_ALoadKeepsTheBytesOfManyDuplicates(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "attwire")
	var provs []instance.Provenance
	for i := range 30 {
		provs = append(provs, instance.NewProvenance("rows.json", path.Root.Index(i),
			location.Span{Start: location.Position{Line: i + 1, Column: 1}}))
	}
	want := marshalDuplicates(t, s, provs)
	loaded, err := snapshot.Unmarshal(t.Context(), want, s)
	require.NoError(t, err)
	got := mustMarshal(t, loaded)
	assert.Equal(t, string(want), string(got), "a load moved the duplicates")
}

// A composed child takes its root's provenance, so the child is written, and refused, first.
func TestMarshal_RefusesProvenanceTextThatIsNotUTF8(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadString(t.Context(), `schema "prov"

part type Item {
	code String primary
}

type Holder {
	id String primary
	*-> ITEMS (_:many) Item
}
`, "prov.yammm")
	require.NoError(t, err)
	holder := func(prov instance.Provenance, items ...any) instance.ValidInstance {
		props := map[string]any{"id": "k"}
		if items != nil {
			props["items"] = items
		}
		valid, err := instance.NewValidator(s).ValidateOne(t.Context(), "Holder", instance.RawInstance{Properties: props, Provenance: prov})
		require.NoError(t, err)
		return valid
	}
	badName := instance.NewProvenance("feed\xff", path.Root, location.Span{})
	badPath := instance.NewProvenance("feed", "$.\xff", location.Span{})
	for name, c := range map[string]struct {
		roots []instance.ValidInstance
		of    string
	}{
		"a root's source name":      {[]instance.ValidInstance{holder(badName)}, "Holder"},
		"a root's path":             {[]instance.ValidInstance{holder(badPath)}, "Holder"},
		"a child's source name":     {[]instance.ValidInstance{holder(badName, map[string]any{"code": "c"})}, "Item"},
		"a duplicate's source name": {[]instance.ValidInstance{holder(instance.Provenance{}), holder(badName)}, "Holder"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			snap := buildSnapshot(t, s, c.roots...)
			data, err := snapshot.Marshal(t.Context(), snap)
			assert.Nil(t, data)
			res := diagnostictest.Failures(t, err)
			assert.Equal(t, 1, res.Len(), "%s", res)
			assert.True(t, res.HasCode(snapshot.E_SNAPSHOT_MALFORMED), "%s", res)
			assert.Contains(t, res.String(), " of "+c.of+"[")

			// The call reads its context at its entry and at its one group, both before the refusal.
			_, stopped := snapshot.Marshal(yammmtest.NewCheckContext(t.Context(), 2), snap)
			require.ErrorIs(t, stopped, diagnostic.E_CONTEXT_CANCELLED)
			_, late := snapshot.Marshal(yammmtest.NewCheckContext(t.Context(), 3), snap)
			assert.EqualError(t, late, err.Error())
		})
	}
}

// A key in the caller's form beside a canonicalized property would give one entity two addresses.
func TestMarshal_CanonicalizesTheKeyLikeItsProperty(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadString(t.Context(), `schema "wk"

type Doc {
	uid UUID primary
	other UUID
}
`, "wk.yammm")
	require.NoError(t, err)
	const upper = "3F2504E0-4F89-11D3-9A0C-0305E82C3301"
	const lower = "3f2504e0-4f89-11d3-9a0c-0305e82c3301"

	snap := buildSnapshot(t, s, schematest.Valid(t, s, "Doc", map[string]any{"uid": upper, "other": upper}))
	data := mustMarshal(t, snap)
	doc := string(data)
	assert.NotContains(t, doc, upper)
	assert.Contains(t, doc, `"key":["`+lower+`"]`)
	assert.Contains(t, doc, `"uid":"`+lower+`"`)
}

// A path is held as text, so one the path methods would never write reads clean, the empty one included.
func TestMarshal_WritesAProvenancePathAsRead(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "attwire")
	doc := readerDoc(t, s, map[string]any{"$type": "Thing", "id": "t1"}, map[string]any{"$type": "Thing", "id": "t1"})
	const none = `"provenance":null`
	require.Equal(t, 2, strings.Count(doc, none), "the root and its duplicate")
	for _, written := range []string{"", "not a path [", `$["Item"]`, "$[ 0 ]", "$.a[007]"} {
		member := `"provenance":{"source_name":"s","path":` + strconv.Quote(written) + `}`
		edited := strings.ReplaceAll(doc, none, member)
		snap, res := loadIssues(t, edited, s, snapshot.WithIntegrityCheck(false))
		require.Zero(t, res.Len(), "%s: %s", member, res)
		require.NoError(t, snapshot.Verify(t.Context(), rehashDocument(t, edited), s))
		assert.Equal(t, 2, strings.Count(string(mustMarshal(t, snap)), member), member)
	}
}

func TestMarshal_WritesCreatedAtAsGiven(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	east := time.FixedZone("", 2*60*60)
	for want, at := range map[string]time.Time{
		"2026-01-01T12:00:00.123456789+02:00": time.Date(2026, 1, 1, 12, 0, 0, 123456789, east),
		"2026-01-01T12:00:00.12+02:00":        time.Date(2026, 1, 1, 12, 0, 0, 120000000, east),
		"2026-01-01T10:00:00Z":                time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC),
	} {
		data := makeSnapshotBytes(t, snapshot.WithCreatedAt(at))
		assert.Contains(t, string(data), `"created_at":"`+want+`"`, "Marshal(%s)", at)
		header, err := snapshot.ReadHeader(ctx, bytes.NewReader(data))
		require.NoError(t, err)
		assert.True(t, header.CreatedAt.Equal(at), "created_at reads back as %s, want %s", header.CreatedAt, at)
		assert.Equal(t, want, header.CreatedAt.Format(time.RFC3339Nano))
	}
}

func TestMarshal_RefusesACreatedAtWithNoRFC3339Form(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s := loadSchema(t, "test")
	snap := buildSnapshot(t, s)
	for fault, at := range map[string]time.Time{
		"year outside of range":                                  time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC),
		"year outside of range [0,9999]":                         time.Date(-1, 1, 1, 0, 0, 0, 0, time.UTC),
		"timezone hour outside of range":                         time.Date(2026, 1, 1, 0, 0, 0, 0, time.FixedZone("", 24*60*60)),
		"its offset of 30 seconds is no whole number of minutes": time.Date(2026, 1, 1, 0, 0, 0, 0, time.FixedZone("", 30)),
		"its offset of -3645 seconds is no whole":                time.Date(2026, 1, 1, 0, 0, 0, 0, time.FixedZone("", -3645)),
		"its offset of 1172 seconds is no whole":                 time.Date(1900, 1, 1, 12, 0, 0, 0, time.FixedZone("LMT", 1172)),
	} {
		data, err := snapshot.Marshal(ctx, snap, snapshot.WithCreatedAt(at))
		assert.Nil(t, data, "%s", at)
		require.Error(t, err, "%s", at)
		assert.True(t, strings.HasPrefix(err.Error(), "snapshot.Marshal: WithCreatedAt("+diagnostic.QuoteValue(at.String())+"): want a time with an RFC 3339 form: "), "%s: %v", at, err)
		assert.Contains(t, err.Error(), fault, "%s", at)
		_, ok := errors.AsType[*diagnostic.ResultError](err)
		assert.False(t, ok, "%s: %#v carries diagnostics", at, err)
	}
	// The last time given is the one judged and written.
	bad := snapshot.WithCreatedAt(time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC))
	worse := snapshot.WithCreatedAt(time.Date(-5, 1, 1, 0, 0, 0, 0, time.UTC))
	_ = mustMarshal(t, snap, bad, snapshot.WithCreatedAt(time.Time{}))
	_, err := snapshot.Marshal(ctx, snap, bad, worse)
	require.ErrorContains(t, err, `WithCreatedAt("-0005`, "two refused times name the last")
	good := snapshot.WithCreatedAt(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	data := mustMarshal(t, snap, good, snapshot.WithCreatedAt(time.Time{}))
	assert.NotContains(t, string(data), `"created_at"`, "a zero time after a good one writes none")
}

// unresolvedSchema declares a (many) association, so each source can name several missing targets.
const unresolvedSchema = `schema "tied"

type Person {
	id String primary
	--> EMPLOYERS (many) Company { since Timestamp }
}

type Company {
	id String primary
}
`

// Graph.pending is a map, so each Snapshot call collects the records in a fresh order.
func TestMarshal_IsDeterministicOverUnresolvedRecords(t *testing.T) {
	ctx := t.Context()
	s, err := schema.LoadString(t.Context(), unresolvedSchema, "tied.yammm")
	require.NoError(t, err)
	v := instance.NewValidator(s)

	g := graph.New(s)
	for i := range 40 {
		raw := instance.RawInstance{Properties: map[string]any{
			"id": fmt.Sprintf("p%02d", i),
			"employers": []any{
				map[string]any{"_target_id": fmt.Sprintf("c%02d", i), "since": "2020-01-01T00:00:00Z"},
				map[string]any{"_target_id": fmt.Sprintf("c%02d", i+1), "since": "2021-01-01T00:00:00Z"},
			},
		}}
		valid, err := v.ValidateOne(ctx, "Person", raw)
		require.NoError(t, err, "%02d", i)
		require.NoError(t, g.Add(ctx, valid), "%02d", i)
	}

	require.Len(t, slices.Collect(g.Snapshot().Unresolved()), 80)

	var first []byte
	for round := range 12 {
		data := mustMarshal(t, g.Snapshot())
		if round == 0 {
			first = data
			continue
		}
		require.Equal(t, first, data, "round %d", round)
	}
}

func mustValidInstanceWithEdgeProps(t *testing.T, s schema.Schema, typeName string, pk []any, props map[string]any, relName string, targetKey []any, edgeProps map[string]any) instance.ValidInstance {
	t.Helper()
	data := keyedProps(t, s, typeName, pk, props)
	field, obj := edgeInput(t, s, typeName, relName, targetKey, edgeProps)
	data[field] = obj
	return schematest.Valid(t, s, typeName, data)
}

// A document is the only entry point that sets each position's provenance directly.
func TestMarshal_ProvenanceSurvivesTheRoundTrip(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s := loadSchema(t, "test_comp")
	parentID := mustTypeID(t, s, "Parent")
	childID := mustTypeID(t, s, "Child")

	parts := snapparts.Parts{
		Types: []schema.TypeID{parentID},
		Instances: []snapparts.Instance{
			{
				TypeID:     parentID,
				PrimaryKey: immutable.WrapKey([]any{"p1"}),
				Properties: immutable.WrapProperties(map[string]any{"id": "p1", "name": "root"}),
				Provenance: instance.NewProvenance("parents.json", "$.rows[0]", location.Span{}),
				Composed: map[string][]snapparts.Instance{
					"CHILDREN": {{
						TypeID:     childID,
						PrimaryKey: immutable.WrapKey([]any{"c1"}),
						Properties: immutable.WrapProperties(map[string]any{"id": "c1", "value": "v"}),
						Provenance: instance.NewProvenance("children.json", "$.rows[1]", location.Span{}),
					}},
				},
			},
		},
	}

	built := snappartstest.Loaded(t, s, parts)
	data := mustMarshal(t, built)
	require.Contains(t, string(data), "parents.json")
	require.Contains(t, string(data), "children.json")

	loaded, readErr := snapshot.Unmarshal(ctx, data, s)
	require.NoError(t, readErr)
	root, ok := loaded.InstanceByKey(parentID, graph.FormatKey("p1"))
	require.True(t, ok, "parent missing after round trip")
	rp := root.Provenance()
	require.False(t, rp.IsZero(), "root provenance is nil after the round trip")
	assert.Equal(t, "parents.json", rp.SourceName())

	children := slices.Collect(root.Composed("CHILDREN"))
	require.Len(t, children, 1)
	cp := children[0].Provenance()
	require.False(t, cp.IsZero(), "composed-child provenance is nil after the round trip")
	assert.Equal(t, "children.json", cp.SourceName())
}
