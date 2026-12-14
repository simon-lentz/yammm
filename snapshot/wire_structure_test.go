package snapshot_test

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/snapparts"
	"github.com/simon-lentz/yammm/internal/snappartstest"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/snapshot"
)

// Each probe drives a document through Marshal, Load and Verify and asserts the outcome as a signature. A
// diagnostic pins a guard, and a clean signature pins an acceptance.

// sigOf renders a result as sorted severity:code atoms with multiplicities.
func sigOf(res diag.Result) string {
	counts := map[string]int{}
	for issue := range res.Issues() {
		counts[strings.ToLower(issue.Severity().String())+":"+issue.Code().String()]++
	}
	if len(counts) == 0 {
		return "ok"
	}
	atoms := slices.Sorted(maps.Keys(counts))
	for i, a := range atoms {
		if counts[a] > 1 {
			atoms[i] = fmt.Sprintf("%s x%d", a, counts[a])
		}
	}
	return strings.Join(atoms, " ")
}

func expectOutcome(t *testing.T, want, got string) {
	t.Helper()
	if got != want {
		t.Errorf("probe outcome moved\n  want: %s\n  got:  %s", want, got)
	}
}

// spliceOnce fails when the anchor is absent or ambiguous, since a probe that edits the wrong bytes proves
// nothing.
func spliceOnce(t *testing.T, data []byte, anchor, replacement string) []byte {
	t.Helper()
	switch n := bytes.Count(data, []byte(anchor)); n {
	case 1:
		return bytes.Replace(data, []byte(anchor), []byte(replacement), 1)
	default:
		t.Fatalf("fixture shape changed; anchor %q occurs %d times in:\n%s", anchor, n, data)
		return nil
	}
}

func loadAndVerify(ctx context.Context, t *testing.T, data []byte, s schema.Schema) (loadSig, verifySig string, loaded graph.Snapshot) {
	t.Helper()
	snap, loadRes := diagtest.Capture(t, func(warn func(diag.Issue)) (graph.Snapshot, error) {
		return snapshot.Unmarshal(ctx, data, s, snapshot.WithIntegrityCheck(false), snapshot.WithWarnings(warn))
	})
	verifyRes := diagtest.CaptureErr(t, func(warn func(diag.Issue)) error {
		return snapshot.Verify(ctx, data, s, snapshot.WithIntegrityCheck(false), snapshot.WithWarnings(warn))
	})
	return sigOf(loadRes), sigOf(verifyRes), snap
}

func marshalParts(ctx context.Context, t *testing.T, s schema.Schema, parts snapparts.Parts) []byte {
	t.Helper()
	built := snappartstest.Loaded(t, s, parts)
	data, readErr := snapshot.Marshal(ctx, built)
	if err := readErr; err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return data
}

// ident renders an identity as name@source-basename, so it does not depend on where the repository is checked
// out.
func ident(id schema.TypeID) string {
	if id.IsZero() {
		return "<zero>"
	}
	return id.Name() + "@" + filepath.Base(id.SchemaPath().String())
}

func TestWireProbe_DuplicateTypeDiffersFromConflict(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := testSchemaWithComposition(t)
	data, err := snapshot.Marshal(ctx, duplicateOfAComposingRoot(t))
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	edited := spliceOnce(t, data, `"duplicates":[{"type":1,`, `"duplicates":[{"type":0,`)
	loadSig, verifySig, _ := loadAndVerify(ctx, t, edited, s)
	expectOutcome(t, "load[error:E_SNAPSHOT_INVALID_ROOT error:E_SNAPSHOT_MALFORMED] verify[error:E_SNAPSHOT_INVALID_ROOT error:E_SNAPSHOT_MALFORMED]",
		"load["+loadSig+"] verify["+verifySig+"]")
}

func TestWireProbe_DuplicateRelationWithoutParent(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := loadIdentitySchema(t)

	data := rootDupDoc(ctx, t, s)
	edited := spliceOnce(t, data, `"conflict":{`, `"relation":"PARTS","conflict":{`)
	loadSig, verifySig, _ := loadAndVerify(ctx, t, edited, s)
	expectOutcome(t, "load[error:E_SNAPSHOT_MALFORMED] verify[error:E_SNAPSHOT_MALFORMED]", "load["+loadSig+"] verify["+verifySig+"]")
}

