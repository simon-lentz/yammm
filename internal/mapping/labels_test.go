package mapping

import (
	"slices"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/schema"
)

func loadInline(t *testing.T, src string) schema.Schema {
	t.Helper()
	s, loadErr := schema.LoadString(t.Context(), src, "mapping.yammm")
	if err := loadErr; err != nil {
		t.Fatalf("fixture does not load: %v", err)
	}
	return s
}

func TestLabels_Label(t *testing.T) {
	t.Parallel()
	s := loadInline(t, "schema \"book_catalog\"\n\ntype Publisher {\n\tid String primary\n}\n")
	ty, ok := s.Type("Publisher")
	if !ok {
		t.Fatal("no type Publisher")
	}
	for _, tc := range []struct {
		l    Labels
		want string
	}{
		{Labels{}, "book_catalog__Publisher"},
		{Labels{Separator: "_"}, "book_catalog_Publisher"},
		{Labels{Prefix: "app_"}, "app_book_catalog__Publisher"},
		{Labels{Prefix: "Tenant1_", Separator: "Z"}, "Tenant1_book_catalogZPublisher"},
	} {
		if got := tc.l.Label(ty); got != tc.want {
			t.Errorf("%+v.Label(Publisher) = %q, want %q", tc.l, got, tc.want)
		}
	}
}

// labelBreak applies the identifier rule to raw parts, as CheckIdentifiers does: the setting, then the schema
// name.
func labelBreak(prefix, separator, schemaName string) string {
	l := Labels{Prefix: prefix, Separator: separator}
	sep := l.separator()
	if p := settingProblem(prefix, sep); p != "" {
		return p
	}
	return schemaNameProblem(schemaName, sep)
}

func TestLabels_Rule(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name                    string
		prefix, sep, schemaName string
		refused                 bool
	}{
		{"default", "", "", "book_catalog", false},
		{"a prefix and a separator as configured", "app_", "_x_", "book_catalog", false},
		{"a name ending in an underscore before a letter separator", "", "Z", "geo_", false},
		{"the separator inside the name", "", "", "a__B", true},
		{"a trailing underscore runs into the separator", "", "", "geo_", true},
		{"one underscore as the separator", "", "_", "book_catalog", true},
		{"a name ending in the separator's start", "", "_x_", "a_x", true},
		{"a letter separator the name holds", "", "Z", "Zed", true},
		{"a separator that starts with a digit", "", "9", "app", false},
		{"a prefix that starts with a digit", "9", "", "app", true},
		{"a separator that is no identifier tail", "", "-", "app", true},
	}
	for _, tt := range tests {
		got := labelBreak(tt.prefix, tt.sep, tt.schemaName)
		if (got != "") != tt.refused {
			t.Errorf("%s: labelBreak(%q, %q, %q) = %q, want refused %v",
				tt.name, tt.prefix, tt.sep, tt.schemaName, got, tt.refused)
		}
	}
}

// CheckIdentifiers reports a label setting once for the call and a schema name once per schema. It does not
// judge the name of a schema with no labelled type.
func TestLabels_CheckIdentifiers(t *testing.T) {
	t.Parallel()
	twoTypes := "type A {\n\tid String primary\n}\n\ntype B {\n\tid String primary\n}\n"
	tests := []struct {
		name   string
		l      Labels
		src    string
		issues int
		want   string
	}{
		{"a clean schema", Labels{}, "schema \"app\"\n\n" + twoTypes, 0, ""},
		{"a schema name holding the separator", Labels{}, "schema \"a__B\"\n\n" + twoTypes, 1, `schema "a__B" composes no node label`},
		{"a trailing underscore", Labels{}, "schema \"geo_\"\n\n" + twoTypes, 1, `schema "geo_" composes no node label`},
		{"a separator", Labels{Separator: "-"}, "schema \"app\"\n\n" + twoTypes, 1, `separator "-" compose no node label: the separator is not`},
		{"a prefix", Labels{Prefix: "9"}, "schema \"app\"\n\n" + twoTypes, 1, `label prefix "9" and separator "__" compose no node label: the prefix is not`},
		{"a setting break is reported alone", Labels{Prefix: "9"}, "schema \"a__B\"\n\n" + twoTypes, 1, `label prefix "9" and separator "__" compose no node label`},
		{"a composed keyword", Labels{Separator: "S"}, "schema \"A\"\n\ntype C {\n\tid String primary\n}\n", 0, ""},
		{"an abstract type only", Labels{}, "schema \"geo_\"\n\nabstract type A {\n\tid String primary\n}\n", 0, ""},
		{"a schema break is reported once", Labels{Separator: "T"}, "schema \"STAR\"\n\ntype S {\n\tid String primary\n}\n", 1, `schema "STAR" composes no node label`},
	}
	for _, tt := range tests {
		res := diagtest.Failures(t, tt.l.CheckIdentifiers(loadInline(t, tt.src)))
		issues := 0
		for issue := range res.Issues() {
			issues++
			if issue.Code() != InvalidIdentifier || issue.Severity() != diag.Error {
				t.Errorf("%s: issue %v, want an %s error", tt.name, issue, InvalidIdentifier)
			}
			if !strings.Contains(issue.Message(), tt.want) {
				t.Errorf("%s: message %q, want it to hold %q", tt.name, issue.Message(), tt.want)
			}
		}
		if issues != tt.issues {
			t.Errorf("%s: %d issues, want %d: %v", tt.name, issues, tt.issues, res)
		}
	}
}

