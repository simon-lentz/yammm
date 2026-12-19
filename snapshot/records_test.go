package snapshot_test

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/schematest"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/snapshot"
)

const readerFactsSchema = `schema "facts"

type Company {
	id String primary
}

type Employee {
	id String primary
	--> WORKS_AT (one) Company
	--> KNOWS (_:many) Company
	--> AUDITS (one:many) Company
}

type Order {
	id String primary
	*-> LINES (many) Line
	*-> TAGS (many) Tag
}

part type Line {
	note String
}

part type Tag {
	code String primary
}
`

// readerFactsDoc marshals Companies c1 and o1, the second sharing Order o1's key, Employee e1 with an edge to
// c1 under WORKS_AT and AUDITS, and Order o1 with one keyless Line and the Tags t1 and t2.
func readerFactsDoc(t *testing.T) (schema.Schema, string) {
	t.Helper()
	s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadString(t.Context(), readerFactsSchema, "facts.yammm", schema.WithWarnings(warn))
	})
	require.NoError(t, diagtest.Err(res))
	to := map[string]any{"_target_id": "c1"}
	g := graph.New(s)
	for _, r := range []diag.Result{
		diagtest.Failures(t, g.Add(t.Context(), schematest.Valid(t, s, "Company", map[string]any{"id": "c1"}))),
		diagtest.Failures(t, g.Add(t.Context(), schematest.Valid(t, s, "Company", map[string]any{"id": "o1"}))),
		diagtest.Failures(t, g.Add(t.Context(), schematest.Valid(t, s, "Employee", map[string]any{"id": "e1", "works_at": to, "audits": []any{to}}))),
		diagtest.Failures(t, g.Add(t.Context(), schematest.Valid(t, s, "Order", map[string]any{
			"id":    "o1",
			"lines": []any{map[string]any{"note": "a"}},
			"tags":  []any{map[string]any{"code": "t1"}, map[string]any{"code": "t2"}},
		}))),
	} {
		require.NoError(t, diagtest.Err(r))
	}
	data, res := diagtest.Issues(t, func() ([]byte, error) {
		return snapshot.Marshal(t.Context(), g.Snapshot())
	})
	require.NoError(t, diagtest.Err(res))
	return s, string(data)
}

// applyReaderEdits applies each edit once, and reads {Company} and so on in it as the number of that table row.
func applyReaderEdits(t *testing.T, doc string, edits [][2]string) string {
	t.Helper()
	var pairs []string
	for _, name := range []string{"Company", "Employee", "Order", "Line", "Tag"} {
		pairs = append(pairs, "{"+name+"}", strconv.Itoa(tableRow(t, doc, name)))
	}
	rows := strings.NewReplacer(pairs...)
	for _, e := range edits {
		doc = editOnce(t, doc, rows.Replace(e[0]), rows.Replace(e[1]))
	}
	return doc
}

const (
	worksAtEdge = `,"WORKS_AT":[{"target_type":{Company},"target_key":["c1"],"properties":{}}]`
	auditsEdge  = `"AUDITS":[{"target_type":{Company},"target_key":["c1"],"properties":{}}],`
	noRecords   = `"unresolved":[]`
	noDuplicate = `"duplicates":[]`
)

func unresolvedAt(relation, reason string, required bool, targetKey string) string {
	return fmt.Sprintf(`{"source_type":{Employee},"source_key":["e1"],"relation":%q,"target_type":{Company},"target_key":%s,"required":%t,"reason":%q}`,
		relation, targetKey, required, reason)
}

func records(rs ...string) [2]string {
	return [2]string{noRecords, `"unresolved":[` + strings.Join(rs, ",") + `]`}
}

func TestLoad_HoldsRecordsToTheFactsAddDerivesThemBy(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		edits [][2]string
		want  string
	}{
		{
			"a required association with no record",
			[][2]string{{worksAtEdge, ""}},
			`holds no edge and no record under the required association "WORKS_AT"`,
		},
		{
			"an absent record under an optional association",
			[][2]string{records(unresolvedAt("KNOWS", "absent", false, "null"))},
			`states reason "absent" under "KNOWS"`,
		},
		{
			"an empty record beside an edge",
			[][2]string{records(unresolvedAt("AUDITS", "empty", true, "null"))},
			`holds an empty record beside another record`,
		},
		{
			"two absent records in one association",
			[][2]string{
				{auditsEdge, ""},
				records(unresolvedAt("AUDITS", "absent", true, "null"), unresolvedAt("AUDITS", "absent", true, "null")),
			},
			`holds an absent record beside another record`,
		},
		{
			"a target_missing record naming a target a root holds",
			[][2]string{records(unresolvedAt("KNOWS", "target_missing", false, `["c1"]`))},
			`names target`,
		},
		{
			"a duplicate whose conflict is another type's root at its key",
			[][2]string{{
				noDuplicate,
				`"duplicates":[{"type":{Order},"key":["o1"],"instance":{"key":["o1"],"properties":{"id":"o1"},"provenance":null},"conflict":{"type":{Company},"key":["o1"]}}]`,
			}},
			`a duplicate's conflict is the root at its own type and key`,
		},
		{
			"a duplicate whose conflict is another root",
			[][2]string{{
				noDuplicate,
				`"duplicates":[{"type":{Company},"key":["c1"],"instance":{"key":["c1"],"properties":{"id":"c1"},"provenance":null},"conflict":{"type":{Employee},"key":["e1"]}}]`,
			}},
			`a duplicate's conflict is the root at its own type and key`,
		},
		{
			"a part type's duplicate under the parent v0.21.1 writes",
			[][2]string{{
				noDuplicate,
				`"duplicates":[{"type":{Tag},"key":["t1"],"instance":{"key":["t1"],"properties":{"code":"t1"},"provenance":null},"conflict":{"type":{Tag},"key":["t1"]},"parent_type":{Order},"parent_key":["o1"],"relation":"TAGS"}]`,
			}},
			`states a parent or a relation`,
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			s, doc := readerFactsDoc(t)
			edited := applyReaderEdits(t, doc, c.edits)
			g, res := diagtest.Capture(t, func(warn func(diag.Issue)) (graph.Snapshot, error) {
				return snapshot.Unmarshal(t.Context(), []byte(edited), s, snapshot.WithIntegrityCheck(false), snapshot.WithWarnings(warn))
			})
			assert.True(t, g.IsZero(), "Load returned a graph Add could not build")
			assert.Equal(t, map[diag.Code]int{diag.E_SNAPSHOT_MALFORMED: 1}, errorCodes(res), "%s", res)
			assert.Contains(t, res.String(), c.want)
		})
	}
}

func TestLoad_AcceptsEachRecordAddMakes(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		edits [][2]string
	}{
		{"the document as written", nil},
		{"an absent record under a required (one)", [][2]string{
			{worksAtEdge, ""},
			records(unresolvedAt("WORKS_AT", "absent", true, "null")),
		}},
		{"an empty record under a required (many)", [][2]string{
			{auditsEdge, ""},
			records(unresolvedAt("AUDITS", "empty", true, "null")),
		}},
		{"a target_missing record beside an edge", [][2]string{records(unresolvedAt("AUDITS", "target_missing", true, `["c9"]`))}},
		{"a duplicate at its own type and key", [][2]string{{
			noDuplicate,
			`"duplicates":[{"type":{Company},"key":["c1"],"instance":{"key":["c1"],"properties":{"id":"c1"},"provenance":null},"conflict":{"type":{Company},"key":["c1"]}}]`,
		}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			s, doc := readerFactsDoc(t)
			edited := applyReaderEdits(t, doc, c.edits)
			_, err := snapshot.Unmarshal(t.Context(), []byte(edited), s, snapshot.WithIntegrityCheck(false))
			assert.NoError(t, err, edited)
		})
	}
}

func TestVerify_ReportsAStandingAloneBreakOncePerSlot(t *testing.T) {
	t.Parallel()
	s, doc := readerFactsDoc(t)
	absent := unresolvedAt("AUDITS", "absent", true, "null")
	edited := applyReaderEdits(t, doc, [][2]string{{auditsEdge, ""}, records(absent, absent, absent)})
	res := verifyEvery(t, s, edited)
	assert.Equal(t, map[diag.Code]int{diag.E_SNAPSHOT_MALFORMED: 1}, errorCodes(res), "%s", res)
	assert.Contains(t, res.String(), "beside another record")
}

// stampsSchema keys Clerk by a Timestamp, so one key has several spellings, and gives it an inherited
// required association.
const stampsSchema = `schema "stamps"

type Slot {
	id String primary
}

abstract type Base {
	--> BOOKS (one) Slot
	--> SEES (_:many) Clerk
}

type Clerk extends Base {
	at Timestamp primary
}
`