func nestedDoc(ctx context.Context, t *testing.T, s schema.Schema) []byte {
	t.Helper()
	rootID := mustTypeID(t, s, "Root")
	parts := snapparts.Parts{
		Types: []schema.TypeID{rootID},
		Instances: []snapparts.Instance{
			{
				TypeID:     rootID,
				PrimaryKey: immutable.WrapKey([]any{"r1"}),
				Properties: immutable.WrapProperties(map[string]any{"id": "r1"}),
				Composed: map[string][]snapparts.Instance{
					"MID": {{
						TypeID:     mustTypeID(t, s, "Mid"),
						PrimaryKey: immutable.WrapKey([]any{"m1"}),
						Properties: immutable.WrapProperties(map[string]any{"id": "m1"}),
						Composed: map[string][]snapparts.Instance{
							"LEAF": {{
								TypeID:     mustTypeID(t, s, "Leaf"),
								PrimaryKey: immutable.WrapKey([]any{"l1"}),
								Properties: immutable.WrapProperties(map[string]any{"id": "l1", "label": "deep"}),
							}},
						},
					}},
				},
			},
		},
	}
	return marshalParts(ctx, t, s, parts)
}

// The table is the document's denotation, so the row must survive the trip.
func TestWireProbe_TypesTableWiderThanInstances(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := loadIdentitySchema(t)
	anchorID := mustTypeIDIn(t, s, "", "Anchor")
	basinID := mustTypeIDIn(t, s, "base", "Basin")

	first := marshalParts(ctx, t, s, snapparts.Parts{
		Types: []schema.TypeID{anchorID, basinID},
		Instances: []snapparts.Instance{
			{
				TypeID:     anchorID,
				PrimaryKey: immutable.WrapKey([]any{"a1"}),
				Properties: immutable.WrapProperties(map[string]any{"id": "a1", "depth": float64(3)}),
			},
		},
	})

	loaded, readErr := snapshot.Unmarshal(ctx, first, s)
	if err := readErr; err != nil {
		t.Fatalf("load: %v", err)
	}
	second, readErr := snapshot.Marshal(ctx, loaded)
	if err := readErr; err != nil {
		t.Fatalf("second marshal: %v", err)
	}

	fact := "fixpoint holds"
	if !bytes.Equal(first, second) {
		fact = fmt.Sprintf("fixpoint broken: types %d -> %d", 2, len(loaded.Types()))
	}
	expectOutcome(t, "fixpoint holds", fact)
	if !slices.Contains(loaded.Types(), basinID) {
		t.Errorf("the instance-less type did not survive the round trip; loaded types: %v", loaded.Types())
	}
}

// The entry schema also declares the row's bare type name, so what the reader binds says which rule it
// followed.
func TestWireProbe_TableRowStaleSchemaName(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := loadIdentitySchema(t)
	siteID := mustTypeIDIn(t, s, "", "Site")
	basePartID := mustTypeIDIn(t, s, "base", "Part")

	data := marshalParts(ctx, t, s, snapparts.Parts{
		Types: []schema.TypeID{siteID},
		Instances: []snapparts.Instance{
			{
				TypeID:     siteID,
				PrimaryKey: immutable.WrapKey([]any{"s1"}),
				Properties: immutable.WrapProperties(map[string]any{"id": "s1"}),
				Composed: map[string][]snapparts.Instance{
					"IMPORTED": {{
						TypeID:     basePartID,
						PrimaryKey: immutable.WrapKey([]any{"bp1"}),
						Properties: immutable.WrapProperties(map[string]any{"name": "bp1", "mass": float64(2)}),
					}},
				},
			},
		},
	})

	edited := spliceOnce(t, data, `"schema":"base","name":"Part"`, `"schema":"ghost","name":"Part"`)
	loadSig, verifySig, loaded := loadAndVerify(ctx, t, edited, s)
	fact := ""
	if !loaded.IsZero() {
		if site, ok := loaded.InstanceByKey(siteID, graph.FormatKey("s1")); ok {
			for child := range site.Composed("IMPORTED") {
				fact = "; child bound to " + ident(child.TypeID())
			}
		}
	}
	expectOutcome(t, "load[error:E_SNAPSHOT_UNKNOWN_TYPE] verify[error:E_SNAPSHOT_UNKNOWN_TYPE]", "load["+loadSig+"] verify["+verifySig+"]"+fact)
}

func TestWireProbe_RootTypeIndexContradictsSection(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := loadIdentitySchema(t)
	anchorID := mustTypeIDIn(t, s, "", "Anchor")
	basinID := mustTypeIDIn(t, s, "base", "Basin")

	data := marshalParts(ctx, t, s, snapparts.Parts{
		Types: []schema.TypeID{anchorID, basinID},
		Instances: []snapparts.Instance{
			{
				TypeID:     anchorID,
				PrimaryKey: immutable.WrapKey([]any{"a1"}),
				Properties: immutable.WrapProperties(map[string]any{"id": "a1", "depth": float64(3)}),
			},
			{
				TypeID:     basinID,
				PrimaryKey: immutable.WrapKey([]any{"b1"}),
				Properties: immutable.WrapProperties(map[string]any{"id": "b1", "area": float64(7)}),
			},
		},
	})

	edited := spliceOnce(t, data, `{"key":["a1"],"properties"`, `{"key":["a1"],"type":0,"properties"`)
	loadSig, verifySig, loaded := loadAndVerify(ctx, t, edited, s)
	fact := ""
	if !loaded.IsZero() {
		if _, ok := loaded.InstanceByKey(anchorID, graph.FormatKey("a1")); ok {
			fact = "; bound to section row " + ident(anchorID)
		}
		if _, ok := loaded.InstanceByKey(basinID, graph.FormatKey("a1")); ok {
			fact = "; bound to declared index " + ident(basinID)
		}
	}
	expectOutcome(t, "load[error:E_SNAPSHOT_TYPE_MISMATCH] verify[error:E_SNAPSHOT_TYPE_MISMATCH]", "load["+loadSig+"] verify["+verifySig+"]"+fact)
}

