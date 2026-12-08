package schema_test

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/schema"
)

// An import with no "as" clause whose path derives a reserved word draws
// E_INVALID_ALIAS. It is still a declaration of its path, as an import whose
// written alias is refused is: the file is loaded and judged, but the import
// declares no alias.
func TestLoad_AnImportWhoseDerivedAliasIsReservedIsJudgedByItsPath(t *testing.T) {
	t.Parallel()
	const thing = "schema \"t\"\n\ntype Thing {\n\tid String primary\n}\n"
	tests := map[string]struct {
		imports string
		want    []string
	}{
		"the file alone": {
			imports: "import \"./type\"\n",
			want:    []string{"E_INVALID_ALIAS"},
		},
		"the file imported again": {
			imports: "import \"./type\"\nimport \"./type\" as t\n",
			want:    []string{"E_DUPLICATE_IMPORT", "E_INVALID_ALIAS"},
		},
		"a file that does not exist": {
			imports: "import \"./schema\"\n",
			want:    []string{"E_IMPORT_RESOLVE", "E_INVALID_ALIAS"},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			main := "schema \"main\"\n" + tt.imports + "\ntype T {\n\tid String primary\n}\n"
			dir := writeFiles(t, map[string]string{"type.yammm": thing, "main.yammm": main, "yammm.mod": ""})
			got := loadCodes(t, func(warn func(diag.Issue)) (schema.Schema, error) {
				return schema.Load(t.Context(), filepath.Join(dir, "main.yammm"), schema.WithWarnings(warn))
			})
			if !slices.Equal(got, tt.want) {
				t.Errorf("codes %v, want %v", got, tt.want)
			}
		})
	}
}

func TestLoadString_AnImportWhoseDerivedAliasIsReservedIsCounted(t *testing.T) {
	t.Parallel()
	res := loadStringErr(t, "schema \"main\"\nimport \"type.yammm\"\n")
	wantCounts(t, res, map[diag.Code]int{diag.E_INVALID_ALIAS: 1, diag.E_IMPORT_NOT_ALLOWED: 1})
}
