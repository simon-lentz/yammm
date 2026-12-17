package graph_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/instance/path"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/instancetest"
	"github.com/simon-lentz/yammm/location"
)

func TestGraph_ForwardReference_Basic(t *testing.T) {
	s := testSchemaWithAssociation(t)
	g := graph.New(s)
	ctx := t.Context()

	person := mustValidInstanceWithEdge(t, s, "Person",
		[]any{"alice"}, map[string]any{"name": "Alice"},
		"EMPLOYER", [][]any{{"acme"}})

	addErr := g.Add(ctx, person)
	if err := addErr; err != nil {
		t.Errorf("Add person should succeed: %v", err)
	}

	snap := g.Snapshot()
	assertUnresolvedCount(t, snap, 1)
	assertEdgeCount(t, snap, 0)

	company := mustValidInstance(t, s, "Company",
		[]any{"acme"}, map[string]any{"name": "Acme Corp"})

	addErr = g.Add(ctx, company)
	if err := addErr; err != nil {
		t.Errorf("Add company should succeed: %v", err)
	}

	snap = g.Snapshot()
	assertUnresolvedCount(t, snap, 0)
	assertEdgeCount(t, snap, 1)

	edges := slices.Collect(snap.Edges())
	if edges[0].Source().TypeName() != "Person" {
		t.Errorf("Edge source should be Person, got %s", edges[0].Source().TypeName())
	}
	if edges[0].Target().TypeName() != "Company" {
		t.Errorf("Edge target should be Company, got %s", edges[0].Target().TypeName())
	}
	if edges[0].Relation() != "EMPLOYER" {
		t.Errorf("Edge relation should be employer, got %s", edges[0].Relation())
	}
}

func TestGraph_ForwardReference_Multiple(t *testing.T) {
	s := testSchemaWithAssociation(t)
	g := graph.New(s)
	ctx := t.Context()

	for _, name := range []string{"alice", "bob", "carol"} {
		person := mustValidInstanceWithEdge(t, s, "Person",
			[]any{name}, map[string]any{"name": name},
			"EMPLOYER", [][]any{{"acme"}})

		if err := g.Add(ctx, person); err != nil {
			t.Errorf("Add: %v", err)
		}
	}

	snap := g.Snapshot()
	assertInstanceCount(t, snap, mustTypeID(t, s, "Person"), 3)
	if len(slices.Collect(snap.Unresolved())) != 3 {
		t.Errorf("Expected 3 unresolved edges (one per source), got %d", len(slices.Collect(snap.Unresolved())))
	}

	company := mustValidInstance(t, s, "Company",
		[]any{"acme"}, map[string]any{"name": "Acme Corp"})

	if err := g.Add(ctx, company); err != nil {
		t.Errorf("Add: %v", err)
	}

	snap = g.Snapshot()
	edges := slices.Collect(snap.Edges())
	if len(edges) != 3 {
		t.Errorf("Expected 3 resolved edges (one per source), got %d", len(edges))
	}

	sources := make(map[string]bool)
	for _, edge := range edges {
		sources[edge.Source().PrimaryKey().String()] = true
		if edge.Target().PrimaryKey().String() != `["acme"]` {
			t.Errorf("Edge target should be [\"acme\"], got %s", edge.Target().PrimaryKey().String())
		}
		if edge.Relation() != "EMPLOYER" {
			t.Errorf("Edge relation should be employer, got %s", edge.Relation())
		}
	}
	for _, name := range []string{`["alice"]`, `["bob"]`, `["carol"]`} {
		if !sources[name] {
			t.Errorf("Missing edge from source %s", name)
		}
	}
}