// The denoted type is Anchor and the one root is a Site.
func TestWireProbe_RootOutsideTheTypesTableKeepsItsIdentity(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := loadIdentitySchema(t)
	anchorID := mustTypeIDIn(t, s, "", "Anchor")
	siteID := mustTypeIDIn(t, s, "", "Site")

	data := marshalParts(ctx, t, s, snapparts.Parts{
		Types: []schema.TypeID{anchorID},
		Instances: []snapparts.Instance{
			{
				TypeID:     siteID,
				PrimaryKey: immutable.WrapKey([]any{"x1"}),
				Properties: immutable.WrapProperties(map[string]any{"id": "x1"}),
			},
		},
	})

	loadSig, verifySig, loaded := loadAndVerify(ctx, t, data, s)
	fact := ""
	if !loaded.IsZero() {
		if _, ok := loaded.InstanceByKey(anchorID, graph.FormatKey("x1")); ok {
			fact = "; went in as " + ident(siteID) + ", returned as " + ident(anchorID)
		}
		if _, ok := loaded.InstanceByKey(siteID, graph.FormatKey("x1")); ok {
			fact = "; identity preserved as " + ident(siteID)
		}
	}
	expectOutcome(t, "load[ok] verify[ok]; identity preserved as Site@entry.yammm", "load["+loadSig+"] verify["+verifySig+"]"+fact)
}

func edgeDoc(ctx context.Context, t *testing.T, s schema.Schema) []byte {
	t.Helper()
	basinID := mustTypeIDIn(t, s, "base", "Basin")
	basin := func(key string) snapparts.Instance {
		return snapparts.Instance{
			TypeID:     basinID,
			PrimaryKey: immutable.WrapKey([]any{key}),
			Properties: immutable.WrapProperties(map[string]any{"id": key, "area": float64(1)}),
		}
	}
	return marshalParts(ctx, t, s, snapparts.Parts{
		Types: []schema.TypeID{basinID},
		Instances: []snapparts.Instance{
			basin("b1"),
			basin("b2"),
		},
		Edges: []snapparts.Edge{{
			Relation:   "NEAR",
			SourceType: basinID,
			SourceKey:  immutable.WrapKey([]any{"b1"}),
			TargetKey:  immutable.WrapKey([]any{"b2"}),
			Properties: immutable.WrapProperties(map[string]any{"strength": float64(1)}),
		}},
	})
}

func unresolvedDoc(ctx context.Context, t *testing.T, s schema.Schema) []byte {
	t.Helper()
	basinID := mustTypeIDIn(t, s, "base", "Basin")
	return marshalParts(ctx, t, s, snapparts.Parts{
		Types: []schema.TypeID{basinID},
		Instances: []snapparts.Instance{
			{
				TypeID:     basinID,
				PrimaryKey: immutable.WrapKey([]any{"b1"}),
				Properties: immutable.WrapProperties(map[string]any{"id": "b1", "area": float64(1)}),
			},
		},
		Unresolved: []snapparts.Unresolved{{
			SourceType: basinID,
			SourceKey:  immutable.WrapKey([]any{"b1"}),
			Relation:   "NEAR",
			TargetKey:  immutable.WrapKey([]any{"gone"}),
			Reason:     "target_missing",
			Properties: immutable.WrapProperties(map[string]any{"strength": float64(1)}),
		}},
	})
}

func rootDupDoc(ctx context.Context, t *testing.T, s schema.Schema) []byte {
	t.Helper()
	anchorID := mustTypeIDIn(t, s, "", "Anchor")
	inst := snapparts.Instance{
		TypeID:     anchorID,
		PrimaryKey: immutable.WrapKey([]any{"a9"}),
		Properties: immutable.WrapProperties(map[string]any{"id": "a9", "depth": float64(4)}),
	}
	return marshalParts(ctx, t, s, snapparts.Parts{
		Types: []schema.TypeID{anchorID},
		Instances: []snapparts.Instance{
			inst,
		},
		Duplicates: []snapparts.Instance{inst},
	})
}

