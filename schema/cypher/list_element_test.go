package cypher

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/schema"
)

func loadInline(t *testing.T, src string) schema.Schema {
	t.Helper()
	s, loadErr := schema.LoadString(context.Background(), src, "list_element.yammm")
	if err := loadErr; err != nil {
		t.Fatalf("fixture is not valid yammm, so it cannot exercise the emitter: %v", err)
	}
	return s
}

func TestConstraints_UnsupportedListElement(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		property string
		wantKind string // the element kind named in the message
	}{{
		name:     "nested list",
		property: "matrix List<List<Integer>> required",
		wantKind: "List",
	}, {
		name:     "list of vectors",
		property: "embeddings List<Vector[768]> required",
		wantKind: "Vector",
	}, {
		// An alias resolves before the element kind is judged, so the kind named is never "Alias".
		name:     "list of a list-typed alias",
		property: "codes List<Codes> required",
		wantKind: "List",
	}}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := loadInline(t, `schema "le"
type Codes = List<String>
type A {
    id   String primary
    name String required
    `+tc.property+`
}
`)

			constraints, result := diagtest.Capture(t, func(warn func(diag.Issue)) ([]Constraint, error) {
				return Config{}.Constraints(s, WithWarnings(warn))
			})

			if diagtest.Err(result) == nil {
				t.Fatalf("emitted %d constraints for a property Neo4j cannot express", len(constraints))
			}
			// A partial script would silently lack guarantees an operator believes were applied.
			if constraints != nil {
				t.Errorf("returned %d constraints alongside the error; the contract is (nil, result)", len(constraints))
			}

			var codes, messages []string
			for iss := range result.Errors() {
				codes = append(codes, iss.Code().String())
				messages = append(messages, iss.Message())
			}
			if !slices.Contains(codes, E_NEO4J_UNSUPPORTED_TYPE.String()) {
				t.Errorf("codes = %v; want %s", codes, E_NEO4J_UNSUPPORTED_TYPE)
			}

			joined := strings.Join(messages, " | ")
			for _, want := range []string{propertyNameOf(tc.property), tc.wantKind} {
				if !strings.Contains(joined, want) {
					t.Errorf("diagnostic does not name %q: %s", want, joined)
				}
			}
		})
	}
}

// The write path's sentinel names the neo4j package, which this call never reaches.
func TestConstraints_UnsupportedListElementNamesNoPackage(t *testing.T) {
	t.Parallel()
	s := loadInline(t, `schema "le"
type A {
    id     String primary
    matrix List<List<Integer>> required
}
`)
	_, result := diagtest.Capture(t, func(warn func(diag.Issue)) ([]Constraint, error) {
		return Config{}.Constraints(s, WithWarnings(warn))
	})
	var issues []diag.Issue
	for iss := range result.Errors() {
		issues = append(issues, iss)
	}
	if len(issues) != 1 {
		t.Fatalf("got %d issues, want 1: %v", len(issues), issues)
	}
	if got, want := issues[0].Message(), `unsupported list element type for property "matrix" on type "A": list element kind List`; got != want {
		t.Errorf("message = %q; want %q", got, want)
	}
	i := slices.IndexFunc(issues[0].Details(), func(d diag.Detail) bool { return d.Key == diag.DetailKeyDetail })
	if i < 0 {
		t.Fatalf("no %s detail: %v", diag.DetailKeyDetail, issues[0].Details())
	}
	if got, want := issues[0].Details()[i].Value, "list element kind List"; got != want {
		t.Errorf("detail = %q; want %q", got, want)
	}
}

func propertyNameOf(declaration string) string {
	name, _, _ := strings.Cut(declaration, " ")
	return name
}

func TestConstraints_UnsupportedListElementNamesAnImportedTypeByItsAlias(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{
		"main.yammm": []byte("schema \"main\"\n\nimport \"./grid\" as g\n\ntype A {\n\tid String primary\n\t--> HAS (one) g.A\n}\n"),
		"grid.yammm": []byte("schema \"grid\"\n\ntype A {\n\tid String primary\n\tmatrix List<List<Integer>> required\n}\n"),
	}, "main.yammm", schema.WithSourcesOnly(true), schema.WithModuleRoot("."))
	if err != nil {
		t.Fatal(err)
	}
	_, result := diagtest.Capture(t, func(warn func(diag.Issue)) ([]Constraint, error) {
		return Config{}.Constraints(s, WithWarnings(warn))
	})
	var issues []diag.Issue
	for iss := range result.Errors() {
		issues = append(issues, iss)
	}
	if len(issues) != 1 {
		t.Fatalf("got %d issues, want 1: %v", len(issues), issues)
	}
	if got, want := issues[0].Message(), `unsupported list element type for property "matrix" on type "g.A": list element kind List`; got != want {
		t.Errorf("message = %q; want %q", got, want)
	}
	i := slices.IndexFunc(issues[0].Details(), func(d diag.Detail) bool { return d.Key == diag.DetailKeyType })
	if i < 0 || issues[0].Details()[i].Value != "g.A" {
		t.Errorf("type_name detail in %v, want g.A", issues[0].Details())
	}
}