func TestVerify_RecordFactsCompareKeysAsWrittenAndReadInheritedAssociations(t *testing.T) {
	t.Parallel()
	s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadString(t.Context(), stampsSchema, "stamps.yammm", schema.WithWarnings(warn))
	})
	require.NoError(t, diagtest.Err(res))
	g := graph.New(s)
	for _, r := range []diag.Result{
		diagtest.Failures(t, g.Add(t.Context(), schematest.Valid(t, s, "Slot", map[string]any{"id": "s1"}))),
		diagtest.Failures(t, g.Add(t.Context(), schematest.Valid(t, s, "Clerk", map[string]any{
			"at":    "2024-01-01T00:00:00Z",
			"books": map[string]any{"_target_id": "s1"},
		}))),
	} {
		require.NoError(t, diagtest.Err(r))
	}
	data, res := diagtest.Issues(t, func() ([]byte, error) {
		return snapshot.Marshal(t.Context(), g.Snapshot())
	})
	require.NoError(t, diagtest.Err(res))
	doc := string(data)
	clerk, slot := tableRow(t, doc, "Clerk"), tableRow(t, doc, "Slot")
	const canonical, foreign = `"2024-01-01T00:00:00Z"`, `"2024-01-01T00:00:00+00:00"`
	books := fmt.Sprintf(`,"edges":{"BOOKS":[{"target_type":%d,"target_key":["s1"],"properties":{}}]}`, slot)
	record := func(relation, key, target, reason string, required bool) string {
		return fmt.Sprintf(`"unresolved":[{"source_type":%d,"source_key":[%s],"relation":%q,"target_type":%d,"target_key":%s,"required":%t,"reason":%q}]`,
			clerk, key, relation, map[bool]int{true: slot, false: clerk}[relation == "BOOKS"], target, required, reason)
	}
	rootKey := `"key":[` + canonical + `],"properties"`
	const (
		respelledAt = `spells component 0 in a form its Timestamp key property "at" does not store`
		unheld      = `holds no edge and no record under the required association "BOOKS"`
	)

	for _, c := range []struct {
		name  string
		edits [][2]string
		// want holds a phrase of each issue.
		want []string
	}{
		{"a root spelled another way that holds its edge", [][2]string{{rootKey, `"key":[` + foreign + `],"properties"`}}, []string{respelledAt}},
		{"an absent record at the root's key", [][2]string{
			{books, ""},
			{`"unresolved":[]`, record("BOOKS", canonical, "null", "absent", true)},
		}, nil},
		{"an absent record whose source key is spelled another way", [][2]string{
			{books, ""},
			{`"unresolved":[]`, record("BOOKS", foreign, "null", "absent", true)},
		}, []string{respelledAt, unheld}},
		{
			"an inherited required association with no record",
			[][2]string{{books, ""}},
			[]string{unheld},
		},
		{"a target_missing record naming a root", [][2]string{
			{`"unresolved":[]`, record("SEES", canonical, "["+canonical+"]", "target_missing", false)},
		}, []string{"which a root holds"}},
		{"a target_missing record naming a root by another spelling", [][2]string{
			{`"unresolved":[]`, record("SEES", canonical, "["+foreign+"]", "target_missing", false)},
		}, []string{respelledAt}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			edited := editEach(t, doc, c.edits)
			res := verifyEvery(t, s, edited)
			assert.Equal(t, len(c.want), errorCodes(res)[diag.E_SNAPSHOT_MALFORMED], "%s", res)
			assert.Equal(t, len(c.want), sbFailures(res), "%s", res)
			for _, phrase := range c.want {
				assert.Contains(t, res.String(), phrase)
			}
		})
	}
}

// The rule that a root holds the record's target is not judged.
func TestRead_ARecordOfAnotherTargetTypeDrawsTheMismatchAlone(t *testing.T) {
	t.Parallel()
	s, doc := readerFactsDoc(t)
	res := verifyEvery(t, s, applyReaderEdits(t, doc, [][2]string{records(`{"source_type":{Employee},"source_key":["e1"],"relation":"KNOWS","target_type":{Employee},"target_key":["e1"],"required":false,"reason":"target_missing"}`)}))
	assert.Equal(t, map[diag.Code]int{diag.E_SNAPSHOT_TYPE_MISMATCH: 1}, errorCodes(res), "%s", res)
}

// personDoc gives p1 a record under WORKS_AT and KNOWS and an edge to p0 under BOSS, so each can be edited
// alone.
func personDoc(t *testing.T, s schema.Schema) string {
	t.Helper()
	return readerDoc(t, s,
		map[string]any{"$type": "Company", "id": "c1"},
		map[string]any{"$type": "Office", "id": "o1"},
		map[string]any{"$type": "Person", "id": "p0", "boss": map[string]any{"_target_id": "p0"}, "friends": []any{map[string]any{"_target_id": "p0"}}},
		map[string]any{
			"$type": "Person", "id": "p1", "boss": map[string]any{"_target_id": "p0"},
			"friends":  []any{map[string]any{"_target_id": "p0"}},
			"works_at": map[string]any{"_target_id": "c9"}, "knows": []any{map[string]any{"_target_id": "p8"}},
		},
	)
}

func TestReader_RefusesAnUnresolvedRecordTheGraphCannotStage(t *testing.T) {
	t.Parallel()
	s := loadReaderSchema(t)
	doc := personDoc(t, s)
	for name, res := range readBoth(t, s, doc) {
		require.NoError(t, diagtest.Err(res), name)
	}
	company, office := tableRow(t, doc, "Company"), tableRow(t, doc, "Office")
	for _, c := range []struct {
		name, from, to, phrase string
		code                   diag.Code
	}{
		{"an undeclared relation", `"relation":"WORKS_AT"`, `"relation":"BOGUS"`, `under "BOGUS", which the type does not declare as an association`, diag.E_GRAPH_UNKNOWN_RELATION},
		{"a composition's name", `"relation":"WORKS_AT"`, `"relation":"TAGS"`, `under "TAGS", which the type does not declare as an association`, diag.E_GRAPH_UNKNOWN_RELATION},
		{
			"another target type", fmt.Sprintf(`"relation":"WORKS_AT","target_type":%d`, company),
			fmt.Sprintf(`"relation":"WORKS_AT","target_type":%d`, office), "which the association declares as", diag.E_SNAPSHOT_TYPE_MISMATCH,
		},
		{"a target key of the wrong arity", `"target_key":["c9"]`, `"target_key":["c9","x"]`, "carries a 2-part target key; the target declares 1", diag.E_SNAPSHOT_MALFORMED},
	} {
		requireReaderRule(t, c.name, readBoth(t, s, editOnce(t, doc, c.from, c.to)), c.code, c.phrase)
	}
}

func TestReader_CountsAOneOnceAtItsSource(t *testing.T) {
	t.Parallel()
	s := loadReaderSchema(t)
	doc := readerDoc(t, s,
		map[string]any{"$type": "Company", "id": "c1"},
		map[string]any{"$type": "Event", "at": canonicalStamp, "host": map[string]any{"_target_id": "c1"}},
		map[string]any{"$type": "Event", "at": "2021-01-01T00:00:00Z", "host": map[string]any{"_target_id": "c9"}},
	)
	moved := editOnce(t, doc, `"source_key":["2021-01-01T00:00:00Z"]`, `"source_key":["`+canonicalStamp+`"]`)
	for surface, res := range readBoth(t, s, moved) {
		assert.Equal(t, 1, issueCodes(res)[diag.E_GRAPH_CARDINALITY], "%s: %s", surface, res)
	}
}

// An "empty" record names no target, so it has no target key to judge.
func TestReader_AcceptsAnEmptyRecord(t *testing.T) {
	t.Parallel()
	s := loadReaderSchema(t)
	doc := readerDoc(t, s,
		map[string]any{"$type": "Person", "id": "p0", "boss": map[string]any{"_target_id": "p0"}, "friends": []any{}},
	)
	require.Contains(t, doc, `"reason":"empty"`)
	for surface, res := range readBoth(t, s, doc) {
		require.NoError(t, diagtest.Err(res), surface)
	}
	snap, err := snapshot.Unmarshal(t.Context(), []byte(doc), s, snapshot.WithIntegrityCheck(false))
	require.NoError(t, err)
	var reasons []graph.UnresolvedReason
	for u := range snap.Unresolved() {
		reasons = append(reasons, u.Reason())
	}
	assert.Equal(t, []graph.UnresolvedReason{graph.ReasonEmpty}, reasons)
}

func TestReader_TakesRequiredFromTheSchema(t *testing.T) {
	t.Parallel()
	s := loadReaderSchema(t)
	doc := personDoc(t, s)
	read := func(d string) diag.Result {
		_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (graph.Snapshot, error) {
			return snapshot.Unmarshal(t.Context(), []byte(d), s, snapshot.WithIntegrityCheck(false), snapshot.WithRevalidation(diag.Warning), snapshot.WithWarnings(warn))
		})
		return res
	}
	flipped := strings.ReplaceAll(doc, `"required":false`, `"required":true`)
	require.NotEqual(t, doc, flipped, "fixture is vacuous: no optional record to flip")
	for _, d := range []string{doc, flipped} {
		res := read(d)
		assert.False(t, res.HasCode(diag.W_SNAPSHOT_UNRESOLVED_REQUIRED), "%s", res)
	}
}

func TestRead_AnAbsentRecordWhoseEdgePropertyIsStoredNullCarriesNone(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadString(t.Context(), `schema "sa"

type U {
	id String primary
}

type T {
	id String primary
	--> TO_U (one) U { w String }
}
`, "sa.yammm")
	require.NoError(t, err)
	doc := readerDoc(t, s, map[string]any{"$type": "T", "id": "t1"})
	require.Contains(t, doc, `"reason":"absent"`)
	held := editOnce(t, doc, `"reason":"absent"`, `"reason":"absent","properties":{"w":null}`)
	for surface, res := range readBoth(t, s, held) {
		assert.Empty(t, errorCodes(res), "%s: %s", surface, res)
	}
	carried := editOnce(t, doc, `"reason":"absent"`, `"reason":"absent","properties":{"w":"v"}`)
	requireReaderRule(t, "an absent record carrying a property", readBoth(t, s, carried), diag.E_SNAPSHOT_MALFORMED, "carries edge properties")
}