func TestWireProbe_RootDuplicateWithParentCoordinates(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := loadIdentitySchema(t)

	data := rootDupDoc(ctx, t, s)
	edited := spliceOnce(t, data, `"conflict":{`, `"parent_type":0,"parent_key":["a9"],"conflict":{`)

	loadSig, verifySig, _ := loadAndVerify(ctx, t, edited, s)
	expectOutcome(t, "load[error:E_SNAPSHOT_MALFORMED] verify[error:E_SNAPSHOT_MALFORMED]",
		"load["+loadSig+"] verify["+verifySig+"]")
}

// Marshal rewrites the record's key from its instance, so the stated address would vanish on the next write.
func TestWireProbe_DuplicateKeyDisagreesWithItsInstance(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := loadIdentitySchema(t)

	data := rootDupDoc(ctx, t, s)
	edited := spliceOnce(t, data, `"instance":{"key":["a9"]`, `"instance":{"key":["a8"]`)

	loadSig, verifySig, _ := loadAndVerify(ctx, t, edited, s)
	// A refused key is compared with nothing and resolves no conflict.
	expectOutcome(t, "load[error:E_SNAPSHOT_MALFORMED] verify[error:E_SNAPSHOT_MALFORMED]",
		"load["+loadSig+"] verify["+verifySig+"]")
}

// rootDupTwoRowDoc is rootDupDoc plus a second type, so a duplicate's instance can contradict its record
// within the table.
func rootDupTwoRowDoc(ctx context.Context, t *testing.T, s schema.Schema) []byte {
	t.Helper()
	anchorID := mustTypeIDIn(t, s, "", "Anchor")
	basinID := mustTypeIDIn(t, s, "base", "Basin")
	inst := snapparts.Instance{
		TypeID:     anchorID,
		PrimaryKey: immutable.WrapKey([]any{"a9"}),
		Properties: immutable.WrapProperties(map[string]any{"id": "a9", "depth": float64(4)}),
	}
	basin := snapparts.Instance{
		TypeID:     basinID,
		PrimaryKey: immutable.WrapKey([]any{"b1"}),
		Properties: immutable.WrapProperties(map[string]any{"id": "b1", "area": float64(2)}),
	}
	return marshalParts(ctx, t, s, snapparts.Parts{
		Types: []schema.TypeID{anchorID, basinID},
		Instances: []snapparts.Instance{
			inst,
			basin,
		},
		Duplicates: []snapparts.Instance{inst},
	})
}

// Marshal writes no type there, so only a hand-built document reaches the guard.
func TestWireProbe_DuplicateInstanceTypeDisagreesWithItsRecord(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := loadIdentitySchema(t)

	data := rootDupTwoRowDoc(ctx, t, s)
	other := childRow(t, data, "Basin")
	if other == childRow(t, data, "Anchor") {
		t.Fatal("fixture is vacuous: the contradicting row is the record's own row")
	}
	edited := spliceOnce(t, data, `"instance":{"key":["a9"],`,
		fmt.Sprintf(`"instance":{"key":["a9"],"type":%d,`, other))

	loadSig, verifySig, _ := loadAndVerify(ctx, t, edited, s)
	expectOutcome(t, "load[error:E_SNAPSHOT_TYPE_MISMATCH] verify[error:E_SNAPSHOT_TYPE_MISMATCH]",
		"load["+loadSig+"] verify["+verifySig+"]")
}

func TestWireProbe_DuplicateInstanceProvenancePathAsWritten(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := loadIdentitySchema(t)

	data := rootDupDoc(ctx, t, s)
	// The root instance and the duplicate's copy both carry a null provenance; the second occurrence is the
	// duplicate's.
	if n := bytes.Count(data, []byte(`"provenance":null`)); n != 2 {
		t.Fatalf("fixture shape changed; %d null provenances, want 2:\n%s", n, data)
	}
	at := bytes.LastIndex(data, []byte(`"provenance":null`))
	edited := append([]byte{}, data[:at]...)
	edited = append(edited, []byte(`"provenance":{"source_name":"probe","path":"not a path ["}`)...)
	edited = append(edited, data[at+len(`"provenance":null`):]...)

	loadSig, verifySig, _ := loadAndVerify(ctx, t, edited, s)
	expectOutcome(t, "load[ok] verify[ok]", "load["+loadSig+"] verify["+verifySig+"]")
}

