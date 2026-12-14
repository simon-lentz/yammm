package instance_test

import (
	"maps"
	"slices"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/schema"
)

const issuePlaceSchema = `schema "placed"

part type Item {
	id String primary
	n Integer
	! "next" n + 1 > 0
}

type Pair {
	a String primary
	b String primary
}

type Owner {
	id String primary
	*-> MUST (one:many) Item
	*-> SOLO (_:one) Item
	--> PAIR (_:one) Pair
}
`

// Each relation fault stands at the key it is about and states what it found:
// the relation's own key, one child of it, or one field of an edge object.
func TestValidateOne_PlacesARelationFaultAtItsOwnKey(t *testing.T) {
	t.Parallel()
	s := mustLoad(t, issuePlaceSchema)
	item := func(id string) map[string]any { return map[string]any{"id": id, "n": 1} }
	for _, c := range []struct {
		name          string
		code          diag.Code
		props         map[string]any
		path, message string
		details       []diag.Detail
	}{
		{
			"an empty required composition", diag.E_UNRESOLVED_REQUIRED_COMPOSITION,
			map[string]any{"must": []any{}},
			"$.must", "", nil,
		},
		{
			"two children of a (one) composition", diag.E_DUPLICATE_COMPOSED_PK,
			map[string]any{"solo": []any{item("a"), item("b")}},
			"$.solo", "",
			[]diag.Detail{{Key: diag.DetailKeyExpected, Value: "1 child"}, {Key: diag.DetailKeyGot, Value: "2 children"}},
		},
		{
			"a child's invariant that cannot be evaluated", diag.E_EVAL_ERROR,
			map[string]any{"must": []any{item("a"), map[string]any{"id": "b"}}},
			"$.must[1]", "", nil,
		},
		{
			"a target key with a field left out", diag.E_PARTIAL_COMPOSITE_FK,
			map[string]any{"pair": map[string]any{"_target_a": "x"}},
			"$.pair", "incomplete composite FK: missing _target_b",
			[]diag.Detail{{Key: diag.DetailKeyExpected, Value: "_target_a, _target_b"}, {Key: diag.DetailKeyGot, Value: "_target_a"}},
		},
		{
			"a target key with a null field", diag.E_TYPE_MISMATCH,
			map[string]any{"pair": map[string]any{"_target_a": "x", "_target_b": nil}},
			"$.pair._target_b", "", nil,
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			props := map[string]any{"id": "o", "must": []any{item("a")}}
			maps.Copy(props, c.props)
			issue := drawnIssue(t, s, "Owner", c.code, props)
			if issue.Path() != c.path {
				t.Errorf("path = %s, want %s", issue.Path(), c.path)
			}
			if c.message != "" && issue.Message() != c.message {
				t.Errorf("message = %q, want %q", issue.Message(), c.message)
			}
			for _, want := range c.details {
				if !slices.Contains(issue.Details(), want) {
					t.Errorf("details = %v, want %v among them", issue.Details(), want)
				}
			}
		})
	}
}

// An unknown field's issue names the type as the caller named it.
func TestValidateOne_NamesAnImportedTypeAsItsCallerDoes(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{
		"entry.yammm": []byte("schema \"entry\"\n\nimport \"base.yammm\" as base\n\ntype Q {\n\tid String primary\n\t--> B (_:one) base.B\n}\n"),
		"base.yammm":  []byte("schema \"base\"\n\ntype B {\n\tid String primary\n}\n"),
	}, "entry.yammm", schema.WithSourcesOnly(true), schema.WithModuleRoot("."))
	if err != nil {
		t.Fatal(err)
	}
	issue := drawnIssue(t, s, "base.B", diag.E_UNKNOWN_FIELD, map[string]any{"id": "b", "zz": 1})
	if want := (diag.Detail{Key: diag.DetailKeyType, Value: "base.B"}); !slices.Contains(issue.Details(), want) {
		t.Errorf("details = %v, want %v among them", issue.Details(), want)
	}
}

func drawnIssue(t *testing.T, s schema.Schema, typeName string, code diag.Code, props map[string]any) diag.Issue {
	t.Helper()
	_, err := instance.NewValidator(s).ValidateOne(t.Context(), typeName, instance.RawInstance{Properties: props})
	for issue := range diagtest.Failures(t, err).Issues() {
		if issue.Code() == code {
			return issue
		}
	}
	t.Fatalf("no %s in %v", code, err)
	return diag.Issue{}
}