func TestRead_ARefusedRecordNamesNoSource(t *testing.T) {
	t.Parallel()
	s, doc := singleBreakDoc(t)
	for name, record := range map[string]string{
		"under an undeclared association":  sbLost("p7", "NOPE", 4, `["p8"]`, `{}`),
		"with an undeclared edge property": sbLost("p7", "KNOWS", 4, `["p8"]`, `{"bogus":1}`),
		"with a target key of two parts":   sbLost("p7", "KNOWS", 4, `["p8","x"]`, `{"note":"m"}`),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			res := verifyEvery(t, s, editOnce(t, doc, sbUnresolved, sbUnresolved+record+","))
			assert.Equal(t, 1, sbFailures(res), "%s", res)
			assert.False(t, hasCode(res, diag.E_SNAPSHOT_DANGLING_REFERENCE), "%s", res)
		})
	}
}

// A refused root states the address its key property names, and a refused group the addresses of its roots. A
// reference no refused unit states still dangles.
func TestRead_AReferenceARefusedUnitStatesIsJudgedNoFurther(t *testing.T) {
	t.Parallel()
	s, doc := singleBreakDoc(t)
	const (
		sbC1              = `{"key":["c1"],"properties":{"id":"c1"},"provenance":null}`
		sbC3              = `{"key":["c3"],"properties":{"id":"c3"},"provenance":null}`
		sbCX              = `{"key":["cx"],"properties":{"id":"c2"},"provenance":null}`
		sbPX              = `{"key":["px"],"properties":{"id":"p2"},"provenance":null}`
		sbRootDupConflict = `"conflict":{"type":1,"key":["c1"]}`
	)
	sbNullOrder := [2]string{`{"type":3,"items":[` + sbO1, `{"type":null,"items":[` + sbO1}
	const sbSealS1 = `{"key":["s1"],"type":5,"properties":{"code":"s1"},"provenance":null}`
	for name, c := range map[string]struct {
		edits [][2]string
		want  int
	}{
		"an edge to a root whose key is not its property's":                   {[][2]string{{sbC2, sbCX}}, 1},
		"records whose source's key is not its property's":                    {[][2]string{{sbP2, `{"key":["px"],"properties":{"id":"p2"},"provenance":null}`}}, 1},
		"an edge to a root in a group that repeats a row":                     {[][2]string{{sbC1 + `,` + sbC2 + `]}`, sbC1 + `]},{"type":1,"items":[` + sbC2 + `]}`}}, 1},
		"an edge to the key property of a root in a group that repeats a row": {[][2]string{{sbC1 + `,` + sbC2 + `]}`, sbC1 + `]},{"type":1,"items":[` + sbCX + `]}`}}, 1},
		"an edge to the key property of a root in a group with no row":        {[][2]string{{sbC1 + `,` + sbC2 + `]}`, sbC1 + `]},{"type":null,"items":[` + sbCX + `]}`}}, 1},
		"a duplicate's conflict a refused unit states, not its own key": {[][2]string{
			{sbC2, sbCX}, {sbRootDupConflict, `"conflict":{"type":1,"key":["c2"]}`},
		}, 2},
		"a duplicate of a refused root whose conflict is its own key": {[][2]string{
			{sbC2, sbCX}, {sbRootDup, `{"type":1,"key":["c2"],"instance":{"key":["c2"],"properties":{"id":"c2"},"provenance":null},"conflict":{"type":1,"key":["c2"]}}`},
		}, 1},
		"a record under a stated source naming a target a root holds": {[][2]string{
			{sbP2, sbPX}, {`"target_key":["p8"]`, `"target_key":["p1"]`},
		}, 2},
		"an absent record under an optional association of a stated source": {[][2]string{
			{sbP2, sbPX}, {`"target_key":["p9"],"required":false,"reason":"target_missing"}`, `"target_key":null,"required":false,"reason":"absent"}`},
		}, 2},
		"a refused child under a refused parent": {[][2]string{
			{sbO1, `{"key":["ox"],"properties":{"id":"o1"},"composed":{`},
			{sbSeal, strings.Replace(sbSeal, `"key":["s1"]`, `"key":["sx"]`, 1)},
		}, 2},
		"an edge to a null key beside a refused root with no key property": {[][2]string{
			{sbC2, `{"key":["cx"],"properties":{},"provenance":null}`},
			{sbClients, strings.Replace(sbClients, `"target_key":["c2"]`, `"target_key":[null]`, 1)},
		}, 2},
		"an edge to another address beside a group with no row": {[][2]string{
			sbNullOrder, {sbClients, strings.Replace(sbClients, `"target_key":["c2"]`, `"target_key":["c9"]`, 1)},
		}, 2},
		"every root of a group with no row":        {[][2]string{{`{"type":1,"items":[` + sbC1, `{"type":null,"items":[` + sbC1}}, 1},
		"every root of a group that repeats a row": {[][2]string{{`{"type":1,"items":[` + sbC1 + `,` + sbC2 + `]}`, `{"type":1,"items":[` + sbC3 + `]},{"type":1,"items":[` + sbC1 + `,` + sbC2 + `]}`}}, 1},
		"the sound root at a refused root's stated address, the refused root holding an undeclared slot": {[][2]string{
			{sbLastOrder, `,"provenance":null},{"key":["ox"],"properties":{"id":"o1"},"composed":{"NOPE":[` + sbSealS1 + `]},"provenance":null}]},{"type":4,"items":[`},
		}, 2},
		"a (one) association of the sound root at a refused root's stated address keeps its count": {[][2]string{
			{sbP2, sbP2 + `,{"key":["px"],"properties":{"id":"p1"},"composed":{"EMPLOYER":[` + sbInnerBox + `]},"provenance":null}`},
			{sbEmployer, sbEmployerTwice},
		}, 3},
		"a (one) association of a sound root at an address a refused root shares keeps its count": {[][2]string{
			{sbP2, sbP2 + `,{"key":["p1"],"properties":{"id":"pz"},"composed":{"EMPLOYER":[` + sbInnerBox + `]},"provenance":null}`},
			{sbEmployer, sbEmployerTwice},
		}, 3},
		"an edge to an address no refused unit states": {[][2]string{
			{sbC2, sbCX},
			{sbClients, strings.Replace(sbClients, `"target_key":["c2"]`, `"target_key":["c9"]`, 1)},
		}, 2},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			res := verifyEvery(t, s, editEach(t, doc, c.edits))
			assert.Equal(t, c.want, sbFailures(res), "%s", res)
		})
	}
}

// A composed slot and an association share a name here.
func TestRead_ARefusedSlotLeavesTheAssociationOfItsNameCounted(t *testing.T) {
	t.Parallel()
	s, doc := singleBreakDoc(t)
	edited := editOnce(t, doc, sbEmployer, sbEmployerTwice)
	edited = editOnce(t, edited, sbP1, `{"key":["p1"],"properties":{"age":30,"id":"p1"},"composed":{"EMPLOYER":[`+sbInnerBox+`]},"edges":{`)
	res := verifyEvery(t, s, edited)
	assert.Equal(t, 2, sbFailures(res), "%s", res)
	assert.True(t, res.HasCode(diag.E_GRAPH_CARDINALITY), "%s", res)
}

func TestRead_ADuplicateWhoseKeyIsRefusedResolvesNoConflict(t *testing.T) {
	t.Parallel()
	s, doc := singleBreakDoc(t)
	for name, c := range map[string]struct{ from, to string }{
		"a duplicate whose key has another arity": {
			sbRootDup,
			`{"type":1,"key":["c1","x"],"instance":{"key":["c1","x"],"properties":{"id":"c1"},"provenance":null},"conflict":{"type":1,"key":["c1"]}}`,
		},
		"a duplicate whose key is no scalar": {
			sbRootDup,
			`{"type":1,"key":[["c1"]],"instance":{"key":[["c1"]],"properties":{"id":"c1"},"provenance":null},"conflict":{"type":1,"key":["c1"]}}`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			res := verifyEvery(t, s, editOnce(t, doc, c.from, c.to))
			assert.Equal(t, 1, sbFailures(res), "%s", res)
			assert.Contains(t, res.String(), "stores key")
		})
	}
}

func TestRead_RecordsUnderAManyAssociationAreNoOverflow(t *testing.T) {
	t.Parallel()
	s, doc := singleBreakDoc(t)
	res := verifyEvery(t, s, editOnce(t, doc, sbKnowsLost, sbKnowsLost+`,`+sbLost("p2", "KNOWS", 4, `["p7"]`, `{"note":"z"}`)))
	assert.Zero(t, sbFailures(res), "%s", res)
}