func TestLabels_CheckJudgesTheClosure(t *testing.T) {
	t.Parallel()
	sources := map[string][]byte{
		"/virtual/main.yammm": []byte("schema \"main_\"\n\nimport \"./geo\" as geo\n\ntype Site {\n\tid String primary\n\t--> AT (one) geo.Region\n}\n"),
		"/virtual/geo.yammm":  []byte("schema \"geo_\"\n\ntype Region {\n\tid String primary\n}\n"),
	}
	s, loadErr := schema.LoadSourcesWithEntry(t.Context(), sources, "/virtual/main.yammm", schema.WithModuleRoot("/virtual"))
	if err := loadErr; err != nil {
		t.Fatalf("fixture does not load: %v", err)
	}
	res := diagtest.Failures(t, Labels{}.CheckIdentifiers(s))
	var got []string
	for issue := range res.Issues() {
		got = append(got, issue.Message())
	}
	if len(got) != 2 || !strings.Contains(res.String(), `schema "geo_"`) || !strings.Contains(res.String(), `schema "main_"`) {
		t.Fatalf("CheckIdentifiers over schema main_ importing schema geo_ = %q, want one refusal for each", got)
	}
}

// Each kind of stored name is judged at the bound and one past it, and a key two types declare is reported
// once.
func TestLabels_CheckIdentifiersBoundsEveryStoredName(t *testing.T) {
	t.Parallel()
	long := func(n int) string { return "x" + strings.Repeat("a", n-1) }
	rel := func(n int) string { return strings.Repeat("R", n) }
	label := MaxIdentifier - len("s__")
	for _, c := range []struct {
		name, src string
		want      []string
	}{
		{"every name at the bound", "schema \"s\"\n\ntype T" + long(label-1) + " {\n\t" + long(MaxIdentifier) + " String primary\n\t--> " + rel(MaxIdentifier) + " (one) T" + long(label-1) + "\n}\n", nil},
		{"a label past it", "schema \"s\"\n\ntype T" + long(label) + " {\n\tid String primary\n}\n", []string{"label"}},
		{"a relationship type past it", "schema \"s\"\n\ntype T {\n\tid String primary\n\t--> " + rel(MaxIdentifier+1) + " (one) T\n}\n", []string{"relationship type"}},
		{"a property key past it, on two types", "schema \"s\"\n\ntype T {\n\t" + long(MaxIdentifier+1) + " String primary\n}\n\ntype U {\n\t" + long(MaxIdentifier+1) + " String primary\n}\n", []string{"property key"}},
		{"an edge property key past it", "schema \"s\"\n\ntype T {\n\tid String primary\n\t--> R (one) T {\n\t\t" + long(MaxIdentifier+1) + " String\n\t}\n}\n", []string{"property key"}},
	} {
		s := loadInline(t, c.src)
		err := Labels{}.CheckIdentifiers(s)
		if c.want == nil {
			if err != nil {
				t.Errorf("%s: CheckIdentifiers = %v, want nil", c.name, err)
			}
			continue
		}
		var got []string
		for issue := range diagtest.Failures(t, err).Issues() {
			if issue.Code() != InvalidIdentifier || !strings.Contains(issue.Message(), "Neo4j stores at most 16383 characters") || issue.Span().IsZero() {
				t.Errorf("%s: issue %s %q at %v", c.name, issue.Code(), issue.Message(), issue.Span())
			}
			for _, what := range []string{"label", "relationship type", "property key"} {
				if strings.HasPrefix(issue.Message(), "the "+what+" ") {
					got = append(got, what)
				}
			}
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: refused %q, want %q", c.name, got, c.want)
		}
	}
}