// UpdateMetadata signs bytes it copies, so it would return a malformed document that passes verification.
func TestWireProbe_DuplicateIdentityRefusedWithoutASchema(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := loadIdentitySchema(t)

	data := rootDupTwoRowDoc(ctx, t, s)
	table := wireTypeTable(t, data)
	first := fmt.Sprintf(`{"schema":%q,"name":%q}`, table[0].Schema, table[0].Name)
	second := fmt.Sprintf(`{"schema":%q,"name":%q}`, table[1].Schema, table[1].Name)
	edited := spliceOnce(t, data, second, first)

	loadSig, verifySig, _ := loadAndVerify(ctx, t, edited, s)
	expectOutcome(t, "load[error:E_SNAPSHOT_MALFORMED] verify[error:E_SNAPSHOT_MALFORMED]",
		"load["+loadSig+"] verify["+verifySig+"]")

	if _, res := diagtest.Issues(t, func() ([]byte, error) {
		return snapshot.UpdateMetadata(ctx, edited, map[string]string{"k": "v"})
	}); !hasCode(res, diag.E_SNAPSHOT_MALFORMED) {
		t.Errorf("UpdateMetadata rewrote a document whose types table repeats an identity: %v", res)
	}
	if _, res := diagtest.Issues(t, func() (*snapshot.Header, error) {
		return snapshot.ReadHeader(ctx, bytes.NewReader(edited))
	}); !hasCode(res, diag.E_SNAPSHOT_MALFORMED) {
		t.Errorf("ReadHeader accepted a types table that repeats an identity: %v", res)
	}
	if _, res := diagtest.Issues(t, func() (*snapshot.Info, error) {
		return snapshot.Stat(ctx, edited)
	}); !hasCode(res, diag.E_SNAPSHOT_MALFORMED) {
		t.Errorf("Info accepted a types table that repeats an identity: %v", res)
	}
}

// A missing cross-reference never binds to row 0.
func TestWireProbe_AbsentEdgeTargetType(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := loadIdentitySchema(t)
	data := edgeDoc(ctx, t, s)

	edited := spliceOnce(t, data, `{"target_type":0,`, `{`)
	loadSig, verifySig, _ := loadAndVerify(ctx, t, edited, s)
	expectOutcome(t, "load[error:E_SNAPSHOT_MALFORMED] verify[error:E_SNAPSHOT_MALFORMED]", "load["+loadSig+"] verify["+verifySig+"]")
}

func TestWireProbe_AbsentDuplicateType(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := loadIdentitySchema(t)
	data := rootDupDoc(ctx, t, s)

	edited := spliceOnce(t, data, `"duplicates":[{"type":0,`, `"duplicates":[{`)
	loadSig, verifySig, loaded := loadAndVerify(ctx, t, edited, s)
	fact := ""
	if !loaded.IsZero() {
		fact = fmt.Sprintf("; %d duplicates survive", len(slices.Collect(loaded.Duplicates())))
	}
	expectOutcome(t, "load[error:E_SNAPSHOT_MALFORMED] verify[error:E_SNAPSHOT_MALFORMED]", "load["+loadSig+"] verify["+verifySig+"]"+fact)
}

func TestWireProbe_AbsentUnresolvedSourceType(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := loadIdentitySchema(t)
	data := unresolvedDoc(ctx, t, s)

	edited := spliceOnce(t, data, `{"source_type":0,`, `{`)
	loadSig, verifySig, loaded := loadAndVerify(ctx, t, edited, s)
	fact := ""
	if !loaded.IsZero() {
		fact = fmt.Sprintf("; %d unresolved survive", len(slices.Collect(loaded.Unresolved())))
	}
	expectOutcome(t, "load[error:E_SNAPSHOT_MALFORMED] verify[error:E_SNAPSHOT_MALFORMED]", "load["+loadSig+"] verify["+verifySig+"]"+fact)
}

func TestWireProbe_AbsentUnresolvedTargetType(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := loadIdentitySchema(t)
	data := unresolvedDoc(ctx, t, s)

	edited := spliceOnce(t, data, `,"target_type":0,"target_key"`, `,"target_key"`)
	loadSig, verifySig, loaded := loadAndVerify(ctx, t, edited, s)
	fact := ""
	if !loaded.IsZero() {
		for u := range loaded.Unresolved() {
			fact = "; target bound to " + ident(u.TargetType())
		}
	}
	expectOutcome(t, "load[error:E_SNAPSHOT_MALFORMED] verify[error:E_SNAPSHOT_MALFORMED]", "load["+loadSig+"] verify["+verifySig+"]"+fact)
}

// A writer would render the child under the composition's field as the target.
func TestWireProbe_ComposedChildRowOutsideItsRelationTargetIsRefused(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, err := schema.LoadString(t.Context(), nestedSchema, "nested.yammm")
	if err != nil {
		t.Fatalf("load nested schema: %s", err)
	}
	data := nestedDoc(ctx, t, s)

	edited := spliceOnce(t, data, `"LEAF":[{"key":["l1"],"type":0,`, `"LEAF":[{"key":["l1"],"type":2,`)
	loadSig, verifySig, _ := loadAndVerify(ctx, t, edited, s)
	expectOutcome(t, "load[error:E_SNAPSHOT_MALFORMED error:E_SNAPSHOT_TYPE_MISMATCH] verify[error:E_SNAPSHOT_MALFORMED error:E_SNAPSHOT_TYPE_MISMATCH]", "load["+loadSig+"] verify["+verifySig+"]")
}

