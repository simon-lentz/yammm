package instance_test

import (
	"slices"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/yammmtest"
)

const exactKeysSchema = `schema "k"

type Company {
    id String primary
}

part type Line {
    n String primary
}

type Person {
    id String primary
    name String required
    --> WORKS_AT (one) Company {
        title String required
    }
    *-> LINES (many) Line
}

type Order {
    id String primary
    *-> REQ (one) Line
}
`

// issuesAt renders each issue as its code and path, sorted, and fails on one with a reason detail.
func issuesAt(t *testing.T, res diag.Result) []string {
	t.Helper()
	var out []string
	for is := range res.Issues() {
		out = append(out, is.Code().String()+" "+is.Path())
		if _, ok := detail(is, diag.DetailKeyReason); ok {
			t.Errorf("%s carries a reason detail", is.Code())
		}
	}
	slices.Sort(out)
	return out
}

// The member the key was meant for stays absent.
func TestValidate_AKeyInAnotherCaseIsAnUnknownField(t *testing.T) {
	t.Parallel()
	v := instance.NewValidator(loadSrc(t, exactKeysSchema))
	for _, c := range []struct {
		name  string
		props map[string]any
		want  []string
	}{
		{
			"a property",
			map[string]any{"id": "p", "Name": "n"},
			[]string{"E_MISSING_REQUIRED $", "E_UNKNOWN_FIELD $.Name"},
		},
		{
			"an association's field",
			map[string]any{"id": "p", "name": "n", "Works_At": map[string]any{"_target_id": "c", "title": "t"}},
			[]string{"E_UNKNOWN_FIELD $.Works_At"},
		},
		{
			"a composition's field",
			map[string]any{"id": "p", "name": "n", "LINES": []any{map[string]any{"n": "a"}}},
			[]string{"E_UNKNOWN_FIELD $.LINES"},
		},
		// A member that was read would report its broken rules.
		{
			"an association's field holding a broken edge",
			map[string]any{"id": "p", "name": "n", "Works_At": map[string]any{"title": "t"}},
			[]string{"E_UNKNOWN_FIELD $.Works_At"},
		},
		{
			"a composition's field holding a broken child",
			map[string]any{"id": "p", "name": "n", "LINES": []any{map[string]any{"bogus": 1}}},
			[]string{"E_UNKNOWN_FIELD $.LINES"},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			valid, res := diagtest.Issues(t, func() (instance.ValidInstance, error) {
				return v.ValidateOne(t.Context(), "Person", instance.RawInstance{Properties: c.props})
			})
			if !valid.IsZero() {
				t.Error("an instance with an unknown field validated")
			}
			yammmtest.Diff(t, c.want, issuesAt(t, res))
		})
	}
}

func TestValidate_AnEdgeKeyInAnotherCaseIsAnUnknownEdgeField(t *testing.T) {
	t.Parallel()
	v := instance.NewValidator(loadSrc(t, exactKeysSchema))
	for _, c := range []struct {
		name string
		edge map[string]any
		want []string
	}{
		{
			"a foreign-key field",
			map[string]any{"_Target_ID": "c", "title": "t"},
			[]string{"E_MISSING_FK_TARGET $.works_at", "E_UNKNOWN_EDGE_FIELD $.works_at._Target_ID"},
		},
		{
			"an edge property",
			map[string]any{"_target_id": "c", "Title": "t"},
			[]string{"E_MISSING_REQUIRED $.works_at", "E_UNKNOWN_EDGE_FIELD $.works_at.Title"},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			_, res := diagtest.Issues(t, func() (instance.ValidInstance, error) {
				return v.ValidateOne(t.Context(), "Person", instance.RawInstance{Properties: map[string]any{
					"id": "p", "name": "n", "works_at": c.edge,
				}})
			})
			yammmtest.Diff(t, c.want, issuesAt(t, res))
		})
	}
}

func TestValidate_ARequiredCompositionInAnotherCaseIsAbsent(t *testing.T) {
	t.Parallel()
	v := instance.NewValidator(loadSrc(t, exactKeysSchema))
	_, res := diagtest.Issues(t, func() (instance.ValidInstance, error) {
		return v.ValidateOne(t.Context(), "Order", instance.RawInstance{Properties: map[string]any{
			"id": "o", "REQ": map[string]any{"n": "a"},
		}})
	})
	var got []string
	for is := range res.Issues() {
		got = append(got, is.Code().String()+" "+is.Path())
	}
	slices.Sort(got)
	yammmtest.Diff(t, []string{"E_UNKNOWN_FIELD $.REQ", "E_UNRESOLVED_REQUIRED_COMPOSITION $"}, got)
}

// The issue kept is the first in sorted order on every run.
func TestValidate_UnknownEdgeFieldsAreSortedUnderACap(t *testing.T) {
	t.Parallel()
	v := instance.NewValidator(loadSrc(t, exactKeysSchema), instance.WithIssueLimit(1))
	for range 20 {
		_, res := diagtest.Issues(t, func() (instance.ValidInstance, error) {
			return v.ValidateOne(t.Context(), "Person", instance.RawInstance{Properties: map[string]any{
				"id": "p", "name": "n",
				"works_at": map[string]any{"_target_id": "c", "title": "t", "zz": 1, "yy": 1, "bb": 1, "aa": 1},
			}})
		})
		got := issuesAt(t, res)
		if len(got) != 1 || got[0] != "E_UNKNOWN_EDGE_FIELD $.works_at.aa" {
			t.Fatalf("kept %v, want the first unknown edge field in sorted order", got)
		}
	}
}

func TestValidate_AForeignKeyValueIssueNamesItsField(t *testing.T) {
	t.Parallel()
	v := instance.NewValidator(loadSrc(t, exactKeysSchema))
	_, res := diagtest.Issues(t, func() (instance.ValidInstance, error) {
		return v.ValidateOne(t.Context(), "Person", instance.RawInstance{Properties: map[string]any{
			"id": "p", "name": "n", "works_at": map[string]any{"_target_id": 5, "title": "t"},
		}})
	})
	yammmtest.Diff(t, []string{"E_TYPE_MISMATCH $.works_at._target_id"}, issuesAt(t, res))
}