func TestGraph_ForwardReference_Chain(t *testing.T) {
	s := testSchemaWithChainedAssociations(t)
	g := graph.New(s)
	ctx := t.Context()

	typeA := mustValidInstanceWithEdge(t, s, "TypeA",
		[]any{"a1"}, map[string]any{"name": "A1"},
		"REF_B", [][]any{{"b1"}})

	if err := g.Add(ctx, typeA); err != nil {
		t.Errorf("Add: %v", err)
	}

	typeC := mustValidInstance(t, s, "TypeC",
		[]any{"c1"}, map[string]any{"name": "C1"})

	if err := g.Add(ctx, typeC); err != nil {
		t.Errorf("Add: %v", err)
	}

	snap := g.Snapshot()
	assertUnresolvedCount(t, snap, 1)

	typeB := mustValidInstanceWithEdge(t, s, "TypeB",
		[]any{"b1"}, map[string]any{"name": "B1"},
		"REF_C", [][]any{{"c1"}})

	if err := g.Add(ctx, typeB); err != nil {
		t.Errorf("Add: %v", err)
	}

	snap = g.Snapshot()
	assertUnresolvedCount(t, snap, 0)
	assertEdgeCount(t, snap, 2)
}

func TestGraph_ForwardReference_Snapshot(t *testing.T) {
	s := testSchemaWithAssociation(t)
	g := graph.New(s)
	ctx := t.Context()

	person := mustValidInstanceWithEdge(t, s, "Person",
		[]any{"alice"}, map[string]any{"name": "Alice"},
		"EMPLOYER", [][]any{{"acme"}})

	if err := g.Add(ctx, person); err != nil {
		t.Errorf("Add: %v", err)
	}

	snap := g.Snapshot()
	unresolved := slices.Collect(snap.Unresolved())

	if len(unresolved) != 1 {
		t.Fatalf("Expected 1 unresolved edge, got %d", len(unresolved))
	}

	ur := unresolved[0]
	if ur.Source().TypeName() != "Person" {
		t.Errorf("Unresolved source should be Person, got %s", ur.Source().TypeName())
	}
	if ur.Relation() != "EMPLOYER" {
		t.Errorf("Unresolved relation should be employer, got %s", ur.Relation())
	}
	if ur.TargetType() != mustTypeID(t, s, "Company") {
		t.Errorf("Unresolved target type should be Company, got %s", ur.TargetType())
	}
	if ur.TargetKey() != `["acme"]` {
		t.Errorf("Unresolved target key should be [\"acme\"], got %s", ur.TargetKey())
	}
}

func TestUnresolvedEdge_RequiredAndReasonFields(t *testing.T) {
	s := testSchemaWithAssociation(t)
	g := graph.New(s)
	ctx := t.Context()

	person := mustValidInstanceWithEdge(t, s, "Person",
		[]any{"alice"}, map[string]any{"name": "Alice"},
		"EMPLOYER", [][]any{{"missing-company"}})

	if err := g.Add(ctx, person); err != nil {
		t.Errorf("Add: %v", err)
	}

	snap := g.Snapshot()
	unresolved := slices.Collect(snap.Unresolved())

	if len(unresolved) != 1 {
		t.Fatalf("Expected 1 unresolved edge, got %d", len(unresolved))
	}

	ur := unresolved[0]
	if !ur.Required() {
		t.Error("Expected Required=true for required association")
	}
	if ur.Reason() != graph.ReasonTargetMissing {
		t.Errorf("Expected Reason='target_missing', got %q", ur.Reason())
	}
}

func TestUnresolvedEdge_OptionalAssociation(t *testing.T) {
	s := testSchemaWithOptionalAssociation(t)
	g := graph.New(s)
	ctx := t.Context()

	person := mustValidInstanceWithEdge(t, s, "Person",
		[]any{"alice"}, map[string]any{"name": "Alice"},
		"EMPLOYER", [][]any{{"missing-company"}})

	if err := g.Add(ctx, person); err != nil {
		t.Errorf("Add: %v", err)
	}

	snap := g.Snapshot()
	unresolved := slices.Collect(snap.Unresolved())

	if len(unresolved) != 1 {
		t.Fatalf("Expected 1 unresolved edge, got %d", len(unresolved))
	}

	ur := unresolved[0]
	if ur.Required() {
		t.Error("Expected Required=false for optional association")
	}
	if ur.Reason() != graph.ReasonTargetMissing {
		t.Errorf("Expected Reason='target_missing', got %q", ur.Reason())
	}
}

