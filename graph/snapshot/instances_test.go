package snapshot_test

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/graph/snapshot"
	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/diagnostictest"
	"github.com/simon-lentz/yammm/internal/schematest"
	"github.com/simon-lentz/yammm/internal/snapparts"
	"github.com/simon-lentz/yammm/internal/snappartstest"
	"github.com/simon-lentz/yammm/schema"
)

// The pair draws the refused key's one issue and no duplicate key, in either document order.
func TestRead_ARootWhoseKeyIsRefusedIsNoSecondRootAtItsKey(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "rd")
	doc := readerDoc(t, s,
		map[string]any{"$type": "Company", "id": "c1"},
		map[string]any{"$type": "Person", "id": "p0"},
		map[string]any{"$type": "Person", "id": "p1", "boss": map[string]any{"_target_id": "p0"}, "works_at": map[string]any{"_target_id": "c1"}},
	)
	const twin = `{"key":["p1"],"properties":{"id":"p9"},"provenance":null}`
	before := func(doc string) string {
		return editOnce(t, doc, `{"key":["p1"],"properties":{"id":"p1"}`, twin+`,{"key":["p1"],"properties":{"id":"p1"}`)
	}
	after := func(doc string) string {
		return editOnce(t, doc, `"provenance":null}]}],"diagnostics"`, `"provenance":null},`+twin+`]}],"diagnostics"`)
	}
	overflow := editOnce(t, doc, `"WORKS_AT":[{"target_type":0,"target_key":["c1"],"properties":{}}]`,
		`"WORKS_AT":[{"target_type":0,"target_key":["c1"],"properties":{}},{"target_type":0,"target_key":["c1"],"properties":{}}]`)
	for name, c := range map[string]struct {
		doc  string
		want map[diagnostic.Code]int
	}{
		"the twin before the root":                           {before(doc), map[diagnostic.Code]int{snapshot.E_SNAPSHOT_MALFORMED: 1}},
		"the twin after the root":                            {after(doc), map[diagnostic.Code]int{snapshot.E_SNAPSHOT_MALFORMED: 1}},
		"the twin before a root whose (one) holds two edges": {before(overflow), map[diagnostic.Code]int{snapshot.E_SNAPSHOT_MALFORMED: 1, graph.E_GRAPH_CARDINALITY: 1}},
		"the twin after a root whose (one) holds two edges":  {after(overflow), map[diagnostic.Code]int{snapshot.E_SNAPSHOT_MALFORMED: 1, graph.E_GRAPH_CARDINALITY: 1}},
		// The refused root alone: its edges are counted toward no (one).
		"no twin, the root's own key refused and its (one) of two edges": {
			editOnce(t, overflow, `{"key":["p1"],"properties":{"id":"p1"}`, `{"key":["p1"],"properties":{"id":"p9"}`),
			map[diagnostic.Code]int{snapshot.E_SNAPSHOT_MALFORMED: 1},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, l := loadIssues(t, rehashDocument(t, c.doc), s)
			for surface, res := range map[string]diagnostic.Result{"Load": l, "Verify": verifyIssues(t, rehashDocument(t, c.doc), s)} {
				assert.Equal(t, c.want, issueCodes(res), "%s: %s", surface, res)
				assert.Contains(t, res.String(), `disagrees with property "id"`, surface)
			}
		})
	}
}

func TestRead_ARootOfAKeylessTypeHoldsNoAddress(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "rd")
	doc := readerDoc(t, s, map[string]any{"$type": "Company", "id": "c1"})
	doc = editOnce(t, doc, `{"schema":"rd","name":"Company"}]`, `{"schema":"rd","name":"Company"},{"schema":"rd","name":"Tag"}]`)
	doc = editOnce(t, doc, `"provenance":null}]}]`, `"provenance":null}]},{"type":1,"items":[`+
		`{"key":null,"properties":{"label":"a"},"provenance":null},{"key":null,"properties":{"label":"b"},"provenance":null},`+
		`{"key":null,"properties":{"label":"c"},"provenance":null}]}]`)
	_, l := loadIssues(t, rehashDocument(t, doc), s)
	for surface, res := range map[string]diagnostic.Result{"Load": l, "Verify": verifyIssues(t, rehashDocument(t, doc), s)} {
		assert.Equal(t, 1, res.Len(), "%s: %s", surface, res)
		assert.True(t, res.HasCode(snapshot.E_SNAPSHOT_INVALID_ROOT), "%s: %s, want one %s", surface, res, snapshot.E_SNAPSHOT_INVALID_ROOT)
	}
}

func TestRead_RootsWithUnreadableKeysAreNoDuplicates(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "rd")
	doc := readerDoc(t, s, map[string]any{"$type": "Company", "id": "c1"})
	bad := `{"key":[["x"]],"properties":{"id":"c1"},"provenance":null}`
	doc = editOnce(t, doc, `{"key":["c1"],"properties":{"id":"c1"},"provenance":null}`, bad+`,`+bad)
	_, l := loadIssues(t, rehashDocument(t, doc), s)
	_, i := statIssues(t, rehashDocument(t, doc))
	for surface, res := range map[string]diagnostic.Result{"Load": l, "Verify": verifyIssues(t, rehashDocument(t, doc), s), "Info": i} {
		assert.Equal(t, 2, res.Len(), "%s: %s", surface, res)
		assert.False(t, res.HasCode(graph.E_DUPLICATE_PK), "%s: %s, want two refusals of the key and no %s", surface, res, graph.E_DUPLICATE_PK)
		assert.Contains(t, res.String(), "is not a scalar graph.ParseKey reads back", "%s: %s", surface, res)
	}
}