func TestWireProbe_DuplicateIdentityRows(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := loadIdentitySchema(t)
	anchorID := mustTypeIDIn(t, s, "", "Anchor")

	data := marshalParts(ctx, t, s, snapparts.Parts{
		Types: []schema.TypeID{anchorID},
		Instances: []snapparts.Instance{
			{
				TypeID:     anchorID,
				PrimaryKey: immutable.WrapKey([]any{"a1"}),
				Properties: immutable.WrapProperties(map[string]any{"id": "a1", "depth": float64(3)}),
			},
		},
	})

	start := bytes.Index(data, []byte(`"types":[`))
	end := bytes.Index(data, []byte(`],"instances"`))
	if start < 0 || end < 0 || end <= start {
		t.Fatalf("fixture shape changed; types section not found in:\n%s", data)
	}
	row := string(data[start+len(`"types":[`) : end])
	if strings.Contains(row, "},{") {
		t.Fatalf("fixture shape changed; expected one table row, got:\n%s", row)
	}
	edited := spliceOnce(t, data, row+`]`, row+`,`+row+`]`)
	loadSig, verifySig, _ := loadAndVerify(ctx, t, edited, s)
	expectOutcome(t, "load[error:E_SNAPSHOT_MALFORMED] verify[error:E_SNAPSHOT_MALFORMED]", "load["+loadSig+"] verify["+verifySig+"]")
}

func TestWireProbe_EdgeTargetRowOutOfRange(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := loadIdentitySchema(t)
	data := edgeDoc(ctx, t, s)

	edited := spliceOnce(t, data, `{"target_type":0,`, `{"target_type":9,`)
	loadSig, verifySig, _ := loadAndVerify(ctx, t, edited, s)
	expectOutcome(t, "load[error:E_SNAPSHOT_MALFORMED] verify[error:E_SNAPSHOT_MALFORMED]", "load["+loadSig+"] verify["+verifySig+"]")
}

func TestWireProbe_UnresolvedSourceRowOutOfRange(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := loadIdentitySchema(t)
	data := unresolvedDoc(ctx, t, s)

	edited := spliceOnce(t, data, `{"source_type":0,`, `{"source_type":9,`)
	snap, loadRes := diagtest.Capture(t, func(warn func(diag.Issue)) (graph.Snapshot, error) {
		return snapshot.Unmarshal(ctx, edited, s, snapshot.WithIntegrityCheck(false), snapshot.WithWarnings(warn))
	})
	fact := "; snapshot=nil"
	if !snap.IsZero() {
		fact = fmt.Sprintf("; snapshot=non-nil with %d unresolved", len(slices.Collect(snap.Unresolved())))
	}
	expectOutcome(t, "load[error:E_SNAPSHOT_MALFORMED]; snapshot=nil", "load["+sigOf(loadRes)+"]"+fact)
}

func TestWireProbe_ComposedChildWithoutTypeDiagnosticCount(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, err := schema.LoadString(t.Context(), nestedSchema, "nested.yammm")
	if err != nil {
		t.Fatalf("load nested schema: %s", err)
	}
	data := nestedDoc(ctx, t, s)

	edited := spliceOnce(t, data, `"LEAF":[{"key":["l1"],"type":0,`, `"LEAF":[{"key":["l1"],`)
	loadSig, verifySig, _ := loadAndVerify(ctx, t, edited, s)
	expectOutcome(t, "load[error:E_SNAPSHOT_MALFORMED] verify[error:E_SNAPSHOT_MALFORMED]", "load["+loadSig+"] verify["+verifySig+"]")
}

func TestWireProbe_DuplicateConflictRowOutOfRange(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := loadIdentitySchema(t)
	data := rootDupDoc(ctx, t, s)

	edited := spliceOnce(t, data, `"conflict":{"type":0,`, `"conflict":{"type":9,`)
	loadSig, verifySig, _ := loadAndVerify(ctx, t, edited, s)
	expectOutcome(t, "load[error:E_SNAPSHOT_MALFORMED] verify[error:E_SNAPSHOT_MALFORMED]", "load["+loadSig+"] verify["+verifySig+"]")
}

