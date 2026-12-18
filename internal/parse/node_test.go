package parse_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/parse"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
)

func TestMultiplicity(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		optional, many bool
		want           string
	}{
		{"required single", false, false, "one"},
		{"required many", false, true, "one:many"},
		{"optional many", true, true, "many"},
		{"optional single", true, false, "_"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := parse.Multiplicity(tt.optional, tt.many); got != tt.want {
				t.Errorf("Multiplicity(%v, %v) = %q, want %q", tt.optional, tt.many, got, tt.want)
			}
		})
	}
}

func TestDerivedAlias(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{name: "simple file", input: "parts.yammm", expected: "parts"},
		{name: "relative path", input: "./parts.yammm", expected: "parts"},
		{name: "nested path", input: "./schemas/parts.yammm", expected: "parts"},
		{name: "deep path", input: "a/b/c/parts.yammm", expected: "parts"},

		{name: "no extension", input: "parts", expected: "parts"},
		{name: "no extension relative", input: "./parts", expected: "parts"},

		{name: "trailing slash", input: "parts/", expected: "n"},
		{name: "multiple trailing slashes", input: "parts///", expected: "n"},

		{name: "hyphen to underscore", input: "my-parts.yammm", expected: "my_parts"},
		{name: "multiple hyphens", input: "my-complex-parts.yammm", expected: "my_complex_parts"},

		{name: "dot in name", input: "my.parts.yammm", expected: "my_parts"},

		// A leading "n" makes a name that starts with a digit a valid identifier.
		{name: "starts with digit", input: "2parts.yammm", expected: "n2parts"},
		{name: "digit in middle", input: "parts2.yammm", expected: "parts2"},

		{name: "empty after strip", input: ".yammm", expected: "n"},
		{name: "only special chars", input: "@#$.yammm", expected: "n___"},
		{name: "underscore preserved", input: "my_parts.yammm", expected: "my_parts"},

		{name: "uppercase", input: "Parts.yammm", expected: "Parts"},
		{name: "mixed case", input: "MyParts.yammm", expected: "MyParts"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := parse.DerivedAlias(tt.input)
			assert.Equal(t, tt.expected, result, "DerivedAlias(%q)", tt.input)
		})
	}
}

func TestImport_DeclaredAlias(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name, decl string
		alias      string
		declared   bool
	}{
		{"a written alias", `import "./parts" as p`, "p", true},
		{"a derived alias", `import "./parts"`, "parts", true},
		{"a written alias on a path refused on its text", `import "./a?" as p`, "p", true},
		{"a written alias on a path with no value", `import "\xZZ" as p`, "p", true},
		{"a refused as clause", `import "./parts" as type`, "", false},
		{"a refused as clause on a path whose derived alias is reserved", `import "./type" as 3b`, "", false},
		{"a path with no value", `import "\xZZ"`, "", false},
		{"a path refused on its text", `import "./a?"`, "", false},
		{"a path that names no file", `import "./"`, "", false},
		{"a reserved derived alias", `import "./type"`, "", false},
		{"a derived alias that is a built-in type name", `import "./String.yammm"`, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f, _ := parse.Parse([]byte("schema \"s\"\n"+tt.decl+"\n"), yammmtest.Must(location.NewSourceID("s.yammm")))
			require.Len(t, f.Imports, 1)
			alias, declared := f.Imports[0].DeclaredAlias()
			assert.Equal(t, tt.alias, alias)
			assert.Equal(t, tt.declared, declared)
		})
	}
}