func TestRead_AnEdgeWithNoTargetRowDrawsEachOfItsBreaks(t *testing.T) {
	t.Parallel()
	s := loadReaderSchema(t)
	doc := readerDoc(t, s,
		map[string]any{"$type": "Person", "id": "p0"},
		map[string]any{"$type": "Person", "id": "p1", "knows": []any{map[string]any{"_target_id": "p0"}}},
	)
	known := regexp.MustCompile(`"KNOWS":\[\{[^}]*\}[^}]*\}\]`)
	require.Regexp(t, known, doc)
	one := map[diag.Code]int{diag.E_SNAPSHOT_MALFORMED: 1}
	for name, c := range map[string]struct {
		edges string
		want  map[diag.Code]int
	}{
		"a null edge":        {`"KNOWS":[null]`, one},
		"a null row":         {`"KNOWS":[{"target_type":null,"target_key":["p0"],"properties":{}}]`, one},
		"no row":             {`"KNOWS":[{"target_key":["p0"],"properties":{}}]`, one},
		"a row out of range": {`"KNOWS":[{"target_type":99,"target_key":["p0"],"properties":{}}]`, one},
		"an undeclared relation": {
			`"NOPE":[{"target_type":null,"target_key":["p0"],"properties":{}}]`,
			map[diag.Code]int{diag.E_SNAPSHOT_MALFORMED: 1, diag.E_GRAPH_UNKNOWN_RELATION: 1},
		},
		"a null element under an undeclared relation": {
			`"NOPE":[null]`,
			map[diag.Code]int{diag.E_SNAPSHOT_MALFORMED: 1, diag.E_GRAPH_UNKNOWN_RELATION: 1},
		},
		"an unreadable key": {
			`"KNOWS":[{"target_type":null,"target_key":[[1]],"properties":{}}]`,
			map[diag.Code]int{diag.E_SNAPSHOT_MALFORMED: 2},
		},
	} {
		for surface, res := range readBoth(t, s, known.ReplaceAllLiteralString(doc, c.edges)) {
			assert.Equal(t, c.want, errorCodes(res), "%s, %s: %s", name, surface, res)
			assert.Equal(t, c.want, issueCodes(res), "%s, %s: %s", name, surface, res)
		}
	}
}

// An unresolved record there names the address and not a root, so it counts toward no (one) association.
func TestRead_AnAddressNoSoundRootHoldsAloneJudgesNoRecord(t *testing.T) {
	t.Parallel()
	s, doc := singleBreakDoc(t)
	p4 := func(id, edges string) string {
		if edges != "" {
			edges = `,"edges":{` + edges + `}`
		}
		return `{"key":["p4"],"properties":{"id":"` + id + `"}` + edges + `,"provenance":null}`
	}
	records := func(rs ...string) [2]string {
		return [2]string{sbUnresolved, sbUnresolved + strings.Join(rs, ",") + ","}
	}
	roots := func(rs ...string) [2]string { return [2]string{sbP2, sbP2 + "," + strings.Join(rs, ",")} }
	mentorLost := func(target string) string {
		return sbLost("p4", "MENTOR", 4, `["`+target+`"]`, `{}`)
	}
	for name, c := range map[string]struct {
		edits [][2]string
		want  diag.Code
	}{
		"a refused root with a MENTOR edge and a MENTOR record": {
			[][2]string{roots(p4("pz", sbMentor)), records(mentorLost("p9"))}, diag.E_SNAPSHOT_MALFORMED,
		},
		"a refused root with two MENTOR records": {
			[][2]string{roots(p4("pz", "")), records(mentorLost("p9"), mentorLost("p8"))}, diag.E_SNAPSHOT_MALFORMED,
		},
		"two roots at one address, the first with an EMPLOYER edge, and an absent EMPLOYER record": {
			[][2]string{roots(p4("p4", sbEmployer), p4("p4", "")), records(sbRecord("p4", "EMPLOYER", "absent"), sbRecord("p4", "CLIENTS", "empty"))}, diag.E_DUPLICATE_PK,
		},
		"two roots at one address, the second with the EMPLOYER edge": {
			[][2]string{roots(p4("p4", ""), p4("p4", sbEmployer)), records(sbRecord("p4", "CLIENTS", "empty"))}, diag.E_DUPLICATE_PK,
		},
		"a root with a MENTOR edge, a refused root at its address and a MENTOR record": {
			[][2]string{roots(p4("p4", sbMentor), p4("pz", "")), records(mentorLost("p9"), sbRecord("p4", "CLIENTS", "empty"), sbRecord("p4", "EMPLOYER", "absent"))}, diag.E_SNAPSHOT_MALFORMED,
		},
		"a refused root, a root at its address with a MENTOR edge and a MENTOR record": {
			[][2]string{roots(p4("pz", ""), p4("p4", sbMentor)), records(mentorLost("p9"), sbRecord("p4", "CLIENTS", "empty"), sbRecord("p4", "EMPLOYER", "absent"))}, diag.E_SNAPSHOT_MALFORMED,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			res := verifyEvery(t, s, editEach(t, doc, c.edits))
			assert.Equal(t, map[diag.Code]int{c.want: 1}, errorCodes(res), "%s", res)
		})
	}
}

// The document nests each edge in its root, so each root's overflow is its own.
func TestRead_ASharedAddressKeepsEachRootsOwnOverflow(t *testing.T) {
	t.Parallel()
	s, doc := singleBreakDoc(t)
	two := `"MENTOR":[{"target_type":4,"target_key":["p2"],"properties":{}},{"target_type":4,"target_key":["p1"],"properties":{}}]`
	twin := `{"key":["p4"],"properties":{"id":"p4"},"edges":{` + two + `},"provenance":null}`
	for name, roots := range map[string]string{
		"the first root":  twin + "," + sbP4,
		"the second root": sbP4 + "," + twin,
		"both roots":      twin + "," + twin,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			res := verifyEvery(t, s, editOnce(t, editOnce(t, doc, sbP2, sbP2+","+roots), sbUnresolved,
				sbUnresolved+sbRecord("p4", "CLIENTS", "empty")+","+sbRecord("p4", "EMPLOYER", "absent")+","))
			assert.Equal(t, map[diag.Code]int{diag.E_DUPLICATE_PK: 1, diag.E_GRAPH_CARDINALITY: strings.Count(roots, two)}, errorCodes(res), "%s", res)
		})
	}
}

func TestRead_AnElementOfOneFieldStatesSomething(t *testing.T) {
	t.Parallel()
	s, doc := singleBreakDoc(t)
	for anchor, elements := range map[string][]string{
		sbDups: {
			`{"type":1}`, `{"key":["c1"]}`, `{"conflict":{}}`, `{"parent_type":3}`, `{"parent_key":["o1"]}`, `{"relation":"TAGS"}`,
			`{"instance":{"key":["c1"]}}`, `{"instance":{"type":1}}`, `{"instance":{"properties":{"a":1}}}`,
			`{"instance":{"edges":{"a":[]}}}`, `{"instance":{"composed":{"a":[]}}}`, `{"instance":{"provenance":{}}}`,
		},
		sbUnresolved: {
			`{"source_type":4}`, `{"source_key":["p2"]}`, `{"relation":"KNOWS"}`, `{"target_type":4}`, `{"target_key":["p8"]}`,
			`{"required":true}`, `{"reason":"absent"}`, `{"properties":{"a":1}}`,
		},
	} {
		for _, element := range elements {
			t.Run(element, func(t *testing.T) {
				t.Parallel()
				res := verifyEvery(t, s, editOnce(t, doc, anchor, anchor+element+`,`))
				assert.NotZero(t, sbFailures(res), "%s", res)
				assert.NotContains(t, res.String(), "states nothing")
			})
		}
	}
}

func TestRead_AnElementOfEmptyValuesStatesNothing(t *testing.T) {
	t.Parallel()
	s, doc := singleBreakDoc(t)
	for anchor, elements := range map[string][]string{
		sbDups:       {`{"key":[]}`, `{"instance":{}}`, `{"parent_key":[]}`, `{"instance":{"properties":{},"edges":{},"composed":{}}}`},
		sbUnresolved: {`{"source_key":[]}`, `{"target_key":[]}`, `{"properties":{}}`, `{"required":false}`, `{"reason":""}`},
	} {
		for _, element := range elements {
			t.Run(element, func(t *testing.T) {
				t.Parallel()
				res := verifyEvery(t, s, editOnce(t, doc, anchor, anchor+element+`,`))
				assert.Equal(t, 1, sbFailures(res), "%s", res)
				assert.Contains(t, res.String(), "states nothing")
			})
		}
	}
}

func TestRead_ARecordThatStatesNothingBesideNoTypesIsOneBreak(t *testing.T) {
	t.Parallel()
	s := loadReaderSchema(t)
	doc := editOnce(t, readerDoc(t, s), `"unresolved":[]`, `"unresolved":[{}]`)
	require.Contains(t, doc, `"types":[]`)
	err := snapshot.Verify(t.Context(), []byte(doc), s, snapshot.WithIntegrityCheck(false), snapshot.WithRevalidation(diag.Error))
	res := diagtest.Failures(t, err)
	assert.Equal(t, map[diag.Code]int{diag.E_SNAPSHOT_MALFORMED: 1}, errorCodes(res), "%s", res)
	assert.Contains(t, res.String(), "states nothing")
}

// The document's reference checks arrive after the record checks.
func TestRead_ACapKeepsARecordsIssueOverAnEdges(t *testing.T) {
	t.Parallel()
	s, doc := singleBreakDoc(t)
	edited := editOnce(t, editOnce(t, doc, sbMentor, `"MENTOR":[{"target_type":4,"target_key":["p7"],"properties":{}}]`), sbRootDup, `{"type":1,"key":["c1"],`+sbDupInstance+`,"conflict":{"type":1,"key":["c9"]}}`)
	res := diagtest.CaptureErr(t, func(warn func(diag.Issue)) error {
		return snapshot.Verify(t.Context(), rehashDocument(t, []byte(edited)), s, snapshot.WithIssueLimit(1), snapshot.WithWarnings(warn))
	})
	assert.Contains(t, res.String(), "duplicate conflict")
}

