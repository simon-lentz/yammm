package schema_test

import (
	"maps"
	"path/filepath"
	"slices"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/schema"
)

func loadCodes(t *testing.T, load func(warn func(diag.Issue)) (schema.Schema, error)) []string {
	t.Helper()
	_, result := diagtest.Capture(t, load)
	var codes []string
	for iss := range result.Issues() {
		codes = append(codes, iss.Code().String())
	}
	slices.Sort(codes)
	return codes
}

// An import whose "as" clause does not parse is still a declaration of its
// path: the file is loaded and judged, and the import is counted, but it
// declares no alias, written or derived.
func TestLoad_AnImportWithARefusedAliasIsJudgedByItsPath(t *testing.T) {
	t.Parallel()
	const a = "schema \"a\"\n\ntype Thing {\n\tid String primary\n}\n"
	tests := map[string]struct {
		imports string
		target  string
		want    []string
	}{
		"the file imported again": {
			imports: "import \"./a\" as one\nimport \"./a\"\n",
			target:  "a.Thing",
			want:    []string{"E_DUPLICATE_IMPORT", "E_SYNTAX"},
		},
		"the file imported again under a refused alias": {
			imports: "import \"./a\" as x\nimport \"./a\" as one\n",
			target:  "x.Thing",
			want:    []string{"E_DUPLICATE_IMPORT", "E_SYNTAX"},
		},
		"a file that does not exist": {
			imports: "import \"./nope\" as one\n",
			target:  "T",
			want:    []string{"E_IMPORT_RESOLVE", "E_SYNTAX"},
		},
		"a reference through the alias the path would derive": {
			imports: "import \"./a\" as\n",
			target:  "a.Thing",
			want:    []string{"E_SYNTAX", "E_UNKNOWN_TYPE"},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			main := "schema \"main\"\n" + tt.imports + "\ntype T {\n\tid String primary\n\t--> HAS (one) " + tt.target + "\n}\n"
			dir := writeFiles(t, map[string]string{"a.yammm": a, "main.yammm": main, "yammm.mod": ""})
			got := loadCodes(t, func(warn func(diag.Issue)) (schema.Schema, error) {
				return schema.Load(t.Context(), filepath.Join(dir, "main.yammm"), schema.WithWarnings(warn))
			})
			if !slices.Equal(got, tt.want) {
				t.Errorf("codes %v, want %v", got, tt.want)
			}
		})
	}
}

func TestLoadString_AnImportWithARefusedAliasIsCounted(t *testing.T) {
	t.Parallel()
	source := "schema \"s\"\nimport \"./a\" as one\n\ntype T {\n\tid String primary\n}\n"
	got := loadCodes(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadString(t.Context(), source, "s.yammm", schema.WithWarnings(warn))
	})
	if want := []string{"E_IMPORT_NOT_ALLOWED", "E_SYNTAX"}; !slices.Equal(got, want) {
		t.Errorf("codes %v, want %v", got, want)
	}
}

// A duplicate of an import that declares no alias names the alias only of the
// declaration that has one, in its details and in its related note.
func TestLoad_ADuplicateNamesTheAliasOnlyOfADeclarationThatHasOne(t *testing.T) {
	t.Parallel()
	const a = "schema \"a\"\n\ntype Thing {\n\tid String primary\n}\n"
	tests := map[string]struct {
		imports string
		details map[string]string
		related string
	}{
		"the first declaration has none": {
			imports: "import \"./a\" as one\nimport \"./a\"\n",
			details: map[string]string{diag.DetailKeyDuplicateAlias: "a"},
			related: "first imported here",
		},
		"the duplicate has none": {
			imports: "import \"./a\" as x\nimport \"./a\" as one\n",
			details: map[string]string{diag.DetailKeyFirstAlias: "x"},
			related: "first imported here as \"x\"",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			main := "schema \"main\"\n" + tt.imports + "\ntype T {\n\tid String primary\n}\n"
			dir := writeFiles(t, map[string]string{"a.yammm": a, "main.yammm": main, "yammm.mod": ""})
			_, result := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
				return schema.Load(t.Context(), filepath.Join(dir, "main.yammm"), schema.WithWarnings(warn))
			})
			var dup diag.Issue
			for iss := range result.Issues() {
				if iss.Code() == diag.E_DUPLICATE_IMPORT {
					dup = iss
				}
			}
			if dup.Code() != diag.E_DUPLICATE_IMPORT {
				t.Fatalf("no E_DUPLICATE_IMPORT")
			}
			got := map[string]string{}
			for _, d := range dup.Details() {
				if d.Key == diag.DetailKeyFirstAlias || d.Key == diag.DetailKeyDuplicateAlias {
					got[d.Key] = d.Value
				}
			}
			if !maps.Equal(got, tt.details) {
				t.Errorf("alias details %v, want %v", got, tt.details)
			}
			if rel := dup.Related(); len(rel) != 1 || rel[0].Message != tt.related {
				t.Errorf("related %v, want one note %q", rel, tt.related)
			}
		})
	}
}