func TestRead_ASoundRootHoldsTheAddressARefusedRootStoodAt(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s := loadSchema(t, "rd")
	doc := readerDoc(t, s,
		map[string]any{"$type": "Company", "id": "c1"},
		map[string]any{"$type": "Person", "id": "p0", "knows": []any{map[string]any{"_target_id": "p8"}}},
		map[string]any{"$type": "Person", "id": "p1", "boss": map[string]any{"_target_id": "p0"}, "works_at": map[string]any{"_target_id": "c1"}},
	)
	const (
		root = `{"key":["p1"],"properties":{"id":"p1"}`
		twin = `{"key":["p1"],"properties":{"id":"p9"},"provenance":null},`
	)
	refusedThenSound := editOnce(t, doc, root, twin+root)
	_, err := snapshot.Unmarshal(ctx, rehashDocument(t, []byte(doc)), s)
	require.NoError(t, err)
	for name, c := range map[string]struct {
		doc  string
		want map[diagnostic.Code]int
	}{
		"refused then sound, a record names it": {
			editOnce(t, refusedThenSound, `"target_key":["p8"]`, `"target_key":["p1"]`),
			map[diagnostic.Code]int{snapshot.E_SNAPSHOT_MALFORMED: 2},
		},
		"refused, sound, sound": {
			editOnce(t, refusedThenSound, root, `{"key":["p1"],"properties":{"id":"p1"},"provenance":null},`+root),
			map[diagnostic.Code]int{snapshot.E_SNAPSHOT_MALFORMED: 1, graph.E_DUPLICATE_PK: 1},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, l := loadIssues(t, rehashDocument(t, c.doc), s)
			for surface, res := range map[string]diagnostic.Result{"Load": l, "Verify": verifyIssues(t, rehashDocument(t, c.doc), s)} {
				assert.Equal(t, c.want, issueCodes(res), "%s: %s", surface, res)
			}
		})
	}
}

// A record such a root states dangles from nowhere, so the document draws the type's one refusal.
func TestRead_ARootOfAnIneligibleTypeStandsAtItsKey(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s, err := schema.LoadString(ctx, `schema "ineligible"

abstract type Keyless {
	v String
	--> NEEDS (one) Target
}

type Target {
	id String primary
}
`, "ineligible.yammm")
	require.NoError(t, err)
	keyless := mustTypeID(t, s, "Keyless")
	key := immutable.WrapKey([]any{"a"})
	doc := snappartstest.Document(t, s, snapparts.Parts{
		Instances:  []snapparts.Instance{{TypeID: keyless, PrimaryKey: key, Properties: immutable.WrapProperties(map[string]any{"v": "x"})}},
		Unresolved: []snapparts.Unresolved{{SourceType: keyless, SourceKey: key, Relation: "NEEDS", Reason: "absent"}},
	})
	got := verifyIssues(t, rehashDocument(t, doc), s)
	assert.Equal(t, 1, got.Len())
	assert.False(t, got.HasCode(snapshot.E_SNAPSHOT_DANGLING_REFERENCE), "Verify: %s, want the type's one refusal", got)
}

func TestRead_AChildsStatedKeyIsNoRootsAddress(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s, err := schema.LoadString(ctx, `schema "child_key"

part type Item {
	code String primary
}

type Holder {
	id String primary
	*-> ITEMS (_:many) Item
	--> POINTS (_:one) Solid
}

type Solid {
	id String primary
}
`, "child_key.yammm")
	require.NoError(t, err)
	holder, solid := mustTypeID(t, s, "Holder"), mustTypeID(t, s, "Solid")
	key := func(k string) immutable.Key { return immutable.WrapKey([]any{k}) }
	doc := snappartstest.Document(t, s, snapparts.Parts{
		Instances: []snapparts.Instance{{
			TypeID: holder, PrimaryKey: key("h1"), Properties: immutable.WrapProperties(map[string]any{"id": "h1"}),
			Composed: map[string][]snapparts.Instance{"ITEMS": {{
				TypeID: solid, PrimaryKey: key("stored"), Properties: immutable.WrapProperties(map[string]any{"id": "stated"}),
			}}},
		}},
		Edges: []snapparts.Edge{{Relation: "POINTS", SourceType: holder, SourceKey: key("h1"), TargetKey: key("stated")}},
	})
	readErr := snapshot.Verify(ctx, rehashDocument(t, doc), s, snapshot.WithIssueLimit(0))
	assert.ErrorIs(t, readErr, snapshot.E_SNAPSHOT_DANGLING_REFERENCE)
}

// nestedRoot is a Root holding a chain of levels composed children.
func nestedRoot(levels int) map[string]any {
	var below []any
	for range levels {
		link := map[string]any{"code": "c"}
		if below != nil {
			link["next"] = below
		}
		below = []any{link}
	}
	return map[string]any{"id": "r", "next": below}
}

func TestRead_TheComposedDepthBoundIsTheValidators(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s := loadSchema(t, "depth")
	v := instance.NewValidator(s)

	vi, res := diagnostictest.Issues(t, func() (instance.ValidInstance, error) {
		return v.ValidateOne(ctx, "Root", instance.RawInstance{Properties: nestedRoot(instance.MaxComposedDepth)})
	})
	require.NoError(t, diagnostictest.Err(res))
	g := graph.New(s)
	require.NoError(t, g.Add(ctx, vi))
	data := mustMarshal(t, g.Snapshot())
	_, err := snapshot.Unmarshal(ctx, rehashDocument(t, data), s)
	assert.NoError(t, err)
	assert.NoError(t, snapshot.Verify(ctx, rehashDocument(t, data), s))

	_, err = v.ValidateOne(ctx, "Root", instance.RawInstance{Properties: nestedRoot(instance.MaxComposedDepth + 1)})
	require.Error(t, err)
	doc := string(data)
	const leaf = `{"key":["c"],"type":0,"properties":{"code":"c"},"provenance":null}`
	deeper := []byte(editOnce(t, doc, leaf,
		`{"key":["c"],"type":0,"properties":{"code":"c"},"composed":{"NEXT":[`+leaf+`]},"provenance":null}`))
	_, l := loadIssues(t, rehashDocument(t, deeper), s)
	for surface, got := range map[string]diagnostic.Result{"Load": l, "Verify": verifyIssues(t, rehashDocument(t, deeper), s)} {
		assert.Equal(t, 1, got.Len(), "%s: %s", surface, got)
		assert.True(t, got.HasCode(snapshot.E_SNAPSHOT_DEPTH_EXCEEDED), "%s one level past the bound: %s, want one %s", surface, got, snapshot.E_SNAPSHOT_DEPTH_EXCEEDED)
	}
}

