package cypher

import (
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/diagtest"
)

func TestQuoteIdentifier(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ name, want string }{
		{"book_catalog__Publisher", "`book_catalog__Publisher`"},
		{"MATCH", "`MATCH`"},
		{"a`b", "`a``b`"},
	} {
		if got := QuoteIdentifier(tt.name); got != tt.want {
			t.Errorf("QuoteIdentifier(%q) = %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestCheckIdentifiers_NoCollision(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "multiple_types.yammm")
	if err := (Config{}).CheckIdentifiers(s); err != nil {
		t.Errorf("CheckIdentifiers returned errors for non-colliding schema: %v", err)
	}
}

// The label takes the name of the schema that declares the type.
func TestConfig_Label(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "multiple_types.yammm")
	widget, ok := s.Type("Widget")
	if !ok {
		t.Fatal("no type Widget")
	}
	for _, tc := range []struct {
		c    Config
		want string
	}{
		{Config{}, "multi_test__Widget"},
		{Config{LabelSeparator: "_"}, "multi_test_Widget"},
		{Config{LabelPrefix: "app_"}, "app_multi_test__Widget"},
	} {
		if got := tc.c.Label(widget); got != tc.want {
			t.Errorf("%+v.Label(Widget) = %q, want %q", tc.c, got, tc.want)
		}
	}
}

func TestConstraints_ALabelSettingIsReportedOnce(t *testing.T) {
	t.Parallel()

	s := loadInline(t, "schema \"g\"\n\ntype T {\n\tid String primary\n}\n\ntype U {\n\tid String primary\n}\n")
	_, result := diagtest.Capture(t, func(warn func(diag.Issue)) ([]Constraint, error) {
		return Config{LabelSeparator: "-"}.Constraints(s, WithWarnings(warn))
	})
	if got := result.CodeCounts(diag.Error)[E_NEO4J_INVALID_IDENTIFIER]; got != 1 {
		t.Errorf("%d E_NEO4J_INVALID_IDENTIFIER issues, want one for the separator:\n%s", got, result)
	}
}

// Schema "a__B" writes a__B__C for its type C, which schema "a" writes for its type B__C. Every emitter
// refuses the property match too, so one that judged on after CheckIdentifiers would report it.
func TestGenerators_RefuseALabelThatDoesNotDecode(t *testing.T) {
	t.Parallel()

	s := loadInline(t, "schema \"a__B\"\n\ntype C {\n\tid String primary\n\tmatch String required @index\n}\n")
	want := diagtest.Failures(t, Config{}.CheckIdentifiers(s))
	if diagtest.Err(want) == nil || !strings.Contains(want.String(), `schema "a__B" composes no node label`) {
		t.Fatalf("CheckIdentifiers = %v, want the schema refused", want)
	}
	constraints, cResult := diagtest.Capture(t, func(warn func(diag.Issue)) ([]Constraint, error) {
		return Config{}.Constraints(s, WithWarnings(warn))
	})
	indexes, iResult := diagtest.Issues(t, func() ([]Index, error) {
		return Config{}.Indexes(s)
	})
	if constraints != nil || indexes != nil {
		t.Errorf("Constraints = %v, Indexes = %v, want nil for a refused schema", constraints, indexes)
	}
	for _, got := range []diag.Result{cResult, iResult} {
		if got.String() != want.String() {
			t.Errorf("a generator's result =\n%s\nwant CheckIdentifiers' alone =\n%s", got, want)
		}
	}
}
