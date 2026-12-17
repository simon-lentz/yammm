package instance_test

import (
	"errors"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/yammmtest"
)

const personCompany = `schema "p"

type Company {
    id String primary
}

type Person {
    id String primary
    name String
    --> WORKS_AT (one) Company {
        title String
        note String required
    }
}
`

func TestEdgeProperty_PresentButInvalidIsNotMissing(t *testing.T) {
	v := instance.NewValidator(loadSrc(t, personCompany))
	_, err := v.ValidateOne(t.Context(), "Person", instance.RawInstance{Properties: map[string]any{
		"id": "p", "works_at": map[string]any{"_target_id": "c1", "note": 42},
	}})
	if !errors.Is(err, diag.E_TYPE_MISMATCH) || errors.Is(err, diag.E_MISSING_REQUIRED) {
		t.Errorf("want E_TYPE_MISMATCH alone, got %s", err)
	}
}

// Any other reserved-prefix key is an unknown edge field.
func TestEdgeTarget_TypoedFKFieldIsUnknown(t *testing.T) {
	v := instance.NewValidator(loadSrc(t, personCompany))
	_, res := diagtest.Issues(t, func() (instance.ValidInstance, error) {
		return v.ValidateOne(t.Context(), "Person", instance.RawInstance{Properties: map[string]any{
			"id": "p", "works_at": map[string]any{"_target_id": "c1", "_target_bogus": "z", "note": "n"},
		}})
	})
	if got := mustIssue(t, res, diag.E_UNKNOWN_EDGE_FIELD).Path(); got != "$.works_at._target_bogus" {
		t.Errorf("path = %q", got)
	}
	_, res = diagtest.Issues(t, func() (instance.ValidInstance, error) {
		return v.ValidateOne(t.Context(), "Person", instance.RawInstance{Properties: map[string]any{
			"id": "p", "works_at": map[string]any{"_target_di": "c1", "note": "n"},
		}})
	})
	if !res.HasCode(diag.E_MISSING_FK_TARGET) || !res.HasCode(diag.E_UNKNOWN_EDGE_FIELD) {
		t.Errorf("want E_MISSING_FK_TARGET beside E_UNKNOWN_EDGE_FIELD, got %s", res)
	}
}

func TestEdgeTarget_NullFKNamesTheUnderlyingKind(t *testing.T) {
	v := instance.NewValidator(loadSrc(t, `schema "p"

type Code = String

type Company {
    id Code primary
}

type Person {
    id String primary
    --> WORKS_AT (one) Company
}
`))
	_, res := diagtest.Issues(t, func() (instance.ValidInstance, error) {
		return v.ValidateOne(t.Context(), "Person", instance.RawInstance{Properties: map[string]any{
			"id": "p", "works_at": map[string]any{"_target_id": nil},
		}})
	})
	is := mustIssue(t, res, diag.E_TYPE_MISMATCH)
	yammmtest.Diff(t, []string{"string"}, detailValues(is, "expected"))
}