// slotCase files one child of type child under relation rel, at depth 1 (under Employee e1) or depth 2 (under
// e2's Badge b2).
type slotCase struct {
	depth      int
	rel, child string
	legal      bool
}

// slotCases crosses every relation name of the parent's type, and an undeclared one, with every part type.
// Only a composition holding its declared target is legal.
func slotCases() []slotCase {
	parts := []string{"Badge", "Note", "Stamp"}
	legal := map[string]string{"BADGES": "Badge", "NOTE": "Note", "STAMPS": "Stamp"}
	var out []slotCase
	for depth, rels := range map[int][]string{
		1: {"BADGES", "NOTE", "WORKS_AT", "NOPE"},
		2: {"STAMPS", "BADGES", "NOPE"},
	} {
		for _, rel := range rels {
			for _, child := range parts {
				out = append(out, slotCase{depth: depth, rel: rel, child: child, legal: legal[rel] == child &&
					(depth == 2) == (rel == "STAMPS")})
			}
		}
	}
	return out
}

func (c slotCase) String() string {
	return fmt.Sprintf("depth%d/%s/%s", c.depth, c.rel, c.child)
}

func partsChild(t *testing.T, s schema.Schema, typeName, code string) snapparts.Instance {
	t.Helper()
	return snapparts.Instance{
		TypeID: mustTypeID(t, s, typeName), PrimaryKey: immutable.WrapKey([]any{code}),
		Properties: immutable.WrapProperties(map[string]any{"code": code}),
	}
}

// slotParts files the case's child in parts. e2 also holds a Note, so every part type is in play.
func slotParts(t *testing.T, s schema.Schema, c slotCase) snapparts.Parts {
	t.Helper()
	emp := mustTypeID(t, s, "Employee")
	child := partsChild(t, s, c.child, "x1")
	e1 := snapparts.Instance{
		TypeID: emp, PrimaryKey: immutable.WrapKey([]any{"e1"}),
		Properties: immutable.WrapProperties(map[string]any{"staff_id": "e1"}),
	}
	b2 := partsChild(t, s, "Badge", "b2")
	if c.depth == 1 {
		e1.Composed = map[string][]snapparts.Instance{c.rel: {child}}
	} else {
		b2.Composed = map[string][]snapparts.Instance{c.rel: {child}}
	}
	e2 := snapparts.Instance{
		TypeID: emp, PrimaryKey: immutable.WrapKey([]any{"e2"}),
		Properties: immutable.WrapProperties(map[string]any{"staff_id": "e2"}),
		Composed: map[string][]snapparts.Instance{
			"BADGES": {b2},
			"NOTE":   {partsChild(t, s, "Note", "n2")},
		},
	}
	return snapparts.Parts{Types: []schema.TypeID{emp}, Instances: []snapparts.Instance{e1, e2}}
}

// slotWireDoc marshals the document every wire case edits: e1 holds Badge x1, and e2 holds Badge b2 with
// Stamp x1.
func slotWireDoc(t *testing.T, s schema.Schema) ([]byte, map[string]int) {
	t.Helper()
	legal := slotParts(t, s, slotCase{depth: 1, rel: "BADGES", child: "Badge"})
	legal.Instances[1].Composed["BADGES"][0].Composed = map[string][]snapparts.Instance{
		"STAMPS": {partsChild(t, s, "Stamp", "x1")},
	}
	built := snappartstest.Loaded(t, s, legal)
	data := mustMarshal(t, built)
	var doc struct {
		Types []struct{ Name string } `json:"types"`
	}
	require.NoError(t, json.Unmarshal(data, &doc))
	rows := map[string]int{}
	for i, e := range doc.Types {
		rows[e.Name] = i
	}
	return data, rows
}

func slotWire(t *testing.T, data []byte, rows map[string]int, c slotCase) []byte {
	t.Helper()
	anchor := fmt.Sprintf(`"composed":{"BADGES":[{"key":["x1"],"type":%d,`, rows["Badge"])
	repl := fmt.Sprintf(`"composed":{%q:[{"key":["x1"],"type":%d,`, c.rel, rows[c.child])
	if c.depth == 2 {
		anchor = fmt.Sprintf(`"STAMPS":[{"key":["x1"],"type":%d,`, rows["Stamp"])
		repl = fmt.Sprintf(`%q:[{"key":["x1"],"type":%d,`, c.rel, rows[c.child])
	}
	return editOnce(t, data, anchor, repl)
}

func TestCompositionSlot_LoadHoldsTheRuleOverTheClass(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "slots")
	data, rows := slotWireDoc(t, s)
	cases := slotCases()
	require.Len(t, cases, 21)
	for _, c := range cases {
		t.Run(c.String(), func(t *testing.T) {
			t.Parallel()
			_, err := snapshot.Unmarshal(t.Context(), slotWire(t, data, rows, c), s, snapshot.WithIntegrityCheck(false))
			assert.Equal(t, c.legal, err == nil)
		})
	}
}

func TestLoad_RefusesTwoSiblingsAtOneKey(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "slots")
	emp := mustTypeID(t, s, "Employee")
	stamps := partsChild(t, s, "Badge", "b1")
	stamps.Composed = map[string][]snapparts.Instance{"STAMPS": {partsChild(t, s, "Stamp", "s1"), partsChild(t, s, "Stamp", "s2")}}
	built := snappartstest.Loaded(t, s, snapparts.Parts{Types: []schema.TypeID{emp}, Instances: []snapparts.Instance{{
		TypeID: emp, PrimaryKey: immutable.WrapKey([]any{"e1"}),
		Properties: immutable.WrapProperties(map[string]any{"staff_id": "e1"}),
		Composed:   map[string][]snapparts.Instance{"BADGES": {stamps, partsChild(t, s, "Badge", "b2")}},
	}}})
	data := mustMarshal(t, built)
	for name, from := range map[string]string{"a root's slot": `"b2"`, "a badge's slot": `"s2"`} {
		doc := strings.ReplaceAll(string(data), from, strings.Replace(from, "2", "1", 1))
		require.NotEqual(t, string(data), doc, "%s %s", name, from)
		for surface, got := range map[string]diagnostic.Result{
			"Load": func() diagnostic.Result {
				_, r := loadIssues(t, doc, s, snapshot.WithIntegrityCheck(false))
				return r
			}(),
			"Verify": verifyIssues(t, doc, s, snapshot.WithIntegrityCheck(false)),
		} {
			assert.True(t, got.HasCode(instance.E_DUPLICATE_COMPOSED_PK), "%s, %s: %s, want E_DUPLICATE_COMPOSED_PK", name, surface, got)
		}
	}
}