func TestUnresolvedEdge_AbsentReason(t *testing.T) {
	s := testSchemaWithAssociation(t)
	g := graph.New(s)
	ctx := t.Context()

	person := mustValidInstance(t, s, "Person",
		[]any{"alice"}, map[string]any{"name": "Alice"})

	if err := g.Add(ctx, person); err != nil {
		t.Errorf("Add: %v", err)
	}

	snap := g.Snapshot()
	unresolved := slices.Collect(snap.Unresolved())

	if len(unresolved) != 1 {
		t.Fatalf("Expected 1 unresolved edge, got %d", len(unresolved))
	}

	ur := unresolved[0]
	if !ur.Required() {
		t.Error("Expected Required=true for required association")
	}
	if ur.Reason() != graph.ReasonAbsent {
		t.Errorf("Expected Reason='absent', got %q", ur.Reason())
	}
	if ur.TargetKey() != "" {
		t.Errorf("Expected empty TargetKey for absent field, got %q", ur.TargetKey())
	}
}

func TestUnresolvedEdge_EmptyReason(t *testing.T) {
	s := testSchemaWithManyAssociation(t)
	g := graph.New(s)
	ctx := t.Context()

	person := mustValidInstanceWithEmptyEdge(t, s, "Person",
		[]any{"alice"}, map[string]any{"name": "Alice"},
		"EMPLOYERS")

	if err := g.Add(ctx, person); err != nil {
		t.Errorf("Add: %v", err)
	}

	snap := g.Snapshot()
	unresolved := slices.Collect(snap.Unresolved())

	if len(unresolved) != 1 {
		t.Fatalf("Expected 1 unresolved edge, got %d", len(unresolved))
	}

	ur := unresolved[0]
	if !ur.Required() {
		t.Error("Expected Required=true for required association")
	}
	if ur.Reason() != graph.ReasonEmpty {
		t.Errorf("Expected Reason='empty', got %q", ur.Reason())
	}
	if ur.TargetKey() != "" {
		t.Errorf("Expected empty TargetKey for empty array, got %q", ur.TargetKey())
	}
}

func TestGraph_ForwardReference_AfterResolution(t *testing.T) {
	s := testSchemaWithAssociation(t)
	g := graph.New(s)
	ctx := t.Context()

	person := mustValidInstanceWithEdge(t, s, "Person",
		[]any{"alice"}, map[string]any{"name": "Alice"},
		"EMPLOYER", [][]any{{"acme"}})

	if err := g.Add(ctx, person); err != nil {
		t.Errorf("Add: %v", err)
	}

	snap1 := g.Snapshot()
	if len(slices.Collect(snap1.Unresolved())) == 0 {
		t.Fatal("Expected unresolved edge before adding target")
	}

	company := mustValidInstance(t, s, "Company",
		[]any{"acme"}, map[string]any{"name": "Acme Corp"})

	if err := g.Add(ctx, company); err != nil {
		t.Errorf("Add: %v", err)
	}

	snap2 := g.Snapshot()
	if len(slices.Collect(snap2.Unresolved())) != 0 {
		t.Errorf("Expected no unresolved edges after adding target, got %d", len(slices.Collect(snap2.Unresolved())))
	}

	if len(slices.Collect(snap2.Edges())) != 1 {
		t.Errorf("Expected 1 edge after resolution, got %d", len(slices.Collect(snap2.Edges())))
	}
}

func TestGraph_Check_RequiredMissing(t *testing.T) {
	s := testSchemaWithAssociation(t)
	g := graph.New(s)
	ctx := t.Context()

	person := mustValidInstanceWithEdge(t, s, "Person",
		[]any{"alice"}, map[string]any{"name": "Alice"},
		"EMPLOYER", [][]any{{"missing-company"}})

	if err := g.Add(ctx, person); err != nil {
		t.Errorf("Add: %v", err)
	}

	result := diagtest.Failures(t, g.Check(ctx))

	if diagtest.Err(result) == nil {
		t.Error("Check should fail with unresolved required association")
	}

	assertHasCode(t, result, diag.E_UNRESOLVED_REQUIRED)
}