func TestRead_EachBreakOfARecordDrawsItsOwnIssue(t *testing.T) {
	t.Parallel()
	const (
		tagInstance  = `"instance":{"key":["t1"],"properties":{"code":"t1"},"provenance":null}`
		boxRoot      = `}]},{"type":0,"items":[{"key":null,"properties":{"n":1},"provenance":null}]}],"diagnostics"`
		tagRoot      = `}]},{"type":6,"items":[{"key":["t1"],"properties":{"code":"t1"},"provenance":null}]}],"diagnostics"`
		rootDupStart = `{"type":1,"key":["c1"],`
	)
	unresolved := func(record string) [][2]string { return [][2]string{{sbUnresolved, sbUnresolved + record + `,`}} }
	instanceOf := func(to string) [][2]string { return [][2]string{{sbDupInstance, to}} }
	for _, c := range []struct {
		name  string
		edits [][2]string
		read  int
	}{
		{"a record of no root with no target row", unresolved(`{"source_type":4,"source_key":["p7"],"relation":"KNOWS","target_type":null,"target_key":["p8"],"required":false,"reason":"target_missing"}`), 1},
		{"a record of no root with a target row past the table", unresolved(`{"source_type":4,"source_key":["p7"],"relation":"KNOWS","target_type":99,"target_key":["p8"],"required":false,"reason":"target_missing"}`), 1},
		{"an absent record of no root with no target row", unresolved(`{"source_type":4,"source_key":["p7"],"relation":"EMPLOYER","target_type":null,"target_key":null,"required":true,"reason":"absent"}`), 1},

		{"a duplicate of a null instance", instanceOf(`"instance":null`), 1},
		{"a duplicate of an empty instance", instanceOf(`"instance":{}`), 1},
		{"a duplicate whose instance has a null key", instanceOf(`"instance":{"key":null,"properties":{"id":"c1"},"provenance":null}`), 1},
		{"a duplicate whose instance key disagrees with the record and its property", instanceOf(`"instance":{"key":["cx"],"properties":{"id":"c1"},"provenance":null}`), 1},
		{"a duplicate whose conflict is at the record's key, not the instance's", instanceOf(`"instance":{"key":["cx"],"properties":{"id":"cx"},"provenance":null}`), 1},

		{"a duplicate of a part type whose own key is refused", [][2]string{
			{sbDups, sbDups + `{"type":6,"key":["tx"],"instance":{"key":["tx"],"properties":{"code":"t1"},"provenance":null},"conflict":{"type":6,"key":["tx"]}},`},
		}, 2},
		{"a duplicate's key and conflict at another address, with no root there", [][2]string{{sbRootDup, `{"type":1,"key":["zz"],` + sbDupInstance + `,"conflict":{"type":1,"key":["zz"]}}`}}, 2},

		{"a duplicate with a conflict row past the table and a parent key", [][2]string{{sbRootDup, rootDupStart + sbDupInstance + `,"conflict":{"type":99,"key":["c1"]},"parent_key":["o1"]}`}}, 2},
		{"no conflict, and a relation", [][2]string{{sbRootDup, rootDupStart + sbDupInstance + `,"conflict":null,"relation":"TAGS"}`}}, 2},

		{"a root and a duplicate of a part type", [][2]string{
			{sbLastGroup, tagRoot},
			{sbDups, sbDups + `{"type":6,"key":["t1"],` + tagInstance + `,"conflict":{"type":6,"key":["t1"]}},`},
		}, 1},
		{"two roots of a part type at one key", [][2]string{
			{sbLastGroup, `}]},{"type":6,"items":[{"key":["t1"],"properties":{"code":"t1"},"provenance":null},{"key":["t1"],"properties":{"code":"t1"},"provenance":null}]}],"diagnostics"`},
		}, 1},
		{"two duplicates of a part type", [][2]string{
			{sbDups, sbDups + `{"type":6,"key":["t1"],` + tagInstance + `,"conflict":{"type":6,"key":["t1"]}},{"type":6,"key":["t2"],"instance":{"key":["t2"],"properties":{"code":"t2"},"provenance":null},"conflict":{"type":6,"key":["t2"]}},`},
		}, 1},
		{"a keyless root and a duplicate of a part type", [][2]string{
			{sbLastGroup, boxRoot},
			{sbDups, sbDups + `{"type":0,"key":null,"instance":{"key":null,"properties":{"n":3},"provenance":null},"conflict":{"type":0,"key":null}},`},
		}, 1},
		{"two sound roots at one address, the first holding a slot its type does not declare", [][2]string{
			{sbO1, sbO1 + `"NOPE":[` + sbTagT1 + `],`},
			{sbLastOrder, `,"provenance":null},{"key":["o1"],"properties":{"id":"o1"},"provenance":null}]},{"type":4,"items":[`},
		}, 2},
		{"two sound roots at one address, the second holding a slot its type does not declare", [][2]string{
			{sbLastOrder, `,"provenance":null},{"key":["o1"],"properties":{"id":"o1"},"composed":{"NOPE":[` + sbTagT1 + `]},"provenance":null}]},{"type":4,"items":[`},
		}, 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			s, doc := singleBreakDoc(t)
			read := verifyEvery(t, s, editEach(t, doc, c.edits))
			assert.Equal(t, c.read, sbFailures(read), "%s", read)
		})
	}
}

// Its source is judged no further, whichever row the check refused.
func TestRead_ARecordOfARefusedRowNamesNoReference(t *testing.T) {
	t.Parallel()
	s, doc := singleBreakDoc(t)
	for _, targetRow := range []string{`null`, `99`} {
		edited := editOnce(t, doc, sbUnresolved, sbUnresolved+`{"source_type":4,"source_key":["p7"],"relation":"KNOWS","target_type":`+targetRow+`,"target_key":["p8"],"required":false,"reason":"target_missing"},`)
		res := verifyEvery(t, s, edited)
		assert.False(t, hasCode(res, diag.E_SNAPSHOT_DANGLING_REFERENCE), "target row %s: %s", targetRow, res)
		assert.Contains(t, res.String(), "target", targetRow)
	}
}

// A record's source row and target row are two fields a schema change fixes apart.
func TestRead_ARecordOfTwoRefusedRowsDrawsTheIssueOfEach(t *testing.T) {
	t.Parallel()
	s, doc := singleBreakDoc(t)
	edited := editOnce(t, doc, sbUnresolved, sbUnresolved+`{"source_type":99,"source_key":["p7"],"relation":"KNOWS","target_type":99,"target_key":["p8"],"required":false,"reason":"target_missing"},`)
	res := verifyEvery(t, s, edited)
	assert.Equal(t, 2, sbFailures(res), "%s", res)
	assert.Contains(t, res.String(), "source")
	assert.Contains(t, res.String(), "target")
}

// The records are read once per relation, never once per root.
func TestRead_RecordsOfNoSourceRowCostLinearly(t *testing.T) {
	s, doc := singleBreakDoc(t)
	allocations := func(k int) float64 {
		var roots, records strings.Builder
		for i := range k {
			fmt.Fprintf(&roots, `{"key":["k%d"],"properties":{"id":"k%d"},"provenance":null},`, i, i)
			fmt.Fprintf(&records, `{"source_type":999,"source_key":["x%d"],"relation":"EMPLOYER","target_type":1,"target_key":null,"required":true,"reason":"absent"},`, i)
		}
		edited := []byte(editOnce(t, editOnce(t, doc, `{"type":4,"items":[`, `{"type":4,"items":[`+roots.String()), sbUnresolved, sbUnresolved+records.String()))
		return testing.AllocsPerRun(1, func() {
			require.Error(t, snapshot.Verify(t.Context(), rehashDocument(t, edited), s, snapshot.WithIssueLimit(1)))
		})
	}
	assert.LessOrEqual(t, allocations(400), 6*allocations(100), "allocations at 400 roots, where growth near 4 times is linear")
}

func TestRead_AReferenceCheckRunsBeforeTheOneCount(t *testing.T) {
	t.Parallel()
	s, doc := singleBreakDoc(t)
	read := verifyEvery(t, s, editOnce(t, doc, sbMentor, `"MENTOR":[{"target_type":4,"target_key":["p2"],"properties":{}},{"target_type":4,"target_key":["p7"],"properties":{}}]`))
	assert.Equal(t, map[diag.Code]int{diag.E_SNAPSHOT_DANGLING_REFERENCE: 1}, errorCodes(read), "%s", read)
}

const duplicateEdgeSchema = `schema "de"

type U {
	id String primary
}

type K {
	id UUID primary
}

type T {
	id String primary
	--> TO_U (_:many) U { w Integer }
	--> TO_K (_:many) K
	--> ONE_U (_:one) U
}
`

const (
	keyA      = "6ba7b810-9dad-11d1-80b4-00c04fd430c8"
	keyAUpper = "6BA7B810-9DAD-11D1-80B4-00C04FD430C8"
	keyB      = "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11"
)