// The child is of the association's own target type, so the relation's kind alone refuses it.
func TestRead_RefusesAChildUnderAnAssociationName(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "slots")
	employee, company := mustTypeID(t, s, "Employee"), mustTypeID(t, s, "Company")
	doc := snappartstest.Document(t, s, snapparts.Parts{Instances: []snapparts.Instance{{
		TypeID: employee, PrimaryKey: immutable.WrapKey([]any{"e1"}),
		Properties: immutable.WrapProperties(map[string]any{"staff_id": "e1"}),
		Composed: map[string][]snapparts.Instance{"WORKS_AT": {{
			TypeID: company, PrimaryKey: immutable.WrapKey([]any{"c1"}),
			Properties: immutable.WrapProperties(map[string]any{"id": "c1"}),
		}}},
	}}})
	_, l := loadIssues(t, doc, s)
	for surface, res := range map[string]diagnostic.Result{"Load": l, "Verify": verifyIssues(t, doc, s)} {
		assert.Equal(t, 1, res.Len(), "%s: %s", surface, res)
		assert.True(t, res.HasCode(snapshot.E_SNAPSHOT_INVALID_COMPOSED), "%s: %s, want one %s", surface, res, snapshot.E_SNAPSHOT_INVALID_COMPOSED)
	}
}

const declaredNamesSchema = `schema "names"

type Target {
	key String primary
}

abstract type Base {
	id String primary
	note String
	--> OWNER (_:many) Target {
		since String
	}
}

type Holder extends Base {
	*-> PIECES (_:many) Piece
}

part type Piece {
	label String
}
`

// declaredNamesDocument is a clean .ys that holds, at every position that stores a name, a marker an
// undeclared name can be spliced beside.
func declaredNamesDocument(t *testing.T) (schema.Schema, string) {
	t.Helper()
	s, err := schema.LoadString(t.Context(), declaredNamesSchema, "names.yammm")
	require.NoError(t, err)
	holderT, _ := s.Type("Holder")
	targetT, _ := s.Type("Target")
	pieceT, _ := s.Type("Piece")
	hk := immutable.WrapKey([]any{"h1"})
	snap := snappartstest.Loaded(t, s, snapparts.Parts{
		Types: []schema.TypeID{holderT.ID(), targetT.ID()},
		Instances: []snapparts.Instance{
			{
				TypeID: targetT.ID(), PrimaryKey: immutable.WrapKey([]any{"t1"}),
				Properties: immutable.WrapProperties(map[string]any{"key": "t1"}),
			},
			{
				TypeID: holderT.ID(), PrimaryKey: hk,
				Properties: immutable.WrapProperties(map[string]any{"id": "h1", "note": "ROOT"}),
				Composed: map[string][]snapparts.Instance{"PIECES": {{
					TypeID:     pieceT.ID(),
					Properties: immutable.WrapProperties(map[string]any{"label": "CHILD"}),
				}}},
			},
		},
		Edges: []snapparts.Edge{{
			Relation: "OWNER", SourceType: holderT.ID(), SourceKey: hk,
			TargetKey:  immutable.WrapKey([]any{"t1"}),
			Properties: immutable.WrapProperties(map[string]any{"since": "EDGE"}),
		}},
		Duplicates: []snapparts.Instance{{
			TypeID: holderT.ID(), PrimaryKey: hk,
			Properties: immutable.WrapProperties(map[string]any{"id": "h1", "note": "DUP"}),
		}},
		Unresolved: []snapparts.Unresolved{{
			SourceType: holderT.ID(), SourceKey: hk, Relation: "OWNER",
			TargetKey: immutable.WrapKey([]any{"t9"}), Reason: "target_missing",
			Properties: immutable.WrapProperties(map[string]any{"since": "UNRES"}),
		}},
	})
	data := mustMarshal(t, snap)
	return s, string(data)
}

func TestLoad_RefusesAnUndeclaredNameAtEveryPosition(t *testing.T) {
	t.Parallel()
	s, clean := declaredNamesDocument(t)
	markers := []string{`"note":"ROOT"`, `"label":"CHILD"`, `"since":"EDGE"`, `"note":"DUP"`, `"since":"UNRES"`}
	for _, m := range markers {
		require.Equal(t, 1, strings.Count(clean, m), m)
	}
	for mask := range 1 << len(markers) {
		doc, want := clean, 0
		for i, m := range markers {
			if mask&(1<<i) != 0 {
				doc = editOnce(t, doc, m, m+`,"ghost":"x"`)
				want++
			}
		}
		loaded, lres := loadIssues(t, doc, s, snapshot.WithIntegrityCheck(false))
		vres := verifyIssues(t, doc, s, snapshot.WithIntegrityCheck(false))
		for label, r := range map[string]diagnostic.Result{"Load": lres, "Verify": vres} {
			got := 0
			for issue := range r.Issues() {
				if issue.Code() == snapshot.E_SNAPSHOT_MALFORMED && strings.Contains(issue.Message(), `"ghost"`) {
					got++
				}
			}
			require.Equal(t, want, got, "fields %b, %s: %s", mask, label, r)
			require.Equal(t, want == 0, diagnostictest.Err(r) == nil, "fields %b, %s: %s", mask, label, r)
		}
		require.Equal(t, want > 0, loaded.IsZero(), "fields %b", mask)
	}
}