func TestGraph_Check_RequiredEmpty(t *testing.T) {
	s := testSchemaWithManyAssociation(t)
	g := graph.New(s)
	ctx := t.Context()

	person := mustValidInstanceWithEmptyEdge(t, s, "Person",
		[]any{"alice"}, map[string]any{"name": "Alice"},
		"EMPLOYERS")

	if err := g.Add(ctx, person); err != nil {
		t.Errorf("Add: %v", err)
	}

	result := diagtest.Failures(t, g.Check(ctx))

	if diagtest.Err(result) == nil {
		t.Error("Check should fail with empty required association")
	}

	assertHasCode(t, result, diag.E_UNRESOLVED_REQUIRED)
	assertUnresolvedNamesNoTarget(t, result, "association array is empty")
}

// assertUnresolvedNamesNoTarget holds Check's one E_UNRESOLVED_REQUIRED issue to the message for its reason,
// with no target detail.
func assertUnresolvedNamesNoTarget(t *testing.T, result diag.Result, why string) {
	t.Helper()
	for issue := range result.Issues() {
		if issue.Code() != diag.E_UNRESOLVED_REQUIRED {
			continue
		}
		if !strings.HasSuffix(issue.Message(), ": "+why) {
			t.Errorf("message = %q, want it to end %q", issue.Message(), why)
		}
		for _, d := range issue.Details() {
			if d.Key == diag.DetailKeyTargetType || d.Key == diag.DetailKeyTargetPK {
				t.Errorf("detail %s=%q on a record that names no target", d.Key, d.Value)
			}
		}
	}
}

func TestGraph_Check_OptionalMissing(t *testing.T) {
	s := testSchemaWithOptionalAssociation(t)
	g := graph.New(s)
	ctx := t.Context()

	person := mustValidInstanceWithEdge(t, s, "Person",
		[]any{"alice"}, map[string]any{"name": "Alice"},
		"EMPLOYER", [][]any{{"missing-company"}})

	if err := g.Add(ctx, person); err != nil {
		t.Errorf("Add: %v", err)
	}

	checkErr := g.Check(ctx)

	if err := checkErr; err != nil {
		t.Errorf("Check should pass with unresolved optional association: %v", err)
	}
}

func TestGraph_Check_MultipleUnresolved(t *testing.T) {
	s := testSchemaWithAssociation(t)
	g := graph.New(s)
	ctx := t.Context()

	for _, name := range []string{"alice", "bob", "carol"} {
		person := mustValidInstanceWithEdge(t, s, "Person",
			[]any{name}, map[string]any{"name": name},
			"EMPLOYER", [][]any{{name + "-company"}})

		if err := g.Add(ctx, person); err != nil {
			t.Errorf("Add: %v", err)
		}
	}

	result := diagtest.Failures(t, g.Check(ctx))

	if diagtest.Err(result) == nil {
		t.Error("Check should fail with multiple unresolved required associations")
	}

	count := countCode(result, diag.E_UNRESOLVED_REQUIRED)
	if count < 3 {
		t.Errorf("Expected at least 3 E_UNRESOLVED_REQUIRED issues, got %d", count)
	}
}

func TestGraph_Check_Idempotent(t *testing.T) {
	s := testSchemaWithAssociation(t)
	g := graph.New(s)
	ctx := t.Context()

	person := mustValidInstanceWithEdge(t, s, "Person",
		[]any{"alice"}, map[string]any{"name": "Alice"},
		"EMPLOYER", [][]any{{"missing"}})

	if err := g.Add(ctx, person); err != nil {
		t.Errorf("Add: %v", err)
	}

	result1 := diagtest.Failures(t, g.Check(ctx))
	result2 := diagtest.Failures(t, g.Check(ctx))
	result3 := diagtest.Failures(t, g.Check(ctx))

	// Check walks a map, so the issues are compared as a set.
	render := func(r diag.Result) []string {
		var out []string
		for issue := range r.Issues() {
			out = append(out, issue.Code().String()+" "+issue.Message())
		}
		slices.Sort(out)
		return out
	}
	if !slices.Equal(render(result1), render(result2)) || !slices.Equal(render(result2), render(result3)) {
		t.Errorf("Check results differ across calls:\n1: %v\n2: %v\n3: %v",
			render(result1), render(result2), render(result3))
	}
	if !result1.HasCode(diag.E_UNRESOLVED_REQUIRED) {
		t.Fatalf("the fixture did not produce an unresolved required association: %s", render(result1))
	}
}

