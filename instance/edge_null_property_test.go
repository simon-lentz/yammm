package instance_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/schema"
)

func nullEdgePropSchema(t *testing.T) schema.Schema {
	t.Helper()
	s, err := schema.LoadString(t.Context(), `schema "test"
type Company {
    id String primary
}
type Person {
    id String primary
    --> EMPLOYER (_) Company {
        role String required
        note String
    }
}`, "test.yammm")
	if err != nil {
		t.Fatalf("schema: %s", err)
	}
	return s
}

func validateEmployer(t *testing.T, s schema.Schema, employer map[string]any) (instance.ValidInstance, string) {
	t.Helper()
	valid, result := diagtest.Issues(t, func() (instance.ValidInstance, error) {
		return instance.NewValidator(s).ValidateOne(t.Context(), "Person", instance.RawInstance{
			Properties: map[string]any{"id": "1", "employer": employer},
		})
	})
	return valid, result.String()
}

// value.Check and value.Coerce accept nil, so the required check must judge the value and not the key's
// presence.
func TestEdgeNullProperty_ExplicitNullDoesNotSatisfyRequired(t *testing.T) {
	valid, detail := validateEmployer(t, nullEdgePropSchema(t),
		map[string]any{"_target_id": "42", "role": nil})

	if !valid.IsZero() {
		t.Error("an explicit null satisfied a required edge property")
	}
	if !strings.Contains(detail, "missing required edge property") {
		t.Errorf("wrong diagnostic: %s", detail)
	}
}

func TestEdgeNullProperty_AMissingRequiredPropertyIsMissingRequired(t *testing.T) {
	_, res := diagtest.Issues(t, func() (instance.ValidInstance, error) {
		return instance.NewValidator(nullEdgePropSchema(t)).ValidateOne(t.Context(), "Person", instance.RawInstance{
			Properties: map[string]any{"id": "1", "employer": map[string]any{"_target_id": "42"}},
		})
	})
	if got := res.CodeCounts(diag.Error); len(got) != 1 || got[diag.E_MISSING_REQUIRED] != 1 {
		t.Errorf("error codes = %v, want one E_MISSING_REQUIRED: %s", got, res)
	}
}

func TestEdgeNullProperty_NullAndAbsentAgree(t *testing.T) {
	s := nullEdgePropSchema(t)

	_, withNull := validateEmployer(t, s, map[string]any{"_target_id": "42", "role": nil})
	_, withoutKey := validateEmployer(t, s, map[string]any{"_target_id": "42"})

	if withNull != withoutKey {
		t.Errorf("an explicit null and an absent key report differently:\n null: %s\n absent: %s", withNull, withoutKey)
	}
}

// A stored null would be a nil where every reader expects a value.
func TestEdgeNullProperty_OptionalNullIsDropped(t *testing.T) {
	valid, detail := validateEmployer(t, nullEdgePropSchema(t),
		map[string]any{"_target_id": "42", "role": "engineer", "note": nil})

	if valid.IsZero() {
		t.Fatalf("an optional null should validate: %s", detail)
	}
	edge, ok := valid.Edge("EMPLOYER")
	if !ok {
		t.Fatal("the EMPLOYER edge is missing")
	}
	if len(slices.Collect(edge.Targets())) != 1 {
		t.Fatalf("got %d targets, want 1", len(slices.Collect(edge.Targets())))
	}
	if _, present := slices.Collect(edge.Targets())[0].Properties().Get("note"); present {
		t.Error("an optional edge property set to null was stored rather than dropped")
	}
}

// A null key component is a type mismatch and not a missing property.
func TestEdgeNullProperty_FKSlotRuleIsUnchanged(t *testing.T) {
	valid, detail := validateEmployer(t, nullEdgePropSchema(t),
		map[string]any{"_target_id": nil, "role": "engineer"})

	if !valid.IsZero() {
		t.Fatal("a null FK component validated")
	}
	if !strings.Contains(detail, "got null") {
		t.Errorf("the FK slot no longer reports a type mismatch: %s", detail)
	}
	if strings.Contains(detail, "missing required edge property") {
		t.Errorf("the FK slot was folded into the required-property rule: %s", detail)
	}
}