// Marshal writes no empty list, so the entry's name is its one fact.
func TestRead_AnEmptyEdgeListIsHeldToItsName(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "rd")
	doc := readerDoc(t, s,
		map[string]any{"$type": "Company", "id": "c1"},
		map[string]any{"$type": "Person", "id": "p0"},
		map[string]any{"$type": "Person", "id": "p1", "boss": map[string]any{"_target_id": "p0"}, "works_at": map[string]any{"_target_id": "c1"}},
	)
	for name, c := range map[string]struct {
		list    string
		refused bool
	}{
		"an empty list under an undeclared name":     {`"BOGUS":[]`, true},
		"a null list under an undeclared name":       {`"BOGUS":null`, true},
		"an empty list under a declared association": {`"FRIENDS":[]`, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			edited := []byte(editOnce(t, doc, `"edges":{"BOSS"`, `"edges":{`+c.list+`,"BOSS"`))
			_, plain := loadIssues(t, rehashDocument(t, edited), s)
			_, warn := loadIssues(t, rehashDocument(t, edited), s, snapshot.WithRevalidation(diagnostic.Warning))
			_, fail := loadIssues(t, rehashDocument(t, edited), s, snapshot.WithRevalidation(diagnostic.Error))
			for surface, res := range map[string]diagnostic.Result{
				"Load": plain, "Load, revalidating at Warning": warn, "Load, revalidating at Error": fail,
				"Verify, revalidating at Error": verifyIssues(t, rehashDocument(t, edited), s, snapshot.WithRevalidation(diagnostic.Error)),
			} {
				failures := sbJudged(res)
				if !c.refused {
					assert.Zero(t, failures, "%s: %s", surface, res)
					continue
				}
				assert.Equal(t, 1, failures, "%s: %s", surface, res)
				assert.True(t, drew(res, snapshot.E_GRAPH_UNKNOWN_RELATION, `"BOGUS"`), "%s: %s", surface, res)
			}
		})
	}
}

const partKeySchema = `schema "partkey"

type Doc {
	id String primary
	*-> LINES (_:many) Line
	*-> NOTE (_:one) Note
	*-> KLINES (_:many) KLine
}

part type Line {
	label String
	*-> SUBS (_:many) Sub
}

part type Note {
	text String
}

part type Sub {
	n Integer
}

part type KLine {
	k String primary
}
`

// partKeyShape is one place a part sits under a Doc root.
type partKeyShape struct {
	name  string
	path  []string
	types []string
	keyed bool
}

var partKeyShapes = []partKeyShape{
	{"a keyless (many) part", []string{"LINES"}, []string{"Line"}, false},
	{"a keyless (one) part", []string{"NOTE"}, []string{"Note"}, false},
	{"a keyless part under a keyless part", []string{"LINES", "SUBS"}, []string{"Line", "Sub"}, false},
	{"a keyed (many) part", []string{"KLINES"}, []string{"KLine"}, true},
}

// partKeyCase is one key a document states for a part, and whether graph.ParseKey reads it back.
type partKeyCase struct {
	name       string
	components []any
	readable   bool
}

var partKeyCases = []partKeyCase{
	{"no component", nil, true},
	{"a string", []any{"x"}, true},
	{"an integer", []any{int64(7)}, true},
	{"a fraction", []any{1.5}, true},
	{"a whole float, which a key spells as the integer", []any{float64(5)}, false},
	{"a bool", []any{true}, true},
	{"a null", []any{nil}, true},
	{"two scalars", []any{"a", int64(1)}, true},
	{"a JSON number", []any{json.Number("12")}, true},
	{"a JSON number past int64", []any{json.Number("12345678901234567890")}, false},
	{"a negative zero, which reads back as 0", []any{math.Copysign(0, -1)}, false},
	{"a list", []any{[]any{"x"}}, false},
	{"an empty list", []any{[]any{}}, false},
	{"a map", []any{map[string]any{"a": int64(1)}}, false},
	{"a number no float64 holds", []any{json.Number("1e400")}, false},
	{"a list after a scalar", []any{"a", []any{"x"}}, false},
}

// applies reports whether the shape's type can take the case: a keyed part's key is one non-null component.
func (c partKeyCase) applies(shape partKeyShape) bool {
	return !shape.keyed || (len(c.components) == 1 && c.components[0] != nil)
}

func partKeyProps(typ string, key []any) immutable.Properties {
	switch typ {
	case "KLine":
		return immutable.WrapProperties(map[string]any{"k": key[0]})
	case "Line":
		return immutable.WrapProperties(map[string]any{"label": "l"})
	case "Note":
		return immutable.WrapProperties(map[string]any{"text": "t"})
	default:
		return immutable.WrapProperties(map[string]any{"n": int64(1)})
	}
}

// validatorStates reports whether a validator can build the case's key at the shape.
func (c partKeyCase) validatorStates(shape partKeyShape) bool {
	if !shape.keyed {
		return len(c.components) == 0
	}
	s, ok := c.components[0].(string)
	return ok && utf8.ValidString(s)
}

// partKeyInput returns the shape's chain as a validator's input, the case's key on the deepest part.
func partKeyInput(shape partKeyShape, key []any, depth int) map[string]any {
	name := shape.types[depth]
	input := partKeyProps(name, key).Clone()
	if depth < len(shape.types)-1 {
		input[strings.ToLower(shape.path[depth+1])] = []any{partKeyInput(shape, key, depth+1)}
	}
	return input
}

// partKeyParts returns the shape's chain as a document's parts, the case's key on the deepest part.
func partKeyParts(t *testing.T, s schema.Schema, shape partKeyShape, key []any, depth int) snapparts.Instance {
	t.Helper()
	typ, _ := s.Type(shape.types[depth])
	if depth == len(shape.types)-1 {
		return snapparts.Instance{TypeID: typ.ID(), PrimaryKey: immutable.WrapKey(key), Properties: partKeyProps(typ.Name(), key)}
	}
	return snapparts.Instance{
		TypeID: typ.ID(), PrimaryKey: immutable.WrapKey(nil), Properties: partKeyProps(typ.Name(), nil),
		Composed: map[string][]snapparts.Instance{shape.path[depth+1]: {partKeyParts(t, s, shape, key, depth+1)}},
	}
}

