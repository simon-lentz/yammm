package snappartstest_test

import (
	"crypto/sha256"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/graph/snapshot"
	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/instance/path"
	"github.com/simon-lentz/yammm/internal/snapparts"
	"github.com/simon-lentz/yammm/internal/snappartstest"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

const documentShapesSchema = `schema "shapes"

part type Card {
	last4 String primary
}

type Company {
	id String primary
}

type Empty {
	id String primary
}

type Person {
	id String primary
	score Float
	--> EMPLOYER (_) Company { since String }
	--> MENTOR (_) Company
	*-> CARDS (_:many) Card
}
`

func documentShapes(t *testing.T) (schema.Schema, snapparts.Parts) {
	t.Helper()
	s, err := schema.LoadString(t.Context(), documentShapesSchema, "shapes.yammm")
	require.NoError(t, err)
	company, person, card, empty := typeID(t, s, "Company"), typeID(t, s, "Person"), typeID(t, s, "Card"), typeID(t, s, "Empty")
	key := func(k string) immutable.Key { return immutable.WrapKey([]any{k}) }
	props := immutable.WrapProperties
	return s, snapparts.Parts{
		Types: []schema.TypeID{empty},
		Instances: []snapparts.Instance{
			{TypeID: company, PrimaryKey: key("c1"), Properties: props(map[string]any{"id": "c1"})},
			{
				TypeID: person, PrimaryKey: key("p1"), Properties: props(map[string]any{"id": "p1", "score": float64(2)}),
				Provenance: instance.NewProvenance("feed", path.Root.Key("rows"), location.Span{}),
				Composed: map[string][]snapparts.Instance{"CARDS": {{
					TypeID: card, PrimaryKey: key("4242"), Properties: props(map[string]any{"last4": "4242"}),
				}}},
			},
			{TypeID: person, PrimaryKey: key("p2"), Properties: props(map[string]any{"id": "p2"})},
		},
		Edges: []snapparts.Edge{
			{
				Relation: "EMPLOYER", SourceType: person, SourceKey: key("p1"), TargetKey: key("c1"),
				Properties: props(map[string]any{"since": "2020"}),
			},
			{Relation: "EMPLOYER", SourceType: person, SourceKey: key("p2"), TargetKey: key("c1")},
		},
		Duplicates: []snapparts.Instance{
			{TypeID: person, PrimaryKey: key("p2"), Properties: props(map[string]any{"id": "p2", "score": 3.5})},
		},
		Unresolved: []snapparts.Unresolved{
			{SourceType: person, SourceKey: key("p1"), Relation: "MENTOR", TargetKey: key("c9"), Reason: "target_missing"},
		},
		Attestation: &snapparts.Attestation{Values: true},
	}
}

func TestDocument_WritesEveryShapeWhereTheFormatHoldsIt(t *testing.T) {
	t.Parallel()
	s, parts := documentShapes(t)
	header := `{"version":` + strconv.Itoa(snappartstest.WrittenVersion(t, s)) +
		`,"schema_name":"shapes","schema_hash":` + strconv.Quote(schema.StructuralHash(s)) +
		`,"schema_hash_algorithm":` + strconv.Itoa(schema.StructuralHashVersion) +
		`,"integrity_hash":"","features":[],"attestation":{"values":true,"associations":false}}`
	want := `{"yammm_snapshot":` + header +
		`,"types":[{"schema":"shapes","name":"Card"},{"schema":"shapes","name":"Company"},{"schema":"shapes","name":"Empty"},{"schema":"shapes","name":"Person"}]` +
		`,"instances":[` +
		`{"type":1,"items":[{"key":["c1"],"properties":{"id":"c1"},"provenance":null}]},` +
		`{"type":2,"items":[]},` +
		`{"type":3,"items":[` +
		`{"key":["p1"],"properties":{"id":"p1","score":2.0},` +
		`"edges":{"EMPLOYER":[{"target_type":1,"target_key":["c1"],"properties":{"since":"2020"}}]},` +
		`"composed":{"CARDS":[{"key":["4242"],"type":0,"properties":{"last4":"4242"},"provenance":null}]},` +
		`"provenance":{"source_name":"feed","path":"$.rows"}},` +
		`{"key":["p2"],"properties":{"id":"p2"},"edges":{"EMPLOYER":[{"target_type":1,"target_key":["c1"],"properties":{}}]},"provenance":null}` +
		`]}]` +
		`,"diagnostics":{` +
		`"duplicates":[{"type":3,"key":["p2"],"instance":{"key":["p2"],"properties":{"id":"p2","score":3.5},"provenance":null},"conflict":{"type":3,"key":["p2"]}}],` +
		`"unresolved":[{"source_type":3,"source_key":["p1"],"relation":"MENTOR","target_type":1,"target_key":["c9"],"required":false,"reason":"target_missing"}]` +
		`}}`
	// The document carries the hash of its own bytes with integrity_hash empty.
	want = strings.Replace(want, `"integrity_hash":""`, fmt.Sprintf(`"integrity_hash":"sha256:%x"`, sha256.Sum256([]byte(want))), 1)
	assert.Equal(t, want, string(snappartstest.Document(t, s, parts)))
}

func TestLoaded_ReadsEveryShapeBack(t *testing.T) {
	t.Parallel()
	s, parts := documentShapes(t)
	snap := snappartstest.Loaded(t, s, parts)

	att := snap.Attestation()
	assert.True(t, att.Values, "attestation = %+v, want values alone", att)
	assert.False(t, att.Associations, "attestation = %+v, want values alone", att)
	assert.Empty(t, slices.Collect(snap.InstancesOf(typeID(t, s, "Empty"))))
	assert.Contains(t, snap.Types(), typeID(t, s, "Empty"))

	people := slices.Collect(snap.InstancesOf(typeID(t, s, "Person")))
	require.Len(t, people, 2)
	p1 := people[0]
	assert.Equal(t, float64(2), p1.Properties().Clone()["score"])
	assert.Equal(t, "feed", p1.Provenance().SourceName())
	assert.Equal(t, "$.rows", p1.Provenance().Path().String())
	cards := slices.Collect(p1.Composed("CARDS"))
	if assert.Len(t, cards, 1) {
		assert.Equal(t, typeID(t, s, "Card"), cards[0].TypeID())
	}

	var since []string
	for e := range snap.Edges() {
		v, _ := e.Properties().Clone()["since"].(string)
		since = append(since, e.Source().PrimaryKey().String()+"="+v)
	}
	slices.Sort(since)
	assert.Equal(t, []string{`["p1"]=2020`, `["p2"]=`}, since)

	got := slices.Collect(snap.Duplicates())
	if assert.Len(t, got, 1) {
		assert.Equal(t, 3.5, got[0].Instance().Properties().Clone()["score"])
	}
	unresolved := slices.Collect(snap.Unresolved())
	if assert.Len(t, unresolved, 1) {
		assert.Equal(t, "MENTOR", unresolved[0].Relation())
		assert.Equal(t, graph.ReasonTargetMissing, unresolved[0].Reason())
	}
}

// encoding/json would write U+FFFD for bad text and fail on a NaN.
func TestDocument_FailsOnWhatNoDocumentHolds(t *testing.T) {
	t.Parallel()
	s, _ := documentShapes(t)
	person := typeID(t, s, "Person")
	root := func(props map[string]any) snapparts.Parts {
		return snapparts.Parts{Instances: []snapparts.Instance{{
			TypeID: person, PrimaryKey: immutable.WrapKey([]any{"p1"}), Properties: immutable.WrapProperties(props),
		}}}
	}
	other, err := schema.LoadString(t.Context(), `schema "other"

type Stranger {
	id String primary
}
`, "other.yammm")
	require.NoError(t, err)
	for _, c := range []struct {
		name  string
		parts snapparts.Parts
		want  string
	}{
		{"a time.Time", root(map[string]any{"id": "p1", "at": time.Unix(0, 0).UTC()}), "a value of type time.Time"},
		{"a uint64", root(map[string]any{"id": "p1", "n": uint64(1)}), "a value of type uint64"},
		{"a string that is not UTF-8", root(map[string]any{"id": "\xff"}), "the string"},
		{"a list element that is not UTF-8", root(map[string]any{"id": []any{"\xff"}}), "the string"},
		{"a member name that is not UTF-8", root(map[string]any{"i\xff": "p1"}), "the member"},
		{"a NaN", root(map[string]any{"score": math.NaN()}), "the float"},
		{"an infinity", root(map[string]any{"score": math.Inf(1)}), "the float"},
		{"a type outside the schema", snapparts.Parts{Types: []schema.TypeID{typeID(t, other, "Stranger")}}, "holds no type"},
		{"an edge whose source key names no root", snapparts.Parts{Edges: []snapparts.Edge{{
			Relation: "EMPLOYER", SourceType: person, SourceKey: immutable.WrapKey([]any{"p9"}), TargetKey: immutable.WrapKey([]any{"c1"}),
		}}}, "edges name a root"},
	} {
		tb := &recordingTB{TB: t}
		snappartstest.Document(tb, s, c.parts)
		assert.True(t, slices.ContainsFunc(tb.fatals, func(msg string) bool { return strings.Contains(msg, c.want) }), "%s: fatals = %q, want one naming %q", c.name, tb.fatals, c.want)
	}
}

func typeID(t *testing.T, s schema.Schema, name string) schema.TypeID {
	t.Helper()
	typ, ok := s.Type(name)
	require.True(t, ok, "%s type missing", name)
	return typ.ID()
}

type recordingTB struct {
	testing.TB
	fatals []string
}

func (r *recordingTB) Helper() {}

func (r *recordingTB) Fatalf(format string, args ...any) {
	r.fatals = append(r.fatals, fmt.Sprintf(format, args...))
}

func TestDocument_WritesATableRowForATypeNoRootHolds(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadString(t.Context(), `schema "rows"

type Alpha {
	id String primary
}

type Beta {
	id String primary
	--> TO (_) Zeta
}

type Zeta {
	id String primary
}
`, "rows.yammm")
	require.NoError(t, err)
	alpha, beta, zeta := typeID(t, s, "Alpha"), typeID(t, s, "Beta"), typeID(t, s, "Zeta")
	key := func(k string) immutable.Key { return immutable.WrapKey([]any{k}) }
	const table = `"types":[{"schema":"rows","name":"Alpha"},{"schema":"rows","name":"Beta"},{"schema":"rows","name":"Zeta"}]`

	edge := string(snappartstest.Document(t, s, snapparts.Parts{
		Types: []schema.TypeID{alpha},
		Instances: []snapparts.Instance{{
			TypeID: beta, PrimaryKey: key("b"), Properties: immutable.WrapProperties(map[string]any{"id": "b"}),
		}},
		Edges: []snapparts.Edge{{Relation: "TO", SourceType: beta, SourceKey: key("b"), TargetKey: key("z")}},
	}))
	for _, want := range []string{table, `"target_type":2,"target_key":["z"]`} {
		assert.Contains(t, edge, want)
	}

	record := string(snappartstest.Document(t, s, snapparts.Parts{
		Types:      []schema.TypeID{alpha, zeta},
		Unresolved: []snapparts.Unresolved{{SourceType: beta, SourceKey: key("b"), Relation: "TO", TargetKey: key("z"), Reason: "target_missing"}},
	}))
	for _, want := range []string{table, `"source_type":1,"source_key":["b"]`} {
		assert.Contains(t, record, want)
	}
}

func TestDocument_WritesAProvenancePathAsHeld(t *testing.T) {
	t.Parallel()
	s, parts := documentShapes(t)
	parts.Instances[0].Provenance = instance.NewProvenance("feed", "not a path", location.Span{})
	doc := string(snappartstest.Document(t, s, parts))
	assert.Contains(t, doc, `"source_name":"feed","path":"not a path"`)
}

func TestDocument_SignsTheHeaderBesideAPropertyOfTheSameName(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadString(t.Context(), "schema \"named\"\n\ntype H {\n\tid String primary\n\tintegrity_hash String\n}\n", "named.yammm")
	require.NoError(t, err)
	h := typeID(t, s, "H")
	parts := snapparts.Parts{Instances: []snapparts.Instance{{
		TypeID: h, PrimaryKey: immutable.WrapKey([]any{"h1"}),
		Properties: immutable.WrapProperties(map[string]any{"id": "h1", "integrity_hash": ""}),
	}}}
	data := snappartstest.Document(t, s, parts)
	require.Contains(t, string(data), `"properties":{"id":"h1","integrity_hash":""}`)
	assert.NoError(t, snapshot.Verify(t.Context(), data, s))
}

func TestLoaded_FailsTheTestOnARefusedDocument(t *testing.T) {
	t.Parallel()
	s, _ := documentShapes(t)
	person := typeID(t, s, "Person")
	parts := snapparts.Parts{
		Instances: []snapparts.Instance{{
			TypeID: person, PrimaryKey: immutable.WrapKey([]any{"p1"}), Properties: immutable.WrapProperties(map[string]any{"id": "p1"}),
		}},
		Edges: []snapparts.Edge{{Relation: "EMPLOYER", SourceType: person, SourceKey: immutable.WrapKey([]any{"p1"}), TargetKey: immutable.WrapKey([]any{"c9"})}},
	}
	tb := &recordingTB{TB: t}
	snappartstest.Loaded(tb, s, parts)
	if assert.Len(t, tb.fatals, 1) {
		assert.Contains(t, tb.fatals[0], "E_SNAPSHOT_DANGLING_REFERENCE")
	}
}
