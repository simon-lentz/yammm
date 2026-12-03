package schema_test

import (
	"slices"
	"testing"

	"github.com/simon-lentz/yammm/diag"
)

// TestAnnotation_RefusalsReadInFull pins each annotation refusal's whole
// message: the placement words and sigils of a misplaced or unknown name, the
// sigil of a duplicated one, and the keyword list of each @vector refusal.
func TestAnnotation_RefusalsReadInFull(t *testing.T) {
	t.Parallel()
	const head = "schema \"main\"\ntype T {\n\tid String primary\n"
	for _, c := range []struct {
		name string
		body string
		code diag.Code
		want []string
	}{
		{
			"a property annotation at the type placement", "\t@@writeOnce\n", diag.E_INVALID_ANNOTATION,
			[]string{"@@writeOnce is a property-level annotation; write it as @writeOnce"},
		},
		{
			"an unknown property annotation", "\tx String @nope\n", diag.E_UNKNOWN_ANNOTATION,
			[]string{"unknown annotation @nope"},
		},
		{
			"an unknown type annotation", "\t@@nope\n", diag.E_UNKNOWN_ANNOTATION,
			[]string{"unknown annotation @@nope"},
		},
		{
			"a zero-argument type annotation twice", "\t@@writeOnce\n\t@@writeOnce\n", diag.E_INVALID_ANNOTATION,
			[]string{
				"@@writeOnce is a property-level annotation; write it as @writeOnce",
				`type "T" declares @@writeOnce more than once`,
			},
		},
		{
			"@vector with no keyword", "\te Vector[4] @vector\n", diag.E_INVALID_ANNOTATION,
			[]string{"@vector takes exactly one similarity keyword: cosine or euclidean"},
		},
		{
			"@vector with a literal", "\te Vector[4] @vector(\"bogus\")\n", diag.E_INVALID_ANNOTATION,
			[]string{"@vector similarity must be a bare keyword cosine or euclidean, not a literal"},
		},
		{
			"@vector with an unknown keyword", "\te Vector[4] @vector(dot)\n", diag.E_INVALID_ANNOTATION,
			[]string{`unknown @vector similarity "dot": must be cosine or euclidean`},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			res := loadStringErr(t, head+c.body+"}")
			var got []string
			for i := range res.Issues() {
				if i.Code() != c.code {
					t.Errorf("issue %s %q, want only %s", i.Code(), i.Message(), c.code)
					continue
				}
				got = append(got, i.Message())
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("messages %q, want %q", got, c.want)
			}
		})
	}
}
