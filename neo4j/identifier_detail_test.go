package neo4j

import (
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/schema/cypher"
)

func detailsOf(t *testing.T, res diag.Result, code diag.Code) map[string]string {
	t.Helper()
	for issue := range res.Issues() {
		if issue.Code() != code {
			continue
		}
		out := map[string]string{}
		for _, d := range issue.Details() {
			out[d.Key] = d.Value
		}
		return out
	}
	return nil
}

// Each label break carries its format and its reason as the detail, and names a
// schema only when the issue is about one: a label setting names none.
func TestInvalidIdentifier_EachLabelBreakCarriesItsReason(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, src string
		c         cypher.Config
		want      map[string]string
	}{
		{
			"a schema name holding the separator", "schema \"a__B\"\n\ntype C {\n\tid String primary\n}\n",
			cypher.Config{},
			map[string]string{
				"schema_name": "a__B",
				"detail":      `the separator "__" occurs in the name or runs into it from the name's end, so the label reads two ways`,
			},
		},
		{
			"a prefix starting with a digit", "schema \"A\"\n\ntype C {\n\tid String primary\n}\n",
			cypher.Config{LabelPrefix: "9"},
			map[string]string{"schema_name": "", "detail": "the prefix is not an ASCII letter or underscore followed by ASCII letters, digits and underscores"},
		},
		{
			"a separator that is no identifier text", "schema \"A\"\n\ntype C {\n\tid String primary\n}\n",
			cypher.Config{LabelSeparator: "-"},
			map[string]string{"schema_name": "", "detail": "the separator is not ASCII letters, digits and underscores"},
		},
	} {
		s, err := schema.LoadString(t.Context(), tc.src, "x.yammm")
		if s.IsZero() {
			t.Fatalf("%s: load: %s", tc.name, err)
		}
		_, res := diagtest.Issues(t, func() (*graphShape, error) {
			return shapeFor(tc.c, s)
		})
		got := detailsOf(t, res, cypher.E_NEO4J_INVALID_IDENTIFIER)
		if got == nil {
			t.Fatalf("%s: no E_NEO4J_INVALID_IDENTIFIER: %s", tc.name, res)
		}
		if got["format"] == "" {
			t.Errorf("%s: the issue is missing the format detail: %v", tc.name, got)
		}
		for key, want := range tc.want {
			if got[key] != want {
				t.Errorf("%s: %q detail = %q, want %q", tc.name, key, got[key], want)
			}
		}
	}
}