func TestGraph_Edge_Properties(t *testing.T) {
	s := testSchemaWithEdgeProperties(t)
	g := graph.New(s)
	ctx := t.Context()

	company := mustValidInstance(t, s, "Company",
		[]any{"acme"}, map[string]any{"name": "Acme Corp"})

	if err := g.Add(ctx, company); err != nil {
		t.Errorf("Add: %v", err)
	}

	person := mustValidInstanceWithEdgeProps(t, s, "Person",
		[]any{"alice"}, map[string]any{"name": "Alice"},
		"EMPLOYER", []any{"acme"},
		map[string]any{"role": "Engineer", "since": int64(2020)})

	if err := g.Add(ctx, person); err != nil {
		t.Errorf("Add: %v", err)
	}

	snap := g.Snapshot()
	edges := slices.Collect(snap.Edges())
	if len(edges) != 1 {
		t.Fatalf("Expected 1 edge, got %d", len(edges))
	}

	edge := edges[0]
	if !edge.HasProperties() {
		t.Error("Edge should have properties")
	}

	role, ok := edge.Property("role")
	if !ok {
		t.Error("Edge should have 'role' property")
	} else {
		roleStr, _ := role.AsString()
		if roleStr != "Engineer" {
			t.Errorf("Edge role should be 'Engineer', got %q", roleStr)
		}
	}

	since, ok := edge.Property("since")
	if !ok {
		t.Error("Edge should have 'since' property")
	} else {
		sinceInt, _ := since.AsInt()
		if sinceInt != 2020 {
			t.Errorf("Edge since should be 2020, got %d", sinceInt)
		}
	}
}

func TestGraph_UnresolvedEdge_Properties(t *testing.T) {
	s := testSchemaWithEdgeProperties(t)
	g := graph.New(s)
	ctx := t.Context()

	person := mustValidInstanceWithEdgeProps(t, s, "Person",
		[]any{"alice"}, map[string]any{"name": "Alice"},
		"EMPLOYER", []any{"missing-acme"},
		map[string]any{"role": "Engineer", "since": int64(2020)})

	if err := g.Add(ctx, person); err != nil {
		t.Errorf("Add: %v", err)
	}

	snap := g.Snapshot()
	if len(slices.Collect(snap.Edges())) != 0 {
		t.Fatalf("expected 0 resolved edges, got %d", len(slices.Collect(snap.Edges())))
	}
	unres := slices.Collect(snap.Unresolved())
	if len(unres) != 1 {
		t.Fatalf("expected 1 unresolved edge, got %d", len(unres))
	}

	u := unres[0]
	if u.Reason() != graph.ReasonTargetMissing {
		t.Errorf("Reason: got %q, want %q", u.Reason(), "target_missing")
	}

	role, ok := u.Property("role")
	if !ok {
		t.Error("unresolved edge should have 'role' property")
	} else if roleStr, _ := role.AsString(); roleStr != "Engineer" {
		t.Errorf("Property(role): got %q, want %q", roleStr, "Engineer")
	}

	since, ok := u.Property("since")
	if !ok {
		t.Error("unresolved edge should have 'since' property")
	} else if sinceInt, _ := since.AsInt(); sinceInt != 2020 {
		t.Errorf("Property(since): got %d, want 2020", sinceInt)
	}

	props := u.Properties()
	if props.Len() != 2 {
		t.Errorf("Properties().Len(): got %d, want 2", props.Len())
	}
}

func TestUnresolvedEdge_NilReceiver(t *testing.T) {
	var u graph.UnresolvedEdge
	if _, ok := u.Property("role"); ok {
		t.Error("nil receiver Property should return (_, false)")
	}
	if u.Properties().Len() != 0 {
		t.Error("nil receiver Properties should return empty")
	}
	if !u.Source().IsZero() || u.Relation() != "" || !u.TargetType().IsZero() || u.TargetKey() != "" || u.Required() || u.Reason() != 0 {
		t.Error("a nil UnresolvedEdge's accessors should return zero values")
	}
}