// duplicateEdgeDoc marshals a root t1 with edges to u1 and u3 and target_missing records naming u8 and u9
// under TO_U, edges to keyA and keyB under TO_K, and an edge to u1 under ONE_U.
func duplicateEdgeDoc(t *testing.T) (schema.Schema, []byte) {
	t.Helper()
	ctx := t.Context()
	s, err := schema.LoadString(ctx, duplicateEdgeSchema, "de.yammm")
	require.NoError(t, err)
	v := instance.NewValidator(s)
	g := graph.New(s)
	for _, raw := range []struct {
		typ   string
		props map[string]any
	}{
		{"U", map[string]any{"id": "u1"}},
		{"U", map[string]any{"id": "u3"}},
		{"K", map[string]any{"id": keyA}},
		{"K", map[string]any{"id": keyB}},
		{"T", map[string]any{
			"id": "t1",
			"to_u": []any{
				map[string]any{"_target_id": "u1", "w": int64(1)},
				map[string]any{"_target_id": "u3", "w": int64(3)},
				map[string]any{"_target_id": "u8"},
				map[string]any{"_target_id": "u9"},
			},
			"to_k":  []any{map[string]any{"_target_id": keyA}, map[string]any{"_target_id": keyB}},
			"one_u": map[string]any{"_target_id": "u1"},
		}},
	} {
		vi, err := v.ValidateOne(ctx, raw.typ, instance.RawInstance{Properties: raw.props})
		require.NoError(t, err, raw.typ)
		require.NoError(t, g.Add(ctx, vi), raw.typ)
	}
	doc, readErr := snapshot.Marshal(ctx, g.Snapshot())
	require.NoError(t, readErr)
	return s, doc
}

// Each repeat draws one issue, an edge's or a record's. A repeat whose target or source no sound root holds
// alone is that address's break, and a (one) association's repeat is its count's break.
func TestRead_ATargetNamedTwiceUnderOneAssociationIsRefused(t *testing.T) {
	t.Parallel()
	s, doc := duplicateEdgeDoc(t)
	const (
		oneU   = `"ONE_U":[{"target_type":2,"target_key":["u1"],"properties":{}}]`
		edgeU1 = `"target_key":["u1"],"properties":{"w":1}`
		edgeU3 = `"target_key":["u3"]`
		lostU8 = `"target_key":["u8"]`
		lostU9 = `"target_key":["u9"]`
		rootU3 = `{"key":["u3"],"properties":{"id":"u3"}`
		rootT1 = `{"key":["t1"],"properties":{"id":"t1"}`
	)
	storesU3 := diag.E_SNAPSHOT_MALFORMED.String() + `: instance of de#U stores key ["u3"]`
	for _, c := range []struct {
		name  string
		edits [][2]string
		want  []string
	}{
		{name: "untouched"},
		{
			name:  "an edge",
			edits: [][2]string{{edgeU3, `"target_key":["u1"]`}},
			want:  []string{diag.E_SNAPSHOT_MALFORMED.String() + `: edge 1 under "TO_U" of de#T[["t1"]] names target de#U[["u1"]], which an edge before it names`},
		},
		{
			name:  "an edge whose property value its type refuses",
			edits: [][2]string{{edgeU3 + `,"properties":{"w":3}`, `"target_key":["u1"],"properties":{"w":"x"}`}},
			want:  []string{diag.E_SNAPSHOT_MALFORMED.String() + `: edge 1 under "TO_U" of de#T[["t1"]] names target de#U[["u1"]], which an edge before it names`},
		},
		{
			name:  "an edge under the key an edge before it names",
			edits: [][2]string{{`"target_key":["` + keyB + `"]`, `"target_key":["` + keyA + `"]`}},
			want:  []string{diag.E_SNAPSHOT_MALFORMED.String() + `: edge 1 under "TO_K" of de#T[["t1"]] names target de#K[`},
		},
		{
			name:  "a record",
			edits: [][2]string{{lostU8, lostU9}},
			want:  []string{diag.E_SNAPSHOT_MALFORMED.String() + `: unresolved record 1 names target de#U[["u9"]] under "TO_U" of de#T[["t1"]], which a record before it names`},
		},
		{
			name:  "a (one) association",
			edits: [][2]string{{oneU, `"ONE_U":[{"target_type":2,"target_key":["u1"],"properties":{}},{"target_type":2,"target_key":["u1"],"properties":{}}]`}},
			want:  []string{diag.E_GRAPH_CARDINALITY.String() + `: (one) association "ONE_U" of de#T[["t1"]] holds 2 records`},
		},
		{
			name:  "two edges to a root whose key its key property contradicts",
			edits: [][2]string{{rootU3, `{"key":["u3"],"properties":{"id":"u4"}`}, {edgeU1, `"target_key":["u3"],"properties":{"w":1}`}},
			want:  []string{storesU3},
		},
		{
			name:  "two edges to an address a refused root states",
			edits: [][2]string{{rootU3, `{"key":["u3"],"properties":{"id":"u7"}`}, {edgeU1, `"target_key":["u7"],"properties":{"w":1}`}, {edgeU3, `"target_key":["u7"]`}},
			want:  []string{storesU3},
		},
		{
			name:  "two records naming a root whose key its key property contradicts",
			edits: [][2]string{{rootU3, `{"key":["u3"],"properties":{"id":"u4"}`}, {lostU8, `"target_key":["u3"]`}, {lostU9, `"target_key":["u3"]`}},
			want:  []string{storesU3},
		},
		{
			name:  "two records naming an address a refused root states",
			edits: [][2]string{{rootU3, `{"key":["u3"],"properties":{"id":"u7"}`}, {lostU8, `"target_key":["u7"]`}, {lostU9, `"target_key":["u7"]`}},
			want:  []string{storesU3},
		},
		{
			name:  "two records of a source whose key its key property contradicts",
			edits: [][2]string{{rootT1, `{"key":["t1"],"properties":{"id":"t9"}`}, {lostU8, lostU9}},
			want:  []string{diag.E_SNAPSHOT_MALFORMED.String() + `: instance of de#T stores key ["t1"]`},
		},
	} {
		data := edited(t, doc, c.edits...)
		for _, mode := range []struct {
			name string
			opts []snapshot.Option
		}{
			{"plain", nil},
			{"revalidate", []snapshot.Option{snapshot.WithRevalidation(diag.Error)}},
		} {
			opts := append([]snapshot.Option{snapshot.WithIntegrityCheck(false)}, mode.opts...)
			t.Run(c.name+"/Load/"+mode.name, func(t *testing.T) {
				t.Parallel()
				snap, res := diagtest.Capture(t, func(warn func(diag.Issue)) (graph.Snapshot, error) {
					return snapshot.Unmarshal(t.Context(), data, s, append([]snapshot.Option{snapshot.WithWarnings(warn)}, opts...)...)
				})
				matchIssues(t, readIssues(res), c.want)
				assert.Equal(t, len(c.want) > 0, snap.IsZero(), "%s", res)
				assert.Equal(t, len(c.want) > 0, diagtest.Err(res) != nil, "%s", res)
			})
			t.Run(c.name+"/Verify/"+mode.name, func(t *testing.T) {
				t.Parallel()
				matchIssues(t, readIssues(diagtest.CaptureErr(t, func(warn func(diag.Issue)) error {
					return snapshot.Verify(t.Context(), data, s, append([]snapshot.Option{snapshot.WithWarnings(warn)}, opts...)...)
				})), c.want)
			})
		}
	}
}

// A read without a schema knows no association's multiplicity.
func TestStat_JudgesNoRepeatedTarget(t *testing.T) {
	t.Parallel()
	_, doc := duplicateEdgeDoc(t)
	for name, edit := range map[string][2]string{
		"an edge":             {`"target_key":["u3"]`, `"target_key":["u1"]`},
		"a record":            {`"target_key":["u8"]`, `"target_key":["u9"]`},
		"a (one) association": {`"ONE_U":[{"target_type":2,"target_key":["u1"],"properties":{}}]`, `"ONE_U":[{"target_type":2,"target_key":["u1"],"properties":{}},{"target_type":2,"target_key":["u1"],"properties":{}}]`},
	} {
		_, err := snapshot.Stat(t.Context(), edited(t, doc, edit))
		require.NotErrorIs(t, err, diag.E_SNAPSHOT_MALFORMED, name)
		require.NotErrorIs(t, err, diag.E_GRAPH_CARDINALITY, name)
	}
	_, err := snapshot.Stat(t.Context(), doc)
	assert.NoError(t, err)
}

func TestRead_EachRefusalOfARootsRecordsNamesItsKey(t *testing.T) {
	t.Parallel()
	s, doc := duplicateEdgeDoc(t)
	for _, c := range []struct {
		name string
		edit [2]string
		code diag.Code
		want []diag.Detail
	}{
		{
			name: "a repeated edge",
			edit: [2]string{`"target_key":["u3"]`, `"target_key":["u1"]`},
			code: diag.E_SNAPSHOT_MALFORMED,
			want: []diag.Detail{
				{Key: diag.DetailKeyType, Value: "de#T"},
				{Key: diag.DetailKeyPK, Value: `["t1"]`},
				{Key: diag.DetailKeyRelation, Value: "TO_U"},
				{Key: diag.DetailKeyTargetPK, Value: `["u1"]`},
			},
		},
		{
			name: "a repeated record",
			edit: [2]string{`"target_key":["u8"]`, `"target_key":["u9"]`},
			code: diag.E_SNAPSHOT_MALFORMED,
			want: []diag.Detail{
				{Key: diag.DetailKeyType, Value: "de#T"},
				{Key: diag.DetailKeyPK, Value: `["t1"]`},
				{Key: diag.DetailKeyRelation, Value: "TO_U"},
				{Key: diag.DetailKeyTargetPK, Value: `["u9"]`},
			},
		},
		{
			name: "an overfull (one) association",
			edit: [2]string{`"ONE_U":[{"target_type":2,"target_key":["u1"],"properties":{}}]`, `"ONE_U":[{"target_type":2,"target_key":["u1"],"properties":{}},{"target_type":2,"target_key":["u3"],"properties":{}}]`},
			code: diag.E_GRAPH_CARDINALITY,
			want: []diag.Detail{
				{Key: diag.DetailKeyType, Value: "de#T"},
				{Key: diag.DetailKeyPK, Value: `["t1"]`},
				{Key: diag.DetailKeyRelation, Value: "ONE_U"},
			},
		},
	} {
		_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (graph.Snapshot, error) {
			return snapshot.Unmarshal(t.Context(), edited(t, doc, c.edit), s, snapshot.WithIntegrityCheck(false), snapshot.WithWarnings(warn))
		})
		var got [][]diag.Detail
		for issue := range res.Issues() {
			if issue.Code() == c.code {
				got = append(got, issue.Details())
			}
		}
		if assert.Len(t, got, 1, "%s %s %s", c.name, c.code, res) {
			assert.Equal(t, c.want, got[0], "%s %s %s", c.name, c.code, res)
		}
	}
}

