package parse

import (
	"slices"
	"testing"

	"github.com/simon-lentz/yammm/internal/yammmtest/sourcetest"

	"github.com/simon-lentz/yammm/diag"
)

// TestParse_UngrammaticalHoldsTheLanguagesRefusals pins File.Ungrammatical: an
// issue for text this package's grammar matches and SPEC's Grammar Summary
// refuses is in it, and an issue for a constraint argument a later rule refuses
// is not. Every issue in it is one of the issue list, in the list's order.
func TestParse_UngrammaticalHoldsTheLanguagesRefusals(t *testing.T) {
	t.Parallel()
	rows := []struct {
		name, src string
		want      []diag.Code
	}{
		{"clean", checkSource(`n Integer`), nil},
		{"inverted bounds", checkSource(`n Integer[5, 1]`), nil},
		{"a duplicate enum value", checkSource(`e Enum["a", "a"]`), nil},
		{"a vector of no dimensions", checkSource(`v Vector[0]`), nil},
		{"a syntax error", checkSource(`n Integer primary primary`), nil},
		{"an enum of one value", checkSource(`e Enum["a"]`), []diag.Code{diag.E_INVALID_CONSTRAINT}},
		{"a lower-case association name", checkSource("--> works_at T"), []diag.Code{diag.E_INVALID_NAME}},
		{"a lower-case composition name", checkSource("*-> holds T"), []diag.Code{diag.E_INVALID_NAME}},
		{"a schema name that is no identifier", "schema \"Vehicle Management\"\ntype T {\n\tid String primary\n}\n", []diag.Code{diag.E_INVALID_NAME}},
		{"two in one type", checkSource("e Enum[\"a\"]\n\t--> worksAt T"), []diag.Code{diag.E_INVALID_CONSTRAINT, diag.E_INVALID_NAME}},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			f, issues := Parse([]byte(row.src), sourcetest.ID("s.yammm"))
			var got []diag.Code
			at := 0
			for _, u := range f.Ungrammatical {
				got = append(got, u.Code())
				found := slices.IndexFunc(issues[at:], func(iss diag.Issue) bool {
					return iss.Message() == u.Message() && iss.Span() == u.Span() && iss.Code() == u.Code()
				})
				if found < 0 {
					t.Errorf("Ungrammatical holds %q, which the issue list does not hold after the one before it", u.Message())
					continue
				}
				at += found + 1
			}
			if !slices.Equal(got, row.want) {
				t.Errorf("Ungrammatical codes = %v, want %v", got, row.want)
			}
		})
	}
}