// partKeyStoredKeys returns every stored key of snap, at every depth.
func partKeyStoredKeys(snap graph.Snapshot) []immutable.Key {
	var keys []immutable.Key
	var walk func(graph.Instance)
	walk = func(inst graph.Instance) {
		keys = append(keys, inst.PrimaryKey())
		for _, rel := range inst.ComposedRelations() {
			for child := range inst.Composed(rel) {
				walk(child)
			}
		}
	}
	for inst := range snap.Instances() {
		walk(inst)
	}
	return keys
}

// Every snapshot Graph.Add or the reader builds is one Marshal writes and Load reads.
func TestPartKey_EverySnapshotLoadsBack(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s, loadErr := schema.LoadString(ctx, partKeySchema, "partkey.yammm")
	require.NoError(t, loadErr)
	docT, _ := s.Type("Doc")
	docKey := immutable.WrapKey([]any{"d1"})
	docProps := immutable.WrapProperties(map[string]any{"id": "d1"})

	type built struct {
		snap graph.Snapshot
		res  diagnostic.Result
	}
	builders := map[string]func(partKeyShape, []any) built{
		"Graph.Add": func(shape partKeyShape, key []any) built {
			doc := schematest.Valid(t, s, "Doc", map[string]any{
				"id": "d1", strings.ToLower(shape.path[0]): []any{partKeyInput(shape, key, 0)},
			})
			g := graph.New(s)
			r := diagnostictest.Failures(t, g.Add(ctx, doc))
			return built{g.Snapshot(), r}
		},
		"snapshot.Load": func(shape partKeyShape, key []any) built {
			snap, r := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (graph.Snapshot, error) {
				return snapshot.Unmarshal(ctx, snappartstest.Document(t, s, snapparts.Parts{
					Types: []schema.TypeID{docT.ID()},
					Instances: []snapparts.Instance{{
						TypeID: docT.ID(), PrimaryKey: docKey, Properties: docProps,
						Composed: map[string][]snapparts.Instance{shape.path[0]: {partKeyParts(t, s, shape, key, 0)}},
					}},
				}), s, snapshot.WithWarnings(warn))
			})
			return built{snap, r}
		},
	}

	accepted, refused := 0, 0
	for name, build := range builders {
		for _, shape := range partKeyShapes {
			for _, kc := range partKeyCases {
				if !kc.applies(shape) || (name == "Graph.Add" && !kc.validatorStates(shape)) {
					continue
				}
				at := name + ", " + shape.name + ", " + kc.name
				held := kc.readable && kc.validatorStates(shape)
				b := build(shape, kc.components)
				if diagnostictest.Err(b.res) != nil {
					refused++
					assert.False(t, held, "%s: refused a key its part can hold: %s", at, b.res)
					assert.True(t, b.res.HasCode(snapshot.E_SNAPSHOT_MALFORMED), "%s: %s, want %s", at, b.res, snapshot.E_SNAPSHOT_MALFORMED)
					continue
				}
				accepted++
				assert.True(t, held, "%s: accepted a key its part cannot hold", at)
				snaps := map[string]graph.Snapshot{name: b.snap}
				snaps["NewFromSnapshot of "+name] = graph.NewFromSnapshot(b.snap).Snapshot()
				for from, snap := range snaps {
					data, readErr := snapshot.Marshal(ctx, snap)
					require.NoError(t, readErr, "%s: Marshal of the %s snapshot", at, from)
					loaded, readErr2 := snapshot.Unmarshal(ctx, data, s)
					require.NoError(t, readErr2, "%s: Load refused what Marshal wrote from the %s snapshot", at, from)
					for _, k := range partKeyStoredKeys(loaded) {
						_, err := graph.ParseKey(k.String())
						require.NoError(t, err, "%s %s", at, k)
					}
				}
			}
		}
	}
	require.NotZero(t, accepted)
	require.NotZero(t, refused)
}

// A keyless abstract type is keyless.
func TestReader_JudgesARootTypeInAddsOrder(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadString(t.Context(), "schema \"o\"\n\nabstract type A {\n\tname String\n}\n\ntype B {\n\tid String primary\n}\n", "o.yammm")
	require.NoError(t, err)
	doc := readerDoc(t, s, map[string]any{"$type": "B", "id": "b1"})
	got := readBoth(t, s, editOnce(t, doc, `"name":"B"`, `"name":"A"`))
	requireReaderRule(t, "a keyless abstract type", got, snapshot.E_SNAPSHOT_INVALID_ROOT, "which has no primary key")
	for surface, res := range got {
		assert.NotContains(t, res.String(), "is abstract", surface)
	}
}

func TestRead_RefusesAnUndeclaredPropertyAtAGrandchild(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadString(t.Context(), `schema "accounts"

part type Card {
	last4 String primary
}

part type Account {
	number String primary
	*-> CARDS (_:many) Card
}

type Holder {
	id String primary
	*-> ACCOUNTS (_:many) Account
}
`, "accounts.yammm")
	require.NoError(t, err)
	key := func(k string) immutable.Key { return immutable.WrapKey([]any{k}) }
	doc := snappartstest.Document(t, s, snapparts.Parts{Instances: []snapparts.Instance{{
		TypeID:     mustTypeID(t, s, "Holder"),
		PrimaryKey: key("h"),
		Properties: immutable.WrapProperties(map[string]any{"id": "h"}),
		Composed: map[string][]snapparts.Instance{"ACCOUNTS": {{
			TypeID:     mustTypeID(t, s, "Account"),
			PrimaryKey: key("a"),
			Properties: immutable.WrapProperties(map[string]any{"number": "a"}),
			Composed: map[string][]snapparts.Instance{"CARDS": {{
				TypeID:     mustTypeID(t, s, "Card"),
				PrimaryKey: key("c"),
				Properties: immutable.WrapProperties(map[string]any{"last4": "c", "ghost": "x"}),
			}}},
		}}},
	}}})
	requireReadersRefuse(t, doc, s, snapshot.E_SNAPSHOT_MALFORMED)
}