const danglingKeySchema = `schema "dk"

type U {
	id String[2, 2] primary
}

type V {
	id String[2, 2] primary
	day Date primary
}

type W {
	day Date primary
}

type X {
	code String[3, 3] primary
}

type S {
	id UUID primary
	--> TO_U (_:many) U
}

type Y {
	at Timestamp primary
}

part type Line {
	n Integer[0, 5]
}

type T {
	id String primary
	age Integer[0, 150]
	score Integer
	*-> LINES (_:many) Line
	--> TO_U (_:many) U {
		w Integer[0, 5]
	}
	--> TO_V (_:many) V
	--> TO_W (_:many) W
	--> TO_X (_:many) X
	--> TO_S (_:many) S
	--> TO_Y (_:many) Y
	! "score low" score < 10
}
`

const sourceUUID = "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11"

// danglingKeyDoc marshals a root t1 with a resolved edge under each association, a composed Line and a
// target_missing record under TO_U naming u9. A second root S, keyed by sourceUUID, holds one edge to u2.
func danglingKeyDoc(t *testing.T) (schema.Schema, string) {
	t.Helper()
	ctx := t.Context()
	s, err := schema.LoadString(ctx, danglingKeySchema, "dk.yammm")
	require.NoError(t, err)
	v := instance.NewValidator(s)
	g := graph.New(s)
	for _, raw := range []struct {
		typ   string
		props map[string]any
	}{
		{"U", map[string]any{"id": "u1"}},
		{"U", map[string]any{"id": "u2"}},
		{"S", map[string]any{"id": sourceUUID, "to_u": []any{map[string]any{"_target_id": "u2"}}}},
		{"V", map[string]any{"id": "v1", "day": "2024-01-02"}},
		{"W", map[string]any{"day": "2024-01-02"}},
		{"X", map[string]any{"code": "abc"}},
		{"Y", map[string]any{"at": "2024-01-02T00:00:00Z"}},
		{"T", map[string]any{
			"id": "t1", "age": int64(30), "score": int64(1),
			"lines": []any{map[string]any{"n": int64(1)}},
			"to_u":  []any{map[string]any{"_target_id": "u1", "w": int64(1)}, map[string]any{"_target_id": "u9"}},
			"to_v":  []any{map[string]any{"_target_id": "v1", "_target_day": "2024-01-02"}},
			"to_w":  []any{map[string]any{"_target_day": "2024-01-02"}},
			"to_x":  []any{map[string]any{"_target_code": "abc"}},
			"to_s":  []any{map[string]any{"_target_id": sourceUUID}},
			"to_y":  []any{map[string]any{"_target_at": "2024-01-02T00:00:00Z"}},
		}},
	} {
		vi, err := v.ValidateOne(ctx, raw.typ, instance.RawInstance{Properties: raw.props})
		require.NoError(t, err, raw.typ)
		require.NoError(t, g.Add(ctx, vi), raw.typ)
	}
	doc, err := snapshot.Marshal(ctx, g.Snapshot())
	require.NoError(t, err)
	return s, string(doc)
}