// The text of the zero value, or of one out of range, is no wire text.
func TestUnresolvedReason_TheZeroNamesNoReason(t *testing.T) {
	for _, r := range []graph.UnresolvedReason{0, graph.ReasonEmpty + 1} {
		if r == graph.ReasonTargetMissing || r == graph.ReasonAbsent || r == graph.ReasonEmpty {
			t.Errorf("UnresolvedReason(%d) is a named reason", uint8(r))
		}
		if got, want := r.String(), fmt.Sprintf("UnresolvedReason(%d)", uint8(r)); got != want {
			t.Errorf("String() = %q, want %q", got, want)
		}
	}
}

func TestDuplicate_NilReceiver(t *testing.T) {
	var d graph.Duplicate
	if !d.Instance().IsZero() || !d.Conflict().IsZero() {
		t.Error("a nil Duplicate's accessors should return zero values")
	}
}

func TestGraph_Check_MultipleUnresolved_SameTarget(t *testing.T) {
	s := testSchemaWithAssociation(t)
	g := graph.New(s)
	ctx := t.Context()

	for _, name := range []string{"alice", "bob", "carol"} {
		person := mustValidInstanceWithEdge(t, s, "Person",
			[]any{name}, map[string]any{"name": name},
			"EMPLOYER", [][]any{{"missing-acme"}})

		if err := g.Add(ctx, person); err != nil {
			t.Errorf("Add: %v", err)
		}
	}

	result := diagtest.Failures(t, g.Check(ctx))

	if diagtest.Err(result) == nil {
		t.Error("Check should fail with multiple unresolved required associations")
	}

	count := 0
	sources := make(map[string]bool)
	for issue := range result.Issues() {
		if issue.Code() == diag.E_UNRESOLVED_REQUIRED {
			count++
			for _, d := range issue.Details() {
				if d.Key == diag.DetailKeyPK {
					sources[d.Value] = true
				}
			}
		}
	}
	if count != 3 {
		t.Errorf("Expected exactly 3 E_UNRESOLVED_REQUIRED issues, got %d", count)
	}
	for _, name := range []string{`["alice"]`, `["bob"]`, `["carol"]`} {
		if !sources[name] {
			t.Errorf("Missing diagnostic for source %s", name)
		}
	}
}

func TestGraph_ForwardReference_Multiple_Unresolved_Snapshot(t *testing.T) {
	s := testSchemaWithAssociation(t)
	g := graph.New(s)
	ctx := t.Context()

	for _, name := range []string{"alice", "bob", "carol"} {
		person := mustValidInstanceWithEdge(t, s, "Person",
			[]any{name}, map[string]any{"name": name},
			"EMPLOYER", [][]any{{"acme"}})

		if err := g.Add(ctx, person); err != nil {
			t.Errorf("Add: %v", err)
		}
	}

	snap := g.Snapshot()
	unresolved := slices.Collect(snap.Unresolved())

	if len(unresolved) != 3 {
		t.Errorf("Expected 3 unresolved edges, got %d", len(unresolved))
	}

	sources := make(map[string]bool)
	for _, ur := range unresolved {
		sources[ur.Source().PrimaryKey().String()] = true
		if ur.TargetKey() != `["acme"]` {
			t.Errorf("Unresolved target key should be [\"acme\"], got %s", ur.TargetKey())
		}
	}
	for _, name := range []string{`["alice"]`, `["bob"]`, `["carol"]`} {
		if !sources[name] {
			t.Errorf("Missing unresolved edge from source %s", name)
		}
	}
}