func TestWireProbe_DuplicateWithEdgesAndComposed(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := loadIdentitySchema(t)
	data := rootDupDoc(ctx, t, s)

	extra := `"edges":{"E":[{"target_type":0,"target_key":["a9"],"properties":{}}]},"composed":{"C":[{"key":["x"],"type":0,"properties":{},"provenance":null}]},`
	edited := spliceOnce(t, data, `"instance":{"key":["a9"],`, `"instance":{"key":["a9"],`+extra)
	loadSig, verifySig, _ := loadAndVerify(ctx, t, edited, s)
	expectOutcome(t, "load[error:E_SNAPSHOT_COMPOSED_ON_DUPLICATE error:E_SNAPSHOT_EDGES_ON_DUPLICATE] verify[error:E_SNAPSHOT_COMPOSED_ON_DUPLICATE error:E_SNAPSHOT_EDGES_ON_DUPLICATE]", "load["+loadSig+"] verify["+verifySig+"]")
}

func TestWireProbe_ComposedChildWithEdges(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, err := schema.LoadString(t.Context(), nestedSchema, "nested.yammm")
	if err != nil {
		t.Fatalf("load nested schema: %s", err)
	}
	data := nestedDoc(ctx, t, s)

	edited := spliceOnce(t, data, `"LEAF":[{"key":["l1"],`, `"LEAF":[{"key":["l1"],"edges":{"E":[{"target_type":2,"target_key":["r1"],"properties":{}}]},`)
	loadSig, verifySig, _ := loadAndVerify(ctx, t, edited, s)
	expectOutcome(t, "load[error:E_SNAPSHOT_INVALID_COMPOSED] verify[error:E_SNAPSHOT_INVALID_COMPOSED]", "load["+loadSig+"] verify["+verifySig+"]")
}

func TestWireProbe_DanglingEdgeTargetKey(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := loadIdentitySchema(t)
	data := edgeDoc(ctx, t, s)

	edited := spliceOnce(t, data, `"target_key":["b2"]`, `"target_key":["ghost"]`)
	loadSig, verifySig, _ := loadAndVerify(ctx, t, edited, s)
	expectOutcome(t, "load[error:E_SNAPSHOT_DANGLING_REFERENCE] verify[error:E_SNAPSHOT_DANGLING_REFERENCE]", "load["+loadSig+"] verify["+verifySig+"]")
}

func TestWireProbe_ProvenancePathAsWritten(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := loadIdentitySchema(t)
	anchorID := mustTypeIDIn(t, s, "", "Anchor")

	data := marshalParts(ctx, t, s, snapparts.Parts{
		Types: []schema.TypeID{anchorID},
		Instances: []snapparts.Instance{
			{
				TypeID:     anchorID,
				PrimaryKey: immutable.WrapKey([]any{"a1"}),
				Properties: immutable.WrapProperties(map[string]any{"id": "a1", "depth": float64(3)}),
			},
		},
	})

	edited := spliceOnce(t, data, `"provenance":null`, `"provenance":{"source_name":"probe","path":"not a path ["}`)
	loadSig, verifySig, _ := loadAndVerify(ctx, t, edited, s)
	expectOutcome(t, "load[ok] verify[ok]", "load["+loadSig+"] verify["+verifySig+"]")
}

// The spelling is valid, so rewriting it would change the document.
func TestWireProbe_NonCanonicalProvenancePathSurvives(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := loadIdentitySchema(t)
	anchorID := mustTypeIDIn(t, s, "", "Anchor")

	data := marshalParts(ctx, t, s, snapparts.Parts{
		Types: []schema.TypeID{anchorID},
		Instances: []snapparts.Instance{
			{
				TypeID:     anchorID,
				PrimaryKey: immutable.WrapKey([]any{"a1"}),
				Properties: immutable.WrapProperties(map[string]any{"id": "a1", "depth": float64(3)}),
			},
		},
	})

	// Each is the JSON text of a path: a quoted key Builder writes in dot notation, and an index with leading
	// zeros.
	for _, stated := range []string{`$[\"zq\"]`, `$.a[007]`} {
		t.Run(stated, func(t *testing.T) {
			t.Parallel()
			edited := spliceOnce(t, data, `"provenance":null`, `"provenance":{"source_name":"probe","path":"`+stated+`"}`)
			snap, res := diagtest.Capture(t, func(warn func(diag.Issue)) (graph.Snapshot, error) {
				return snapshot.Unmarshal(ctx, edited, s, snapshot.WithIntegrityCheck(false), snapshot.WithWarnings(warn))
			})
			if (diagtest.Err(res) != nil) || res.HasWarnings() {
				t.Fatalf("load: %v", res)
			}
			out, res := diagtest.Issues(t, func() ([]byte, error) {
				return snapshot.Marshal(ctx, snap)
			})
			if err := diagtest.Err(res); err != nil {
				t.Fatalf("marshal: %v", err)
			}
			if !bytes.Contains(out, []byte(`"path":"`+stated+`"`)) {
				t.Errorf("the marshalled document does not carry the stated path %s:\n%s", stated, out)
			}
		})
	}
}