// A key component that is not the text its kind stores is malformed wherever the key points. Otherwise the
// edge's key is judged at its address, so revalidation judges no component of it, and a target_missing
// record's key is judged unless a refused unit stands at its target.
func TestRead_AnEdgeThatNamesNoRootDrawsOneIssueForItsKey(t *testing.T) {
	t.Parallel()
	s, doc := danglingKeyDoc(t)
	const (
		edgeU  = `"target_key":["u1"]`
		edgeV  = `"target_key":["v1","2024-01-02"]`
		edgeW  = `"target_key":["2024-01-02"]`
		edgeX  = `"target_key":["abc"]`
		edgeS  = `"target_key":["` + sourceUUID + `"]`
		edgeY  = `"target_key":["2024-01-02T00:00:00Z"]`
		lostU9 = `"target_key":["u9"]`
	)
	dangling := func(phrase string) []string {
		return []string{diag.E_SNAPSHOT_DANGLING_REFERENCE.String() + ": edge target " + phrase}
	}
	malformed := func(messages ...string) []string {
		var got []string
		for _, m := range messages {
			got = append(got, diag.E_SNAPSHOT_MALFORMED.String()+": "+m)
		}
		return got
	}
	const (
		numberAtU = `edge 0 of dk#T[["t1"]] under "TO_U" carries target key [5], which holds component 0 as a JSON number; its key property "id" stores text`
		rootAt5   = `instance of dk#U stores key ["u1"], which component 0 disagrees with property "id", which holds [5]`
	)
	for _, c := range []struct {
		name  string
		edits [][2]string
		plain []string
		// reval is what a read under revalidation at Error adds to plain.
		reval []string
	}{
		{name: "untouched"},
		{
			name:  "a key that resolves to no root",
			edits: [][2]string{{edgeU, strings.Replace(edgeU, `"u1"`, `"u7"`, 1)}},
			plain: dangling(`dk#U[["u7"]]`),
		},
		{
			name:  "a number at a String key",
			edits: [][2]string{{edgeU, strings.Replace(edgeU, `"u1"`, `5`, 1)}},
			plain: malformed(numberAtU),
		},
		{
			name:  "a null at a String key",
			edits: [][2]string{{edgeU, strings.Replace(edgeU, `"u1"`, `null`, 1)}},
			plain: malformed(`edge 0 of dk#T[["t1"]] under "TO_U" carries target key [null], which holds component 0 as a JSON null; its key property "id" stores text`),
		},
		{
			name:  "a bool at a String key",
			edits: [][2]string{{edgeU, strings.Replace(edgeU, `"u1"`, `true`, 1)}},
			plain: malformed(`edge 0 of dk#T[["t1"]] under "TO_U" carries target key [true], which holds component 0 as a JSON boolean; its key property "id" stores text`),
		},
		{
			name:  "a number at a record's String key",
			edits: [][2]string{{lostU9, `"target_key":[5]`}},
			plain: malformed(`unresolved record 0 of dk#T[["t1"]] under "TO_U" carries target key [5], which holds component 0 as a JSON number; its key property "id" stores text`),
		},
		{
			name: "a number at a String key beside an invariant break",
			edits: [][2]string{
				{edgeU, strings.Replace(edgeU, `"u1"`, `5`, 1)},
				{`"score":1`, `"score":50`},
			},
			plain: malformed(numberAtU),
		},
		{
			name: "a number at a String key at the address a refused root states",
			edits: [][2]string{
				{edgeU, strings.Replace(edgeU, `"u1"`, `5`, 1)},
				{`"properties":{"id":"u1"}`, `"properties":{"id":5}`},
			},
			plain: malformed(numberAtU, rootAt5),
		},
		{
			name:  "a number at a record's String key beside an invariant break",
			edits: [][2]string{{lostU9, `"target_key":[5]`}, {`"score":1`, `"score":50`}},
			plain: malformed(`unresolved record 0 of dk#T[["t1"]] under "TO_U" carries target key [5], which holds component 0 as a JSON number; its key property "id" stores text`),
		},
		{
			name:  "a UUID key in upper case on an edge that names no types-table row",
			edits: [][2]string{{`"target_type":1,` + edgeS, `"target_type":null,"target_key":["` + strings.ToUpper(sourceUUID) + `"]`}},
			plain: malformed(
				`edge 0 of dk#T[["t1"]] under "TO_S" carries target key ["A0EEBC99-9C0B-4EF8-BB6D-6BB9BD… (40 bytes), which spells component 0 in a form its UUID key property "id" does not store`,
				`edge 0 under dk#T.TO_S carries no types-table row`),
		},
		{
			name:  "a number at the Date component of a composite key",
			edits: [][2]string{{edgeV, `"target_key":["v1",5]`}},
			plain: malformed(`edge 0 of dk#T[["t1"]] under "TO_V" carries target key ["v1",5], which holds component 1 as a JSON number; its key property "day" stores text`),
		},
		{
			name:  "a String key outside its length bounds",
			edits: [][2]string{{edgeX, `"target_key":["abcd"]`}},
			plain: dangling(`dk#X[["abcd"]]`),
		},
		{
			name:  "a Date key no calendar holds",
			edits: [][2]string{{edgeW, strings.Replace(edgeW, `"2024-01-02"`, `"2024-13-45"`, 1)}},
			plain: dangling(`dk#W[["2024-13-45"]]`),
		},
		{
			name:  "a composite key with one component its property refuses",
			edits: [][2]string{{edgeV, `"target_key":["v1","2024-13-45"]`}},
			plain: dangling(`dk#V[["v1","2024-13-45"]]`),
		},
		{
			name:  "a composite key with every component its property refuses",
			edits: [][2]string{{edgeV, `"target_key":["v10","2024-02-30"]`}},
			plain: dangling(`dk#V[["v10","2024-02-30"]]`),
		},
		{
			name: "a refused key beside a property its constraint refuses",
			edits: [][2]string{
				{edgeU, strings.Replace(edgeU, `"u1"`, `"u10"`, 1)},
				{`"age":30`, `"age":200`},
			},
			plain: dangling(`dk#U[["u10"]]`),
			reval: []string{diag.E_CONSTRAINT_FAIL.String() + `: revalidation of dk#T[["t1"]]: property "age"`},
		},
		{
			name: "a key that resolves to no root beside a composed child its constraint refuses",
			edits: [][2]string{
				{edgeU, strings.Replace(edgeU, `"u1"`, `"u7"`, 1)},
				{`"n":1`, `"n":9`},
			},
			plain: dangling(`dk#U[["u7"]]`),
			reval: []string{diag.E_CONSTRAINT_FAIL.String() + `: revalidation of dk#T[["t1"]]: `},
		},
		{
			name: "a refused key beside a composed child its constraint refuses",
			edits: [][2]string{
				{edgeU, strings.Replace(edgeU, `"u1"`, `"u10"`, 1)},
				{`"n":1`, `"n":9`},
			},
			plain: dangling(`dk#U[["u10"]]`),
			reval: []string{diag.E_CONSTRAINT_FAIL.String() + `: revalidation of dk#T[["t1"]]: `},
		},
		{
			name: "a refused key beside an invariant break",
			edits: [][2]string{
				{edgeU, strings.Replace(edgeU, `"u1"`, `"u10"`, 1)},
				{`"score":1`, `"score":50`},
			},
			plain: dangling(`dk#U[["u10"]]`),
			reval: []string{diag.E_INVARIANT_FAIL.String() + `: revalidation of dk#T[["t1"]]: `},
		},
		{
			name: "a refused key beside an edge property out of its bounds on the same edge",
			edits: [][2]string{
				{edgeU, strings.Replace(edgeU, `"u1"`, `"u10"`, 1)},
				{`"properties":{"w":1}`, `"properties":{"w":9}`},
			},
			plain: dangling(`dk#U[["u10"]]`),
			reval: []string{diag.E_CONSTRAINT_FAIL.String() + `: revalidation of dk#T[["t1"]]: edge property "w"`},
		},
		{
			name:  "a UUID key no UUID reads",
			edits: [][2]string{{edgeS, `"target_key":["zzz"]`}},
			plain: dangling(`dk#S[["zzz"]]`),
		},
		{
			name:  "a Timestamp key no Timestamp reads",
			edits: [][2]string{{edgeY, `"target_key":["2024-01-02 00:00"]`}},
			plain: dangling(`dk#Y[["2024-01-02 00:00"]]`),
		},
		{
			name:  "a Timestamp key naming the root's instant at another offset",
			edits: [][2]string{{edgeY, `"target_key":["2024-01-02T01:00:00+01:00"]`}},
			plain: dangling(`dk#Y[["2024-01-02T01:00:00+01:00"]]`),
		},
		{
			name:  "a refused key on the second edge of a list",
			edits: [][2]string{{edgeX, edgeX + `,"properties":{}},{"target_type":6,"target_key":["abcd"]`}},
			plain: dangling(`dk#X[["abcd"]]`),
		},
		{
			name: "a refused key on an edge of a source whose UUID key is spelled in upper case",
			edits: [][2]string{
				{`"key":["` + sourceUUID + `"]`, `"key":["` + strings.ToUpper(sourceUUID) + `"]`},
				{`"id":"` + sourceUUID + `"`, `"id":"` + strings.ToUpper(sourceUUID) + `"`},
				{`"target_key":["u2"]`, `"target_key":["u10"]`},
			},
			plain: append(dangling(`dk#U[["u10"]] in dk#S[["A0EEBC99`),
				diag.E_SNAPSHOT_MALFORMED.String()+`: instance of dk#S stores key ["A0EEBC99`),
		},
		{
			name: "a refused key at the address a refused root states",
			edits: [][2]string{
				{edgeU, `"target_key":["u10"]`},
				{`"properties":{"id":"u1"}`, `"properties":{"id":"u10"}`},
			},
			plain: []string{diag.E_SNAPSHOT_MALFORMED.String() + `: instance of dk#U stores key ["u1"], which component 0 disagrees with property "id"`},
		},
		{
			name: "a refused key at the address a refused root is stored at",
			edits: [][2]string{
				{edgeU, `"target_key":["u10"]`},
				{`"key":["u1"],"properties":{"id":"u1"}`, `"key":["u10"],"properties":{}`},
			},
			plain: []string{diag.E_SNAPSHOT_MALFORMED.String() + `: instance of dk#U stores key ["u10"], which cannot agree with key property "id": it is absent or null`},
		},
		{
			name: "a record with a refused key at the address a refused root states",
			edits: [][2]string{
				{lostU9, `"target_key":["u10"]`},
				{`"properties":{"id":"u1"}`, `"properties":{"id":"u10"}`},
			},
			plain: []string{diag.E_SNAPSHOT_MALFORMED.String() + `: instance of dk#U stores key ["u1"], which component 0 disagrees with property "id"`},
		},
		{
			name: "an edge and a record with a refused key at the address a refused root is stored at",
			edits: [][2]string{
				{edgeU, `"target_key":["u10"]`},
				{lostU9, `"target_key":["u10"]`},
				{`"key":["u1"],"properties":{"id":"u1"}`, `"key":["u10"],"properties":{}`},
			},
			plain: []string{diag.E_SNAPSHOT_MALFORMED.String() + `: instance of dk#U stores key ["u10"], which cannot agree with key property "id": it is absent or null`},
		},
		{
			name: "a refused key on a dangling edge beside a record holding the same key",
			edits: [][2]string{
				{edgeU, strings.Replace(edgeU, `"u1"`, `"u10"`, 1)},
				{lostU9, `"target_key":["u10"]`},
			},
			plain: dangling(`dk#U[["u10"]]`),
			reval: []string{diag.E_CONSTRAINT_FAIL.String() + `: revalidation of dk#T[["t1"]]: FK field "_target_id": string length 3 exceeds maximum 2`},
		},
		{
			name:  "a record whose key its property refuses",
			edits: [][2]string{{lostU9, `"target_key":["u10"]`}},
			reval: []string{diag.E_CONSTRAINT_FAIL.String() + `: revalidation of dk#T[["t1"]]: FK field "_target_id": string length 3 exceeds maximum 2`},
		},
		{
			name:  "a key of another arity",
			edits: [][2]string{{edgeU, strings.Replace(edgeU, `["u1"]`, `["u1","x"]`, 1)}},
			plain: []string{diag.E_SNAPSHOT_MALFORMED.String() + `: edge 0 of dk#T[["t1"]] under "TO_U" carries a 2-part target key`},
		},
		{
			name:  "a list at a key component",
			edits: [][2]string{{edgeU, strings.Replace(edgeU, `["u1"]`, `[["u1"]]`, 1)}},
			plain: []string{diag.E_SNAPSHOT_MALFORMED.String() + `: edge 0 of ["t1"] under "TO_U" carries target key [["u1"]], whose component 0 is not a scalar`},
		},
	} {
		data := []byte(editEach(t, doc, c.edits))
		for _, mode := range []struct {
			name string
			opts []snapshot.Option
			want []string
		}{
			{"plain", nil, c.plain},
			{"revalidate", []snapshot.Option{snapshot.WithRevalidation(diag.Error)}, slices.Concat(c.plain, c.reval)},
		} {
			opts := append([]snapshot.Option{snapshot.WithIntegrityCheck(false)}, mode.opts...)
			t.Run(c.name+"/Load/"+mode.name, func(t *testing.T) {
				t.Parallel()
				_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (graph.Snapshot, error) {
					return snapshot.Unmarshal(t.Context(), data, s, append([]snapshot.Option{snapshot.WithWarnings(warn)}, opts...)...)
				})
				matchIssues(t, readIssues(res), mode.want)
			})
			t.Run(c.name+"/Verify/"+mode.name, func(t *testing.T) {
				t.Parallel()
				matchIssues(t, readIssues(diagtest.CaptureErr(t, func(warn func(diag.Issue)) error {
					return snapshot.Verify(t.Context(), data, s, append([]snapshot.Option{snapshot.WithWarnings(warn)}, opts...)...)
				})), mode.want)
			})
		}
	}
}

// A map holds the relations, so the read repeats to catch an order that follows the map's.
func TestRead_EachRelationsDanglingEdgesAreJudged(t *testing.T) {
	t.Parallel()
	s, doc := danglingKeyDoc(t)
	data := []byte(editEach(t, doc, [][2]string{
		{`"target_key":["u1"]`, `"target_key":["u7"]`},
		{`"target_key":["abc"]`, `"target_key":["abcd"]`},
	}))
	want := []string{
		diag.E_SNAPSHOT_DANGLING_REFERENCE.String() + `: edge target dk#U[["u7"]]`,
		diag.E_SNAPSHOT_DANGLING_REFERENCE.String() + `: edge target dk#X[["abcd"]]`,
	}
	for range 20 {
		_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (graph.Snapshot, error) {
			return snapshot.Unmarshal(t.Context(), data, s, snapshot.WithIntegrityCheck(false), snapshot.WithRevalidation(diag.Error), snapshot.WithWarnings(warn))
		})
		matchIssues(t, readIssues(res), want)
	}
}