func TestGraph_Check_RequiredAbsent(t *testing.T) {
	s := testSchemaWithAssociation(t)
	g := graph.New(s)
	ctx := t.Context()

	person := mustValidInstance(t, s, "Person",
		[]any{"alice"}, map[string]any{"name": "Alice"})

	if err := g.Add(ctx, person); err != nil {
		t.Errorf("Add: %v", err)
	}

	result := diagtest.Failures(t, g.Check(ctx))

	if diagtest.Err(result) == nil {
		t.Error("Check should fail with absent required association")
	}

	foundAbsent := false
	for issue := range result.Issues() {
		if issue.Code() == diag.E_UNRESOLVED_REQUIRED {
			for _, d := range issue.Details() {
				if d.Key == "reason" && d.Value == "absent" {
					foundAbsent = true
					break
				}
			}
		}
	}
	if !foundAbsent {
		t.Error("Expected E_UNRESOLVED_REQUIRED with reason='absent'")
	}
	assertUnresolvedNamesNoTarget(t, result, "association field is absent")
}

func TestGraph_Check_UnresolvedRequired_HasProvenanceSpan(t *testing.T) {
	s := testSchemaWithAssociation(t)
	g := graph.New(s)
	ctx := t.Context()

	prov := instance.NewProvenance(
		"test.json",
		path.Root.Key("people").Index(0),
		location.Span{
			Start: location.Position{Line: 5, Column: 3},
			End:   location.Position{Line: 10, Column: 5},
		},
	)

	inst := instancetest.ValidRaw(t, s, "Person", instance.RawInstance{
		Properties: map[string]any{"id": "alice", "name": "Alice", "employer": map[string]any{"_target_id": "missing-company"}},
		Provenance: prov,
	})

	if err := g.Add(ctx, inst); err != nil {
		t.Errorf("Add: %v", err)
	}

	result := diagtest.Failures(t, g.Check(ctx))

	if diagtest.Err(result) == nil {
		t.Fatal("Check should fail with unresolved required association")
	}

	foundWithSpan := false
	for issue := range result.Issues() {
		if issue.Code() == diag.E_UNRESOLVED_REQUIRED {
			span := issue.Span()
			if span.Start.Line == 5 && span.Start.Column == 3 {
				foundWithSpan = true
				break
			}
		}
	}

	if !foundWithSpan {
		t.Error("Expected E_UNRESOLVED_REQUIRED diagnostic to have provenance span attached")
	}
}

func TestGraph_BackwardReference_Basic(t *testing.T) {
	s := testSchemaWithAssociation(t)
	g := graph.New(s)
	ctx := t.Context()

	company := mustValidInstance(t, s, "Company",
		[]any{"acme"}, map[string]any{"name": "Acme Corp"})

	addErr := g.Add(ctx, company)
	if err := addErr; err != nil {
		t.Errorf("Add company should succeed: %v", err)
	}

	snap := g.Snapshot()
	assertUnresolvedCount(t, snap, 0)
	assertEdgeCount(t, snap, 0)

	person := mustValidInstanceWithEdge(t, s, "Person",
		[]any{"alice"}, map[string]any{"name": "Alice"},
		"EMPLOYER", [][]any{{"acme"}})

	addErr = g.Add(ctx, person)
	if err := addErr; err != nil {
		t.Errorf("Add person should succeed: %v", err)
	}

	snap = g.Snapshot()
	assertUnresolvedCount(t, snap, 0)
	assertEdgeCount(t, snap, 1)

	edges := slices.Collect(snap.Edges())
	if edges[0].Source().TypeName() != "Person" {
		t.Errorf("Edge source should be Person, got %s", edges[0].Source().TypeName())
	}
	if edges[0].Target().TypeName() != "Company" {
		t.Errorf("Edge target should be Company, got %s", edges[0].Target().TypeName())
	}
}

func TestGraph_BackwardReference_Multiple(t *testing.T) {
	s := testSchemaWithAssociation(t)
	g := graph.New(s)
	ctx := t.Context()

	company := mustValidInstance(t, s, "Company",
		[]any{"acme"}, map[string]any{"name": "Acme Corp"})

	if err := g.Add(ctx, company); err != nil {
		t.Errorf("Add: %v", err)
	}

	for _, name := range []string{"alice", "bob", "carol"} {
		person := mustValidInstanceWithEdge(t, s, "Person",
			[]any{name}, map[string]any{"name": name},
			"EMPLOYER", [][]any{{"acme"}})

		if err := g.Add(ctx, person); err != nil {
			t.Errorf("Add: %v", err)
		}
	}

	snap := g.Snapshot()
	assertUnresolvedCount(t, snap, 0)
	assertEdgeCount(t, snap, 3)

	sources := make(map[string]bool)
	for edge := range snap.Edges() {
		sources[edge.Source().PrimaryKey().String()] = true
		if edge.Target().PrimaryKey().String() != `["acme"]` {
			t.Errorf("Edge target should be [\"acme\"], got %s", edge.Target().PrimaryKey().String())
		}
	}
	for _, name := range []string{`["alice"]`, `["bob"]`, `["carol"]`} {
		if !sources[name] {
			t.Errorf("Missing edge from source %s", name)
		}
	}
}