// holderWithCard is Holder h1 holding the part Card 4242.
func holderWithCard(holder, card schema.TypeID) snapparts.Instance {
	return snapparts.Instance{
		TypeID:     holder,
		PrimaryKey: immutable.WrapKey([]any{"h1"}),
		Properties: immutable.WrapProperties(map[string]any{"id": "h1"}),
		Composed: map[string][]snapparts.Instance{"CARDS": {{
			TypeID:     card,
			PrimaryKey: immutable.WrapKey([]any{"4242"}),
			Properties: immutable.WrapProperties(map[string]any{"last4": "4242"}),
		}}},
	}
}

// This library writes no such document, but a foreign writer can.
func TestRootGroup_LoadRefusesIneligibleTypes(t *testing.T) {
	ctx := t.Context()
	s := loadSchema(t, "v")
	holder, card := mustTypeID(t, s, "Holder"), mustTypeID(t, s, "Card")
	built := snappartstest.Loaded(t, s, snapparts.Parts{
		Types:     []schema.TypeID{holder},
		Instances: []snapparts.Instance{holderWithCard(holder, card)},
	})
	data := mustMarshal(t, built)
	const holderGroup = `"instances":[{"type":1,`
	doc := editOnce(t, string(data), holderGroup, `"instances":[{"type":0,`)
	_, readErr := snapshot.Unmarshal(ctx, []byte(doc), s, snapshot.WithIntegrityCheck(false))
	require.ErrorIs(t, readErr, snapshot.E_SNAPSHOT_INVALID_ROOT)

	for _, id := range []schema.TypeID{card, mustTypeID(t, s, "Base")} {
		for shape, parts := range map[string]snapparts.Parts{
			"denoted": {Types: []schema.TypeID{id}},
			"populated": {Instances: []snapparts.Instance{{
				TypeID: id, PrimaryKey: immutable.WrapKey([]any{"x"}),
				Properties: immutable.WrapProperties(map[string]any{"id": "x"}),
			}}},
		} {
			_, err := snapshot.Unmarshal(ctx, snappartstest.Document(t, s, parts), s)
			assert.ErrorIs(t, err, snapshot.E_SNAPSHOT_INVALID_ROOT, "%s %s", id, shape)
		}
	}
}

func TestRead_ARefusedUnitStatesItsCanonicalAddress(t *testing.T) {
	t.Parallel()
	s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.LoadString(t.Context(), `schema "ts"

type Ev {
	at Timestamp primary
}

type Watcher {
	id String primary
	--> SEES (_:many) Ev
}
`, "ts.yammm", schema.WithWarnings(warn))
	})
	require.NoError(t, diagnostictest.Err(res))
	v := instance.NewValidator(s)
	g := graph.New(s)
	for _, raw := range []struct {
		typ   string
		props map[string]any
	}{
		{"Ev", map[string]any{"at": "2020-01-01T00:00:00Z"}},
		{"Ev", map[string]any{"at": "2021-01-01T00:00:00Z"}},
		{"Watcher", map[string]any{"id": "w1", "sees": []any{
			map[string]any{"_target_at": "2020-01-01T00:00:00Z"},
			map[string]any{"_target_at": "2021-01-01T00:00:00Z"},
		}}},
	} {
		vi, err := v.ValidateOne(t.Context(), raw.typ, instance.RawInstance{Properties: raw.props})
		require.NoError(t, err, raw.typ)
		require.NoError(t, g.Add(t.Context(), vi), raw.typ)
	}
	data := mustMarshal(t, g.Snapshot())
	doc := string(data)
	const (
		ev20 = `{"key":["2020-01-01T00:00:00Z"],"properties":{"at":"2020-01-01T00:00:00Z"},"provenance":null}`
		ev21 = `{"key":["2021-01-01T00:00:00Z"],"properties":{"at":"2021-01-01T00:00:00Z"},"provenance":null}`
		// A refused group's root whose stored key and key property spell its instant another way.
		ev20b = `{"key":["2020-01-01T00:00:00+00:00"],"properties":{"at":"2020-01-01T00:00:00+00:00"},"provenance":null}`
	)
	group := fmt.Sprintf(`{"type":%d,"items":[`, tableRow(t, doc, "Ev"))
	for name, edit := range map[string][2]string{
		"a root whose property spells its key another way": {ev20, `{"key":["1999-01-01T00:00:00Z"],"properties":{"at":"2020-01-01T00:00:00+00:00"},"provenance":null}`},
		"a root of a group that repeats a row":             {group + ev20 + `,` + ev21 + `]}`, group + ev21 + `]},` + group + ev20b + `]}`},
		"a root of a group with no row":                    {group + ev20 + `,` + ev21 + `]}`, group + ev21 + `]},{"type":null,"items":[` + ev20b + `]}`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			res := verifyIssues(t, rehashDocument(t, editOnce(t, doc, edit[0], edit[1])), s, snapshot.WithIssueLimit(0))
			assert.Equal(t, 1, failureCount(res), "%s", res)
		})
	}
}

// Two children at one key past the limit are no duplicate.
func TestRead_ChildrenPastTheDepthLimitCompareNoKeys(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "depth")
	vi, res := diagnostictest.Issues(t, func() (instance.ValidInstance, error) {
		return instance.NewValidator(s).ValidateOne(t.Context(), "Root", instance.RawInstance{Properties: map[string]any{
			"id": "r1", "next": []any{map[string]any{"code": "a"}},
		}})
	})
	require.NoError(t, diagnostictest.Err(res))
	g := graph.New(s)
	require.NoError(t, g.Add(t.Context(), vi))
	data := mustMarshal(t, g.Snapshot())
	doc := string(data)
	const leaf = `{"key":["a"],"type":0,"properties":{"code":"a"},"provenance":null}`
	var b strings.Builder
	for range instance.MaxComposedDepth {
		b.WriteString(`{"key":["a"],"type":0,"properties":{"code":"a"},"composed":{"NEXT":[`)
	}
	b.WriteString(leaf + "," + leaf)
	for range instance.MaxComposedDepth {
		b.WriteString(`]},"provenance":null}`)
	}
	res = verifyIssues(t, rehashDocument(t, editOnce(t, doc, leaf, b.String())), s, snapshot.WithIssueLimit(0))
	require.NotZero(t, res.Len(), "a tree past the depth limit is accepted")
	for issue := range res.Issues() {
		assert.Equal(t, snapshot.E_SNAPSHOT_DEPTH_EXCEEDED, issue.Code(), "%s", res)
	}
}

