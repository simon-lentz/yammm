package snapshot_test

import (
	"bytes"
	"context"
	"fmt"
	"slices"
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

// The wire writes no target key for "absent" and "empty", so it loads as "" and not as the "[]" a keyless key
// renders.
func TestRoundTrip_AbsentAssociationKeepsEmptyTargetKey(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := testSchema(t)

	// This Person has no edge under its required EMPLOYER, so the snapshot holds one "absent" record.
	snap := buildSnapshot(t, s,
		mustValidInstance(t, s, "Person", []any{"p1"}, map[string]any{"name": "Alice"}))

	built := slices.Collect(snap.Unresolved())
	if len(built) != 1 {
		t.Fatalf("fixture is vacuous: %d unresolved records, want 1", len(built))
	}
	if built[0].Reason() != graph.ReasonAbsent {
		t.Fatalf("fixture is vacuous: reason %q, want %q", built[0].Reason(), "absent")
	}
	if built[0].TargetKey() != "" {
		t.Fatalf("precondition: built TargetKey = %q, want empty", built[0].TargetKey())
	}

	data, readErr := snapshot.Marshal(ctx, snap)
	if err := readErr; err != nil {
		t.Fatalf("marshal: %v", err)
	}
	loaded, readErr := snapshot.Unmarshal(ctx, data, s)
	if err := readErr; err != nil {
		t.Fatalf("load: %v", err)
	}

	got := slices.Collect(loaded.Unresolved())
	if len(got) != 1 {
		t.Fatalf("loaded %d unresolved records, want 1", len(got))
	}
	if got[0].Reason() != graph.ReasonAbsent {
		t.Errorf("loaded reason = %q, want %q", got[0].Reason(), "absent")
	}
	if got[0].TargetKey() != "" {
		t.Errorf("loaded TargetKey = %q, want empty — a keyless key rendered as a key", got[0].TargetKey())
	}
}

func childRow(t *testing.T, data []byte, name string) int {
	t.Helper()
	for i, row := range wireTypeTable(t, data) {
		if row.Name == name {
			return i
		}
	}
	t.Fatalf("fixture carries no %s row:\n%s", name, data)
	return -1
}

func TestInfo_ReportsAnUnresolvableInstancesEntry(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := testSchemaWithComposition(t)
	data := v3Doc(t)

	rows := len(wireTypeTable(t, data))
	edited := bytes.Replace(data,
		fmt.Appendf(nil, `{"type":%d,"items":`, childRow(t, data, "Parent")),
		fmt.Appendf(nil, `{"type":%d,"items":`, rows+3), 1)
	if bytes.Equal(edited, data) {
		t.Fatalf("fixture shape changed; no Parent instances entry in:\n%s", data)
	}

	// The clean document is the control.
	clean, err := snapshot.Stat(ctx, data)
	if err != nil {
		t.Fatalf("Info reported the unedited document: %v", err)
	}
	if clean.TotalInstances == 0 {
		t.Fatal("fixture is vacuous: Info counts no instances in the unedited document")
	}

	if _, err := snapshot.Unmarshal(ctx, edited, s, snapshot.WithIntegrityCheck(false)); err == nil {
		t.Fatal("precondition: Load must refuse an out-of-range instances row")
	}

	info, infoRes := diagtest.Issues(t, func() (*snapshot.Info, error) {
		return snapshot.Stat(ctx, edited)
	})
	if !hasCode(infoRes, diag.E_SNAPSHOT_MALFORMED) {
		t.Errorf("Info summarized an out-of-range instances row without %s: %v",
			diag.E_SNAPSHOT_MALFORMED, infoRes)
	}
	if info != nil && info.TotalInstances >= clean.TotalInstances {
		t.Errorf("Info counted %d instances for a document missing a group, want fewer than %d",
			info.TotalInstances, clean.TotalInstances)
	}
}

// bigKeySchema keys on a String, so a numeric key component comes only from a document.
const bigKeySchema = `schema "bigkey"

type Ref {
	id String primary
	--> POINTS (_) Ref { w Float }
}
`

// A parse without UseNumber would rewrite a component past 2^53 to a neighbouring value.
func TestMarshal_KeepsAnIntegerTargetKeyBeyondExactFloat(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, loadErr := schema.LoadString(t.Context(), bigKeySchema, "bigkey.yammm")
	if loadErr != nil {
		t.Fatalf("load bigkey schema: %s", loadErr)
	}
	typ, ok := s.Type("Ref")
	if !ok {
		t.Fatal("Ref missing")
	}
	id := typ.ID()

	const beyondExact = int64(1)<<53 + 1
	built := snappartstest.Loaded(t, s, snapparts.Parts{
		Types: []schema.TypeID{id},
		Instances: []snapparts.Instance{
			{
				TypeID:     id,
				PrimaryKey: immutable.WrapKey([]any{"r1"}),
				Properties: immutable.WrapProperties(map[string]any{"id": "r1"}),
			},
		},
		Unresolved: []snapparts.Unresolved{{
			SourceType: id,
			SourceKey:  immutable.WrapKey([]any{"r1"}),
			Relation:   "POINTS",
			TargetKey:  immutable.WrapKey([]any{beyondExact}),
			Reason:     "target_missing",
		}},
	})
	if int64(float64(beyondExact)) == beyondExact {
		t.Fatal("fixture is vacuous: the value survives a float64 round trip")
	}

	data, readErr := snapshot.Marshal(ctx, built)
	if err := readErr; err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !bytes.Contains(data, []byte("9007199254740993")) {
		t.Errorf("the target key did not survive the writer:\n%s", data)
	}
}
