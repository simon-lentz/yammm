package doclint_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/doclint"
)

// The block names a code no load draws, so [doclint.AssertExamplesDrawTheirCodes] reports every code the load
// of its content draws.
func TestAssertExamplesDrawTheirCodes_GivesEachImportAnEmptySchemaOfItsOwn(t *testing.T) {
	t.Parallel()
	const (
		header = "schema \"Test\"\n"
		use    = "type T {\n  id UUID primary\n}\n"
	)
	tests := []struct {
		name    string
		content string
		want    string
	}{
		{"a stand-in is named for its file", header + "import \"./users.yammm\" as u\n" + use, ""},
		{"a file name that is no identifier", header + "import \"./my-types\" as m\n" + use, ""},
		{"two files of one name", header + "import \"./a/users\" as a\nimport \"./b/users\" as b\n" + use, ""},
		{"file names that start with a digit", header + "import \"./1x\" as a\nimport \"./2y\" as b\n" + use, ""},
		{"a file named for the entry's schema", header + "import \"./Test\" as t\n" + use, ""},
		{"a file named as a stand-in is", "schema \"S\"\nimport \"./imported2\" as a\nimport \"./9lib\" as b\n" + use, ""},
		{"a file named for another entry schema", "schema \"S\"\nimport \"./S\" as s\n" + use, ""},
		{"a drive path", header + "import \"C:/shared/types\" as t\n" + use, "E_IMPORT_RESOLVE"},
		{"a backslash path", header + "import \"./shared\\\\types\" as t\n" + use, "E_IMPORT_RESOLVE"},
		{"a path the parser refuses", header + "import \"./a\\xZZ\" as a\n" + use, "E_SYNTAX"},
		{"an empty path", header + "import \"\" as a\n" + use, "E_IMPORT_RESOLVE"},
		{"an absolute path", header + "import \"/abs/users\" as u\n" + use, "E_PATH_ESCAPE"},
		{
			"one file imported twice",
			header + "import \"./users\" as u\nimport \"./users\" as v\nimport \"./imported2\" as w\n" + use,
			"E_DUPLICATE_IMPORT",
		},
		// NFC and NFD spell one key, so the block draws the loader's own answer.
		{
			"two spellings of one file",
			"schema \"S\"\nimport \"./caf\u00e9\" as a\nimport \"./cafe\u0301\" as b\n" + use,
			"E_DUPLICATE_IMPORT",
		},
		{"an unqualified reference into the import", "import \"./users\" as users\n--> CREATED_BY (one) User\n", "E_UNKNOWN_TYPE"},
		{"a qualified reference into the import", "import \"./users\" as users\n--> CREATED_BY (one) users.User\n", "E_UNKNOWN_TYPE"},
		{"an import the block does not use", "import \"./users\" as users\nname String required\n", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var r recorder
			b := block(doclint.TagSnippet, "// E_NOT_A_CODE\n"+tc.content)
			require.Equal(t, 1, doclint.AssertExamplesDrawTheirCodes(&r, []doclint.Example{b}))
			require.Len(t, r.msgs, 1)
			_, codes, ok := strings.Cut(r.msgs[0], "the loader reported [")
			require.True(t, ok, r.msgs[0])
			assert.Equal(t, tc.want, strings.TrimSuffix(codes, "]"))
		})
	}
}