// A root whose stored key was edited states its old address in its key property.
func TestRead_ARootWhoseKeyIsRefusedStillStandsAtItsAddress(t *testing.T) {
	t.Parallel()
	s, doc := singleBreakDoc(t)
	for name, c := range map[string]struct{ from, to string }{
		"a referenced Company's key property":         {sbC2, strings.Replace(sbC2, `{"id":"c2"}`, `{"id":"cx"}`, 1)},
		"a Person with edges and records":             {sbP2, strings.Replace(sbP2, `{"id":"p2"}`, `{"id":"px"}`, 1)},
		"a Person with no key property":               {sbP2, strings.Replace(sbP2, `{"id":"p2"}`, `{}`, 1)},
		"an Order with composed children":             {sbO1, strings.Replace(sbO1, `{"id":"o1"}`, `{"id":"ox"}`, 1)},
		"a Person's stored key, its references stale": {sbP2, strings.Replace(sbP2, `["p2"]`, `["pz"]`, 1)},
		// p9 is the target of p2's MENTOR record, and a root whose key is refused is none graph.Graph.Add holds.
		"a root at a record's target whose key is refused": {sbLastOrder, sbLastOrder + `{"key":["p9"],"properties":{"id":"px"},"provenance":null},`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			edited := []byte(editOnce(t, doc, c.from, c.to))
			res := verifyIssues(t, rehashDocument(t, edited), s, snapshot.WithIssueLimit(0))
			assert.Equal(t, 1, failureCount(res), "%s", res)
			assert.Contains(t, res.String(), "stores key")
		})
	}
}

func TestRead_AnUndeclaredNameStoredNullIsRefused(t *testing.T) {
	t.Parallel()
	s, doc := storedNullDoc(t)
	for _, c := range []struct{ name, from, to, phrase string }{
		{"an instance's property", `"s":"x"`, `"s":"x","zzz":null`, `holds property "zzz", which its type does not declare`},
		{"an edge's property", `"w":"y"`, `"w":"y","qq":null`, `"qq"`},
	} {
		requireReaderRule(t, c.name, readBoth(t, s, editOnce(t, doc, c.from, c.to)), snapshot.E_SNAPSHOT_MALFORMED, c.phrase)
	}
}

// It owes no required association and is in no (one) count. A break its records show by themselves stays its
// own.
func TestRead_ARootOfAnIneligibleTypeDrawsNoRequiredAndNoOneRule(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "rl")
	g := graph.New(s)
	vi, res := diagnostictest.Issues(t, func() (instance.ValidInstance, error) {
		return instance.NewValidator(s).ValidateOne(t.Context(), "Company", instance.RawInstance{Properties: map[string]any{"id": "c1"}})
	})
	require.NoError(t, diagnostictest.Err(res))
	assert.NoError(t, g.Add(t.Context(), vi))
	data := mustMarshal(t, g.Snapshot())
	doc := string(data)
	doc = editOnce(t, doc, `"types":[{"schema":"rl","name":"Company"}]`, `"types":[{"schema":"rl","name":"Base"},{"schema":"rl","name":"Company"}]`)
	doc = editOnce(t, doc, `{"type":0,"items":[{"key":["c1"]`, `{"type":1,"items":[{"key":["c1"]`)
	const absent = `{"source_type":0,"source_key":["b1"],"relation":"OWNER","target_type":1,"target_key":null,"required":true,"reason":"absent"}`
	const optional = `{"source_type":0,"source_key":["b1"],"relation":"PATRON","target_type":1,"target_key":null,"required":false,"reason":"absent"}`
	root := func(edges string) [2]string {
		return [2]string{`"instances":[`, `"instances":[{"type":0,"items":[{"key":["b1"],"properties":{"id":"b1"},` + edges + `"provenance":null}]},`}
	}
	for _, c := range []struct {
		name  string
		edits [][2]string
		want  int
	}{
		{"holding nothing under a required association", [][2]string{root(``)}, 1},
		{"holding two edges under a (one) association", [][2]string{root(`"edges":{"OWNER":[{"target_type":1,"target_key":["c1"],"properties":{}},{"target_type":1,"target_key":["c1"],"properties":{}}]},`)}, 1},
		{"holding two absent records", [][2]string{root(``), {sbUnresolved, sbUnresolved + absent + `,` + absent}}, 1},
		{"holding an absent record under an optional association", [][2]string{root(``), {sbUnresolved, sbUnresolved + optional}}, 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			edited := doc
			for _, e := range c.edits {
				edited = editOnce(t, edited, e[0], e[1])
			}
			read := verifyIssues(t, rehashDocument(t, edited), s, snapshot.WithIssueLimit(0))
			assert.Equal(t, c.want, failureCount(read))
			assert.True(t, read.HasCode(snapshot.E_SNAPSHOT_INVALID_ROOT), "the reader draws %d issues, want %d: %s", failureCount(read), c.want, read)
		})
	}
}

// Its key is read for its address before the key rule refuses it.
func TestRead_ARootOfATypeThatCannotHoldOneNamesItsKeyAsSpelled(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "rl")
	g := graph.New(s)
	data := mustMarshal(t, g.Snapshot())
	doc := string(data)
	doc = editOnce(t, doc, `"types":[]`, `"types":[{"schema":"rl","name":"Base"}]`)
	doc = editOnce(t, doc, `"instances":[]`, `"instances":[{"type":0,"items":[{"key":[[1.0]],"properties":{"id":"b1"},"provenance":null}]}]`)
	read := verifyIssues(t, rehashDocument(t, doc), s, snapshot.WithIssueLimit(0))
	assert.Contains(t, read.String(), `stores key [[1.0]], whose component 0`)
}