func TestWireProbe_DuplicateSecondGeneration(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := testSchemaWithComposition(t)
	dup := duplicateOfAComposingRoot(t)
	first, res := diagtest.Issues(t, func() ([]byte, error) {
		return snapshot.Marshal(ctx, dup)
	})
	if diagtest.Err(res) != nil {
		t.Fatalf("marshal: %v", res)
	}

	const want = `gen2 carries conflict Parent@test_comp.yammm[["p1"]]`
	gen1, res := diagtest.Capture(t, func(warn func(diag.Issue)) (graph.Snapshot, error) {
		return snapshot.Unmarshal(ctx, first, s, snapshot.WithWarnings(warn))
	})
	if err := diagtest.Err(res); err != nil {
		expectOutcome(t, want, "gen1 load["+sigOf(res)+"]")
		return
	}
	second, res := diagtest.Issues(t, func() ([]byte, error) {
		return snapshot.Marshal(ctx, gen1)
	})
	if err := diagtest.Err(res); err != nil {
		expectOutcome(t, want, "gen2 marshal["+sigOf(res)+"]")
		return
	}
	gen2, res := diagtest.Capture(t, func(warn func(diag.Issue)) (graph.Snapshot, error) {
		return snapshot.Unmarshal(ctx, second, s, snapshot.WithWarnings(warn))
	})
	if err := diagtest.Err(res); err != nil {
		expectOutcome(t, want, "gen2 load["+sigOf(res)+"]")
		return
	}

	fact := "gen2 duplicate lost"
	if dups := slices.Collect(gen2.Duplicates()); len(dups) == 1 {
		d := dups[0]
		if d.Conflict().IsZero() {
			fact = "gen2 conflict=nil"
		} else {
			fact = fmt.Sprintf("gen2 carries conflict %s[%s]", ident(d.Conflict().TypeID()), d.Conflict().PrimaryKey())
		}
	}
	if !bytes.Equal(first, second) {
		fact += "; bytes moved between generations"
	}
	expectOutcome(t, want, fact)
}

// The chain is deeper than the decoder's recursion bound.
func TestWireProbe_ComposedNestingBeyondLimit(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, err := schema.LoadString(t.Context(), nestedSchema, "nested.yammm")
	if err != nil {
		t.Fatalf("load nested schema: %s", err)
	}
	data := nestedDoc(ctx, t, s)

	leaf := `{"key":["l1"],"type":0,"properties":{"id":"l1","label":"deep"},"provenance":null}`
	chain := leaf
	for i := range 35 {
		chain = fmt.Sprintf(`{"key":["d%d"],"type":0,"properties":{"id":"d%d"},"composed":{"LEAF":[%s]},"provenance":null}`, i, i, chain)
	}
	edited := spliceOnce(t, data, leaf, chain)
	loadSig, verifySig, _ := loadAndVerify(ctx, t, edited, s)
	expectOutcome(t, "load[error:E_SNAPSHOT_DEPTH_EXCEEDED] verify[error:E_SNAPSHOT_DEPTH_EXCEEDED]", "load["+loadSig+"] verify["+verifySig+"]")
}

func TestWireProbe_DuplicateConflictKeyHoldsNoRoot(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := testSchemaWithComposition(t)
	data, err := snapshot.Marshal(ctx, duplicateOfAComposingRoot(t))
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	edited := spliceOnce(t, data, `"conflict":{"type":1,"key":["p1"]}`, `"conflict":{"type":1,"key":["ghost"]}`)
	loadSig, verifySig, _ := loadAndVerify(ctx, t, edited, s)
	expectOutcome(t, "load[error:E_SNAPSHOT_DANGLING_REFERENCE] verify[error:E_SNAPSHOT_DANGLING_REFERENCE]", "load["+loadSig+"] verify["+verifySig+"]")
}

func TestWireProbe_AbsentDuplicateConflict(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := testSchemaWithComposition(t)
	data, err := snapshot.Marshal(ctx, duplicateOfAComposingRoot(t))
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	edited := spliceOnce(t, data, `,"conflict":{"type":1,"key":["p1"]}`, ``)
	loadSig, verifySig, _ := loadAndVerify(ctx, t, edited, s)
	expectOutcome(t, "load[error:E_SNAPSHOT_MALFORMED] verify[error:E_SNAPSHOT_MALFORMED]", "load["+loadSig+"] verify["+verifySig+"]")
}

func TestWireProbe_UnresolvedSourceKeyNotPresent(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := loadIdentitySchema(t)
	data := unresolvedDoc(ctx, t, s)

	edited := spliceOnce(t, data, `"source_key":["b1"]`, `"source_key":["ghost"]`)
	loadSig, verifySig, _ := loadAndVerify(ctx, t, edited, s)
	expectOutcome(t, "load[error:E_SNAPSHOT_DANGLING_REFERENCE] verify[error:E_SNAPSHOT_DANGLING_REFERENCE]", "load["+loadSig+"] verify["+verifySig+"]")
}
