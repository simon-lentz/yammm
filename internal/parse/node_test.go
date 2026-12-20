package parse_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/internal/parse"
)

func TestMultiplicity(t *testing.T) {
	t.Parallel()
	assert.Equal(t, "one", parse.Multiplicity(false, false))
	assert.Equal(t, "one:many", parse.Multiplicity(false, true))
	assert.Equal(t, "many", parse.Multiplicity(true, true))
	assert.Equal(t, "_", parse.Multiplicity(true, false))
}

// A leading "n" makes a name that starts with no letter an identifier.
func TestDerivedAlias(t *testing.T) {
	t.Parallel()
	for path, want := range map[string]string{
		"parts.yammm":            "parts",
		"./parts.yammm":          "parts",
		"a/b/c/parts.yammm":      "parts",
		"./parts":                "parts",
		"parts/":                 "n",
		"parts///":               "n",
		"my-complex-parts.yammm": "my_complex_parts",
		"my.parts.yammm":         "my_parts",
		"my_parts.yammm":         "my_parts",
		"2parts.yammm":           "n2parts",
		"parts2.yammm":           "parts2",
		".yammm":                 "n",
		"@#$.yammm":              "n___",
		"MyParts.yammm":          "MyParts",
	} {
		assert.Equal(t, want, parse.DerivedAlias(path), path)
	}
}

func TestImport_DeclaredAlias(t *testing.T) {
	t.Parallel()
	for decl, want := range map[string]string{
		`"./parts" as p`: "p",
		`"./parts"`:      "parts",
		// The path has no value, or its text is refused.
		`"./a?" as p`: "p",
		`"\xZZ" as p`: "p",
		`"\xZZ"`:      "",
		`"./a?"`:      "",
		`"./"`:        "",
		// The written alias is refused, so the derived one is not declared.
		`"./parts" as type`: "",
		`"./type" as 3b`:    "",
		// The derived alias is reserved.
		`"./type"`:         "",
		`"./String.yammm"`: "",
	} {
		file, _ := parseString("schema \"s\"\nimport " + decl + "\n")
		alias, declared := file.Imports[0].DeclaredAlias()
		assert.Equal(t, want, alias, decl)
		assert.Equal(t, want != "", declared, decl)
	}
}
