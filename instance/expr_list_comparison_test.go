package instance_test

import (
	"maps"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/schema"
)

// invariantCodes loads a one-type schema carrying inv and returns the codes props draws, which tell an
// invariant that is false from one that cannot be evaluated.
func invariantCodes(t *testing.T, decls, inv string, props map[string]any) []diag.Code {
	t.Helper()
	src := "schema \"x\"\n\ntype T {\n\tid String primary\n" + decls +
		"\t! \"probe\" " + inv + "\n}\n"
	s, err := schema.LoadString(t.Context(), src, "x.yammm")
	if err != nil {
		t.Fatalf("schema carrying %q did not load: %s", inv, err)
	}
	all := map[string]any{"id": "a"}
	maps.Copy(all, props)
	_, res := diagtest.Issues(t, func() (instance.ValidInstance, error) {
		return instance.NewValidator(s).ValidateOne(t.Context(), "T", instance.RawInstance{Properties: all})
	})
	var codes []diag.Code
	for issue := range res.Issues() {
		codes = append(codes, issue.Code())
	}
	return codes
}

// A list arrives as an immutable.Slice. The truth values follow the order nil < bool < numeric < string <
// list.
func TestListComparison_EveryOperatorEvaluates(t *testing.T) {
	const decls = "\ttags List<String>\n"
	props := map[string]any{"tags": []any{"alpha", "beta"}}

	for _, tc := range []struct {
		name string
		inv  string
		want bool
	}{
		{"equal to nil is false", `tags == nil`, false},
		{"not equal to nil is true", `tags != nil`, true},
		{"not equal to a string is true", `tags != "x"`, true},
		{"equal to a matching literal", `tags == ["alpha", "beta"]`, true},
		{"equal to a shorter literal is false", `tags == ["alpha"]`, false},
		{"ordered above a string", `tags > "z"`, true},
		{"not ordered below a string", `tags < "z"`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			codes := invariantCodes(t, decls, tc.inv, props)
			for _, c := range codes {
				if strings.Contains(c.String(), "EVAL_ERROR") {
					t.Fatalf("%s: %s — the comparison did not evaluate", tc.inv, c)
				}
			}
			passed := len(codes) == 0
			if passed != tc.want {
				t.Errorf("%s: passed = %v, want %v (codes %v)", tc.inv, passed, tc.want, codes)
			}
		})
	}
}

func TestListComparison_VectorProperty(t *testing.T) {
	const decls = "\tembedding Vector[3]\n"
	props := map[string]any{"embedding": []any{1.0, 2.0, 3.0}}

	codes := invariantCodes(t, decls, `embedding == [1.0, 2.0, 3.0]`, props)
	if len(codes) != 0 {
		t.Errorf("a Vector did not compare equal to its own literal: %v", codes)
	}
}

// immutable wraps a nil slice as an empty Slice, so an absent property needs its own case.
func TestListComparison_AbsentListIsNil(t *testing.T) {
	const decls = "\ttags List<String>\n"

	codes := invariantCodes(t, decls, `tags == nil`, map[string]any{})
	if len(codes) != 0 {
		t.Errorf("an absent List property was not nil: %v", codes)
	}
}

// These read two values the order cannot rank as unequal, so a failure here is a wrong answer and not a
// diagnostic.
func TestListComparison_CollectionBuiltinsCompareLists(t *testing.T) {
	for _, tc := range []struct {
		name  string
		decls string
		inv   string
		props map[string]any
		want  bool
	}{
		{
			"Unique dedupes two equal lists",
			"\ttags List<String>\n", `[tags, tags] -> Unique -> Len == 1`,
			map[string]any{"tags": []any{"a"}},
			true,
		},
		{
			"in finds a list among list literals",
			"\ttags List<String>\n", `tags in [["a"], ["b"]]`,
			map[string]any{"tags": []any{"a"}},
			true,
		},
		{
			"in reports absence honestly",
			"\ttags List<String>\n", `tags in [["b"], ["c"]]`,
			map[string]any{"tags": []any{"a"}},
			false,
		},
		{
			"Unique dedupes nested lists",
			"\tnested List<List<String>>\n", `nested -> Unique -> Len == 1`,
			map[string]any{"nested": []any{[]any{"a"}, []any{"a"}}},
			true,
		},
		{
			"Contains distinguishes an element from a list",
			"\ttags List<String>\n", `tags -> Contains(["a"])`,
			map[string]any{"tags": []any{"a"}},
			false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			codes := invariantCodes(t, tc.decls, tc.inv, tc.props)
			for _, c := range codes {
				if strings.Contains(c.String(), "EVAL_ERROR") {
					t.Fatalf("%s: %s", tc.inv, c)
				}
			}
			if passed := len(codes) == 0; passed != tc.want {
				t.Errorf("%s: passed = %v, want %v", tc.inv, passed, tc.want)
			}
		})
	}
}
