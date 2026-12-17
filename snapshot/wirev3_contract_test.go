package snapshot_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/instancetest"
	"github.com/simon-lentz/yammm/internal/snapparts"
	"github.com/simon-lentz/yammm/internal/snappartstest"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/snapshot"
)

func wireTypeTable(t *testing.T, data []byte) []struct {
	Schema string `json:"schema"`
	Name   string `json:"name"`
} {
	t.Helper()
	var doc struct {
		Types []struct {
			Schema string `json:"schema"`
			Name   string `json:"name"`
		} `json:"types"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("unmarshal types table: %v", err)
	}
	return doc.Types
}

// duplicateOfAComposingRoot builds a Parent holding Child c1, and a duplicate of that Parent.
func duplicateOfAComposingRoot(t *testing.T) graph.Snapshot {
	t.Helper()
	ctx := context.Background()
	s := testSchemaWithComposition(t)

	g := graph.New(s)
	if err := g.Add(ctx, instancetest.Valid(t, s, "Parent", map[string]any{
		"id": "p1", "name": "Root",
		"children": []any{map[string]any{"id": "c1", "value": "first"}},
	})); err != nil {
		t.Fatalf("Add parent: %v", err)
	}
	if err := g.Add(ctx, mustValidInstance(t, s, "Parent", []any{"p1"}, map[string]any{"name": "Again"})); err == nil {
		t.Fatal("a second Parent at p1 must report a duplicate")
	}

	snap := g.Snapshot()
	if n := len(slices.Collect(snap.Duplicates())); n != 1 {
		t.Fatalf("snapshot holds %d duplicates, want 1", n)
	}
	return snap
}

func v3Doc(t *testing.T) []byte {
	t.Helper()
	ctx := context.Background()
	data, err := snapshot.Marshal(ctx, duplicateOfAComposingRoot(t))
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return data
}

func TestWireV3_DuplicateGroupEntryIsReported(t *testing.T) {
	ctx := context.Background()
	s := testSchemaWithComposition(t)
	data := v3Doc(t)

	// Spliced, since a map round trip loses the top-level key order.
	const boundary = `],"diagnostics":`
	idx := bytes.Index(data, []byte(boundary))
	if idx < 0 {
		t.Fatalf("fixture shape changed; %s not found in:\n%s", boundary, data)
	}
	edited := append(append([]byte{}, data[:idx]...), append([]byte(`,{"type":1,"items":[]}`), data[idx:]...)...)

	_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (graph.Snapshot, error) {
		return snapshot.Unmarshal(ctx, edited, s, snapshot.WithIntegrityCheck(false), snapshot.WithWarnings(warn))
	})
	if !hasCode(res, diag.E_SNAPSHOT_MALFORMED) {
		t.Errorf("two instances entries referencing one table row loaded without %s: %v",
			diag.E_SNAPSHOT_MALFORMED, res)
	}
}

// A root instance takes its type from its position, and a composed child has none to take one from.
func TestWireV3_ComposedChildWithoutTypeIsReported(t *testing.T) {
	ctx := context.Background()
	s := testSchemaWithComposition(t)
	data := v3Doc(t)

	compact := new(bytes.Buffer)
	if err := json.Compact(compact, data); err != nil {
		t.Fatalf("compact: %v", err)
	}
	body := compact.String()
	const anchor = `"CHILDREN":[{"key":["c1"],"type":`
	idx := strings.Index(body, anchor)
	if idx < 0 {
		t.Fatalf("fixture shape changed; %s not found in:\n%s", anchor, body)
	}
	end := strings.Index(body[idx+len(anchor):], ",")
	if end < 0 {
		t.Fatalf("fixture shape changed; no field terminator after %s", anchor)
	}
	stripped := body[:idx+len(`"CHILDREN":[{"key":["c1"],`)] + body[idx+len(anchor)+end+1:]

	_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (graph.Snapshot, error) {
		return snapshot.Unmarshal(ctx, []byte(stripped), s, snapshot.WithIntegrityCheck(false), snapshot.WithWarnings(warn))
	})
	if !hasCode(res, diag.E_SNAPSHOT_MALFORMED) {
		t.Errorf("a composed child carrying no type index loaded without %s: %v",
			diag.E_SNAPSHOT_MALFORMED, res)
	}
}

// Two types can share a bare name, so ordering on the name is not a total order over the rows.
func TestWireV3_TableIsOrderedByIdentity(t *testing.T) {
	ctx := context.Background()
	s := loadIdentitySchema(t)

	built, _, _ := sameNameBeacons(t, s)
	data, err := snapshot.Marshal(ctx, built)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	table := wireTypeTable(t, data)
	if len(table) < 2 {
		t.Fatalf("fixture is vacuous: table holds %d rows, want at least 2", len(table))
	}

	var sameName int
	for _, row := range table {
		if row.Name == table[0].Name {
			sameName++
		}
	}
	if sameName < 2 {
		t.Fatalf("fixture is vacuous: no two rows share a name:\n%s", data)
	}

	for i := 1; i < len(table); i++ {
		prev := table[i-1].Schema + "#" + table[i-1].Name
		cur := table[i].Schema + "#" + table[i].Name
		if prev >= cur {
			t.Errorf("table row %d (%s) does not follow row %d (%s) in identity order",
				i, cur, i-1, prev)
		}
	}

	// A comparator that ties on the name leaves the tie to map iteration order.
	for range 8 {
		again, err := snapshot.Marshal(ctx, built)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		if !bytes.Equal(data, again) {
			t.Fatalf("Marshal is not deterministic for two types rendering one tag:\nfirst:\n%s\nlater:\n%s", data, again)
		}
	}
}

// The schema moved, and rebinding by bare name would be silent.
func TestWireV4_UnresolvableSchemaNameIsReported(t *testing.T) {
	ctx := context.Background()
	s := testSchemaWithComposition(t)
	data := v3Doc(t)

	const rooted = "Parent"
	row := -1
	for i, e := range wireTypeTable(t, data) {
		if e.Name == rooted {
			row = i
		}
	}
	if row < 0 {
		t.Fatalf("fixture carries no %s row:\n%s", rooted, data)
	}

	moved := bytes.Replace(data,
		[]byte(`{"schema":"`+wireTypeTable(t, data)[row].Schema+`","name":"`+rooted+`"`),
		[]byte(`{"schema":"nonexistent_moved","name":"`+rooted+`"`), 1)
	if bytes.Equal(moved, data) {
		t.Fatalf("fixture shape changed; %s row not found in:\n%s", rooted, data)
	}

	loaded, res := diagtest.Capture(t, func(warn func(diag.Issue)) (graph.Snapshot, error) {
		return snapshot.Unmarshal(ctx, moved, s, snapshot.WithIntegrityCheck(false), snapshot.WithWarnings(warn))
	})
	if !hasCode(res, diag.E_SNAPSHOT_UNKNOWN_TYPE) {
		t.Errorf("a moved schema path loaded without %s: %v", diag.E_SNAPSHOT_UNKNOWN_TYPE, res)
	}
	if diagtest.Err(res) == nil || !loaded.IsZero() {
		t.Errorf("a row the closure does not declare must refuse the document, not rebind it: %v", res)
	}
}

func TestWireV3_UnknownTableRowIsReported(t *testing.T) {
	ctx := context.Background()
	s := testSchemaWithComposition(t)
	data := v3Doc(t)

	table := wireTypeTable(t, data)
	if len(table) == 0 {
		t.Fatal("fixture carries no types table")
	}
	ghosted := bytes.Replace(data,
		[]byte(`"name":"`+table[0].Name+`"`),
		[]byte(`"name":"NoSuchTypeAnywhere"`), 1)
	if bytes.Equal(ghosted, data) {
		t.Fatalf("fixture shape changed; name not found in:\n%s", data)
	}

	loaded, res := diagtest.Capture(t, func(warn func(diag.Issue)) (graph.Snapshot, error) {
		return snapshot.Unmarshal(ctx, ghosted, s, snapshot.WithIntegrityCheck(false), snapshot.WithWarnings(warn))
	})
	if !hasCode(res, diag.E_SNAPSHOT_UNKNOWN_TYPE) {
		t.Errorf("a types table row naming nothing loaded without %s: %v",
			diag.E_SNAPSHOT_UNKNOWN_TYPE, res)
	}
	if diagtest.Err(res) == nil || !loaded.IsZero() {
		t.Errorf("a row that denotes no type must refuse the document, not annotate it: %v", res)
	}
}

// It holds no instances, so it takes no instances entry.
func TestWireV3_TableCarriesUnresolvedTargetTypes(t *testing.T) {
	ctx := context.Background()
	s := testSchema(t)

	snap := buildSnapshot(t, s,
		mustValidInstanceWithEdge(t, s, "Person", []any{"p1"},
			map[string]any{"name": "Alice"}, "EMPLOYER", [][]any{{"c-missing"}}))
	if len(slices.Collect(snap.Unresolved())) == 0 {
		t.Fatal("fixture is vacuous: no unresolved edge")
	}

	data, err := snapshot.Marshal(ctx, snap)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	var company bool
	for _, row := range wireTypeTable(t, data) {
		if row.Name == "Company" {
			company = true
		}
	}
	if !company {
		t.Errorf("the unresolved edge's target type took no table row:\n%s", data)
	}

	if _, err := snapshot.Unmarshal(ctx, data, s); err != nil {
		t.Errorf("the document does not read back: %v", err)
	}
}

// sectionRange returns the bytes of one top-level section, from the comma before its key through the end of
// its value. It relies on the fixed key order and fails when that moves.
func sectionRange(t *testing.T, data []byte, key string) (int, int) {
	t.Helper()
	anchor := fmt.Sprintf(`,%q:`, key)
	start := bytes.Index(data, []byte(anchor))
	if start < 0 {
		t.Fatalf("fixture shape changed; %s not found in:\n%s", anchor, data)
	}
	switch key {
	case "instances":
		end := bytes.Index(data, []byte(`,"diagnostics":`))
		if end < start {
			t.Fatalf("fixture shape changed; diagnostics does not follow instances in:\n%s", data)
		}
		return start, end
	case "diagnostics":
		if !bytes.HasSuffix(data, []byte("}")) {
			t.Fatalf("fixture shape changed; document does not end with a brace:\n%s", data)
		}
		return start, len(data) - 1
	default:
		t.Fatalf("sectionRange does not handle %q", key)
		return 0, 0
	}
}

// dropSection splices out one top-level section, since a map round trip loses the key order.
func dropSection(t *testing.T, data []byte, key string) []byte {
	t.Helper()
	start, end := sectionRange(t, data, key)
	return append(append([]byte{}, data[:start]...), data[end:]...)
}

func nullSection(t *testing.T, data []byte, key string) []byte {
	t.Helper()
	start, end := sectionRange(t, data, key)
	out := append([]byte{}, data[:start]...)
	out = append(out, fmt.Sprintf(`,%q:null`, key)...)
	return append(out, data[end:]...)
}

func TestWireV3_AbsentSectionIsMalformed(t *testing.T) {
	ctx := context.Background()
	s := testSchemaWithComposition(t)
	data := v3Doc(t)

	// An absent section and a null one draw the same code, so the reason tells the two guards apart.
	cases := []struct {
		name       string
		section    string
		null       bool
		wantReason string
	}{
		{"instances absent", "instances", false, `top-level key 2 is "diagnostics", expected "instances"`},
		{"instances null", "instances", true, `top-level key "instances" is null`},
		{"diagnostics absent", "diagnostics", false, `document carries 3 top-level keys, expected 4; "diagnostics" is missing`},
		{"diagnostics null", "diagnostics", true, `top-level key "diagnostics" is null`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			edited := dropSection(t, data, tc.section)
			if tc.null {
				edited = nullSection(t, data, tc.section)
			}
			if bytes.Equal(edited, data) {
				t.Fatalf("edit is vacuous: the document is unchanged")
			}

			loaded, res := diagtest.Capture(t, func(warn func(diag.Issue)) (graph.Snapshot, error) {
				return snapshot.Unmarshal(ctx, edited, s, snapshot.WithIntegrityCheck(false), snapshot.WithWarnings(warn))
			})
			if !hasMalformedReason(res, tc.wantReason) {
				t.Errorf("Load did not report %q: %v", tc.wantReason, res)
			}
			if !loaded.IsZero() {
				t.Errorf("Load returned a snapshot beside a malformed document")
			}

			vres := diagtest.CaptureErr(t, func(warn func(diag.Issue)) error {
				return snapshot.Verify(ctx, edited, s, snapshot.WithIntegrityCheck(false), snapshot.WithWarnings(warn))
			})
			if !hasMalformedReason(vres, tc.wantReason) {
				t.Errorf("Verify did not report %q: %v", tc.wantReason, vres)
			}

			info, ires := diagtest.Issues(t, func() (*snapshot.Info, error) {
				return snapshot.Stat(ctx, edited)
			})
			if !hasMalformedReason(ires, tc.wantReason) {
				t.Errorf("Info did not report %q: %v", tc.wantReason, ires)
			}
			if info != nil {
				t.Errorf("Info returned a summary beside a malformed document")
			}
		})
	}
}

func hasMalformedReason(result diag.Result, reason string) bool {
	for issue := range result.Issues() {
		if issue.Code() == diag.E_SNAPSHOT_MALFORMED && strings.Contains(issue.Message(), reason) {
			return true
		}
	}
	return false
}

// The control: an empty snapshot writes both sections present and empty.
func TestWireV3_EmptySectionsAreNotAbsence(t *testing.T) {
	ctx := context.Background()
	s := testSchemaWithComposition(t)

	data, err := snapshot.Marshal(ctx, buildSnapshot(t, s))
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !bytes.Contains(data, []byte(`"instances":[]`)) {
		t.Fatalf("fixture is vacuous: an empty snapshot did not write an empty instances section:\n%s", data)
	}
	if !bytes.Contains(data, []byte(`"diagnostics":`)) {
		t.Fatalf("fixture is vacuous: no diagnostics section:\n%s", data)
	}

	if loaded, err := snapshot.Unmarshal(ctx, data, s); err != nil || loaded.IsZero() {
		t.Errorf("Load refused a document whose sections are present and empty: %v", err)
	}
	if err := snapshot.Verify(ctx, data, s); err != nil {
		t.Errorf("Verify refused a document whose sections are present and empty: %v", err)
	}
	if info, err := snapshot.Stat(ctx, data); err != nil || info == nil {
		t.Errorf("Info refused a document whose sections are present and empty: %v", err)
	}
}

func TestWireV3_UnresolvedReasonBindsItsPayload(t *testing.T) {
	ctx := context.Background()
	s := testSchema(t)

	data, err := snapshot.Marshal(ctx, buildSnapshot(t, s,
		mustValidInstance(t, s, "Person", []any{"p1"}, map[string]any{"name": "Alice"})))
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !bytes.Contains(data, []byte(`"reason":"absent"`)) {
		t.Fatalf("fixture is vacuous: no absent unresolved record:\n%s", data)
	}

	cases := []struct {
		name string
		from string
		to   string
	}{
		{"an unknown reason", `"reason":"absent"`, `"reason":"invented"`},
		{"absent carrying a target key", `"target_key":null`, `"target_key":["X"]`},
		{"absent carrying properties", `"reason":"absent"`, `"reason":"absent","properties":{"since":2020}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			edited := bytes.Replace(data, []byte(tc.from), []byte(tc.to), 1)
			if bytes.Equal(edited, data) {
				t.Fatalf("fixture shape changed; %s not found in:\n%s", tc.from, data)
			}
			if _, res := diagtest.Capture(t, func(warn func(diag.Issue)) (graph.Snapshot, error) {
				return snapshot.Unmarshal(ctx, edited, s, snapshot.WithIntegrityCheck(false), snapshot.WithWarnings(warn))
			}); !hasCode(res, diag.E_SNAPSHOT_MALFORMED) {
				t.Errorf("Load accepted it without %s: %v", diag.E_SNAPSHOT_MALFORMED, res)
			}
			if res := diagtest.CaptureErr(t, func(warn func(diag.Issue)) error {
				return snapshot.Verify(ctx, edited, s, snapshot.WithIntegrityCheck(false), snapshot.WithWarnings(warn))
			}); !hasCode(res, diag.E_SNAPSHOT_MALFORMED) {
				t.Errorf("Verify accepted it without %s: %v", diag.E_SNAPSHOT_MALFORMED, res)
			}
		})
	}
}

// rootDuplicateDoc marshals a snapshot holding a root primary-key collision.
func rootDuplicateDoc(t *testing.T) ([]byte, schema.Schema) {
	t.Helper()
	ctx := context.Background()
	s := testSchema(t)
	snap := buildSnapshot(t, s,
		mustValidInstance(t, s, "Person", []any{"p1"}, map[string]any{"name": "Alice"}),
		mustValidInstance(t, s, "Person", []any{"p1"}, map[string]any{"name": "Bob"}))
	data, err := snapshot.Marshal(ctx, snap)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !bytes.Contains(data, []byte(`"duplicates":[{`)) {
		t.Fatalf("fixture is vacuous: no duplicate record:\n%s", data)
	}
	return data, s
}

// Splicing the fields at once would leave each disjunct of the guard unpinned.
func TestWireV3_StrayParentCoordinateIsReported(t *testing.T) {
	ctx := context.Background()
	data, s := rootDuplicateDoc(t)

	cases := []struct {
		name  string
		field string
	}{
		{"parent_type alone", `"parent_type":0,`},
		{"parent_key alone", `"parent_key":["p1"],`},
		{"relation alone", `"relation":"EMPLOYER",`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			const anchor = `"duplicates":[{`
			idx := bytes.Index(data, []byte(anchor))
			if idx < 0 {
				t.Fatalf("fixture shape changed; %s not found in:\n%s", anchor, data)
			}
			cut := idx + len(anchor)
			edited := append(append([]byte{}, data[:cut]...), append([]byte(tc.field), data[cut:]...)...)

			if _, res := diagtest.Capture(t, func(warn func(diag.Issue)) (graph.Snapshot, error) {
				return snapshot.Unmarshal(ctx, edited, s, snapshot.WithIntegrityCheck(false), snapshot.WithWarnings(warn))
			}); !hasMalformedReason(res, "states a parent or a relation") {
				t.Errorf("Load accepted a duplicate carrying %s: %v", tc.field, res)
			}
		})
	}
}

// The record is a root's, it loads, and the next Marshal drops the member.
func TestWireV3_AnEmptyParentCoordinateStatesNone(t *testing.T) {
	ctx := t.Context()
	data, s := rootDuplicateDoc(t)
	for _, field := range []string{`"parent_type":null,`, `"parent_key":null,`, `"parent_key":[],`, `"relation":"",`} {
		t.Run(field, func(t *testing.T) {
			edited := bytes.Replace(data, []byte(`"duplicates":[{`), []byte(`"duplicates":[{`+field), 1)
			snap, err := snapshot.Unmarshal(ctx, edited, s, snapshot.WithIntegrityCheck(false))
			if err != nil {
				t.Fatalf("Load: %s", err)
			}
			again, err := snapshot.Marshal(ctx, snap)
			if err != nil {
				t.Fatalf("Marshal: %s", err)
			}
			if !bytes.Equal(again, data) {
				t.Errorf("the next Marshal wrote\n%s\nwant\n%s", again, data)
			}
		})
	}
}

// A reader that bound a negative row to row 0 would read every reference as the first type.
func TestWireV3_NegativeRowIndexIsMalformed(t *testing.T) {
	ctx := context.Background()
	s := testSchemaWithComposition(t)
	data := v3Doc(t)

	marker := []byte(`"instances":[{"type":`)
	at := bytes.Index(data, marker)
	if at < 0 {
		t.Fatalf("instances section does not start with a group entry: %s", data)
	}
	end := at + len(marker)
	for end < len(data) && data[end] >= '0' && data[end] <= '9' {
		end++
	}
	edited := append(append([]byte{}, data[:at+len(marker)]...), append([]byte("-1"), data[end:]...)...)
	if bytes.Equal(edited, data) {
		t.Fatalf("edit is vacuous: the document is unchanged")
	}

	const wantReason = "instances entry 0 references types table row -1"

	loaded, res := diagtest.Capture(t, func(warn func(diag.Issue)) (graph.Snapshot, error) {
		return snapshot.Unmarshal(ctx, edited, s, snapshot.WithIntegrityCheck(false), snapshot.WithWarnings(warn))
	})
	if !hasMalformedReason(res, wantReason) {
		t.Errorf("Load did not report %q: %v", wantReason, res)
	}
	if !loaded.IsZero() {
		t.Errorf("Load returned a snapshot for a negative row reference")
	}

	vres := diagtest.CaptureErr(t, func(warn func(diag.Issue)) error {
		return snapshot.Verify(ctx, edited, s, snapshot.WithIntegrityCheck(false), snapshot.WithWarnings(warn))
	})
	if !hasMalformedReason(vres, wantReason) {
		t.Errorf("Verify did not report %q: %v", wantReason, vres)
	}
}

// The byte fixpoint cannot detect the loss, because dropping the group cancels across both generations of the
// round trip.
func TestWireV3_InstancelessTypeEmitsAnEmptyGroup(t *testing.T) {
	ctx := context.Background()
	s := testSchema(t)

	populated := mustTypeID(t, s, "Person")
	empty := mustTypeID(t, s, "Company")

	built := snappartstest.Loaded(t, s, snapparts.Parts{
		Types: []schema.TypeID{populated, empty},
		Instances: []snapparts.Instance{
			{
				TypeID:     populated,
				PrimaryKey: immutable.WrapKey([]any{"p1"}),
				Properties: immutable.WrapProperties(map[string]any{"id": "p1"}),
			},
		},
		// Graph.Add records a required association the data does not name.
		Unresolved: []snapparts.Unresolved{{
			SourceType: populated, SourceKey: immutable.WrapKey([]any{"p1"}), Relation: "EMPLOYER", Reason: "absent",
		}},
	})

	emptyRow := -1
	data, err := snapshot.Marshal(ctx, built)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for i, e := range wireTypeTable(t, data) {
		if e.Name == "Company" {
			emptyRow = i
		}
	}
	if emptyRow < 0 {
		t.Fatalf("an instance-less type left the types table entirely:\n%s", data)
	}

	want := fmt.Sprintf(`{"type":%d,"items":[]}`, emptyRow)
	if !strings.Contains(string(data), want) {
		t.Errorf("instance-less type did not emit %s:\n%s", want, data)
	}
}