func TestGraph_CircularReference_Basic(t *testing.T) {
	s := testSchemaWithMutualAssociations(t)
	g := graph.New(s)
	ctx := t.Context()

	typeA := mustValidInstanceWithEdge(t, s, "TypeA",
		[]any{"a1"}, map[string]any{"name": "A1"},
		"REF_B", [][]any{{"b1"}})

	if err := g.Add(ctx, typeA); err != nil {
		t.Errorf("Add: %v", err)
	}

	snap := g.Snapshot()
	assertUnresolvedCount(t, snap, 1)

	typeB := mustValidInstanceWithEdge(t, s, "TypeB",
		[]any{"b1"}, map[string]any{"name": "B1"},
		"REF_A", [][]any{{"a1"}})

	if err := g.Add(ctx, typeB); err != nil {
		t.Errorf("Add: %v", err)
	}

	snap = g.Snapshot()
	assertUnresolvedCount(t, snap, 0)
	assertEdgeCount(t, snap, 2)

	checkErr := g.Check(ctx)
	if err := checkErr; err != nil {
		t.Errorf("Check should succeed for resolved circular references: %v", err)
	}
}

func TestGraph_CircularReference_Chain(t *testing.T) {
	s := testSchemaWithCircularChain(t)
	g := graph.New(s)
	ctx := t.Context()

	typeA := mustValidInstanceWithEdge(t, s, "TypeA",
		[]any{"a1"}, map[string]any{"name": "A1"},
		"REF_B", [][]any{{"b1"}})

	if err := g.Add(ctx, typeA); err != nil {
		t.Errorf("Add: %v", err)
	}

	typeB := mustValidInstanceWithEdge(t, s, "TypeB",
		[]any{"b1"}, map[string]any{"name": "B1"},
		"REF_C", [][]any{{"c1"}})

	if err := g.Add(ctx, typeB); err != nil {
		t.Errorf("Add: %v", err)
	}

	snap := g.Snapshot()
	assertEdgeCount(t, snap, 1)
	assertUnresolvedCount(t, snap, 1)

	typeC := mustValidInstanceWithEdge(t, s, "TypeC",
		[]any{"c1"}, map[string]any{"name": "C1"},
		"REF_A", [][]any{{"a1"}})

	if err := g.Add(ctx, typeC); err != nil {
		t.Errorf("Add: %v", err)
	}

	snap = g.Snapshot()
	assertUnresolvedCount(t, snap, 0)
	assertEdgeCount(t, snap, 3)

	checkErr := g.Check(ctx)
	if err := checkErr; err != nil {
		t.Errorf("Check should succeed for resolved circular chain: %v", err)
	}

	edges := slices.Collect(snap.Edges())
	if len(edges) != 3 {
		t.Fatalf("Expected 3 edges in cycle, got %d", len(edges))
	}

	edgeMap := make(map[string]string) // source → target
	for _, edge := range edges {
		src := edge.Source().TypeName()
		tgt := edge.Target().TypeName()
		edgeMap[src] = tgt
	}

	if edgeMap["TypeA"] != "TypeB" {
		t.Errorf("Expected TypeA→TypeB, got TypeA→%s", edgeMap["TypeA"])
	}
	if edgeMap["TypeB"] != "TypeC" {
		t.Errorf("Expected TypeB→TypeC, got TypeB→%s", edgeMap["TypeB"])
	}
	if edgeMap["TypeC"] != "TypeA" {
		t.Errorf("Expected TypeC→TypeA, got TypeC→%s", edgeMap["TypeC"])
	}
}
