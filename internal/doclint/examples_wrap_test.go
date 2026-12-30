package doclint_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/doclint"
	"github.com/simon-lentz/yammm/internal/parse"
	"github.com/simon-lentz/yammm/location"
)

func TestWrap_LeavesASchemaDeclarationUntouched(t *testing.T) {
	t.Parallel()
	for _, content := range []string{
		"",
		" \n\t\n",
		"schema \"Own\"\ntype A { id UUID primary }\n",
		"schema\n\"a\"\ntype A { id UUID primary }\n",
		"schema\"a\"\ntype A { id UUID primary }\n",
		"schema\t\"a\"\ntype A { id UUID primary }\n",
		"\ufeffschema \"a\"\ntype A { id UUID primary }\n",
		"// c\n/* d */ schema \"a\"\ntype A { id UUID primary }\n",
	} {
		b := block(doclint.TagSchema, content)
		assert.Equal(t, content, b.WrapForParsing())
		assert.Equal(t, content, b.WrapForLoading())
	}
}

func TestWrap_GivesOnlyASynthesizedShellAPrimaryKey(t *testing.T) {
	t.Parallel()
	member := block(doclint.TagSnippet, "name String required\n")
	// An injected key in the parse gate's output would be a line the author never wrote.
	assert.Equal(t, "schema \"Test\"\ntype W {\nname String required\n}\n", member.WrapForParsing())
	assert.Equal(t, "schema \"Test\"\ntype W {\nprobe_id UUID primary\nname String required\n}\n", member.WrapForLoading())

	const typeDoc = "type Doc {\n    content String required\n}\n"
	own := block(doclint.TagInvalid, typeDoc)
	assert.Equal(t, "schema \"Test\"\n"+typeDoc, own.WrapForParsing())
	assert.Equal(t, "schema \"Test\"\n"+typeDoc, own.WrapForLoading())
}

func TestWrap_JudgesABlockByItsFirstToken(t *testing.T) {
	t.Parallel()
	for _, content := range []string{
		"// lead\ntype\tA {\n\tid UUID primary\n}\n",
		"type\nA {\n\tid UUID primary\n}\n",
		"// only a comment\n",
	} {
		wrapped := block(doclint.TagSnippet, content).WrapForLoading()
		assert.Empty(t, doclint.ExampleParseErrors(wrapped), wrapped)
	}
}

func TestWrap_HoistsImportsAboveTheTypeShell(t *testing.T) {
	t.Parallel()
	// The import belongs at schema level and the relation inside a type.
	wrapped := block(doclint.TagSnippet, "import \"./products\" as products\n--> PRODUCT (one) products.Product\n").WrapForParsing()
	require.Empty(t, doclint.ExampleParseErrors(wrapped), wrapped)

	importAt := strings.Index(wrapped, "import ")
	typeAt := strings.Index(wrapped, "type W {")
	require.NotEqual(t, -1, importAt, wrapped)
	require.NotEqual(t, -1, typeAt, wrapped)
	assert.Less(t, importAt, typeAt, wrapped)
}

func TestWrap_HoistsEachImportDeclarationWhole(t *testing.T) {
	t.Parallel()
	const member = "--> PRODUCT (one) products.Product\n"
	for _, content := range []string{
		"import\t\"./products\" as products\n" + member,
		"import\n\"./products\" as products\n" + member,
		"import \"./products\"\nas products\n" + member,
		"import \"./products\" as\nproducts\n" + member,
		"// import \"./other\"\nimport \"./products\"\n" + member,
		"import \"./products\"\nimport String\n" + member,
		"\ufeffimport \"./products\"\n" + member,
	} {
		wrapped := block(doclint.TagSnippet, content).WrapForParsing()
		assert.Empty(t, doclint.ExampleParseErrors(wrapped), wrapped)
	}
}

// The hoist ends a declaration where the parser's recovery does, carries a block comment before it, and
// leaves an import after a type in place.
func TestWrap_ARefusedImportDrawsTheParsersDiagnostics(t *testing.T) {
	t.Parallel()
	// The hoist moves the content, so the positions are dropped.
	messages := func(source string) []string {
		var out []string
		for _, e := range doclint.ExampleParseErrors(source) {
			_, rest, _ := strings.Cut(e, " ")
			_, msg, _ := strings.Cut(rest, " ")
			out = append(out, msg)
		}
		return out
	}
	typeKinds := func(source string) []string {
		file, _ := parse.Parse([]byte(source), location.SourceID{})
		var out []string
		for _, typ := range file.Types {
			out = append(out, fmt.Sprintf("%s abstract=%t part=%t", typ.Name, typ.IsAbstract, typ.IsPart))
		}
		return out
	}
	const typeA = "type A {\n\tid String primary\n}\n"
	for _, content := range []string{
		"import \"./b\" as\n" + typeA,
		"import \"./b\" as type\n" + typeA,
		"import /* c */ \"./b\"\n" + typeA,
		"import \"./b\" as abstract\n" + typeA,
		"import \"./b\" as\nabstract " + typeA,
		"import \"./b\" as\npart " + typeA,
		"import \"./b\" as one\n" + typeA,
		"/* import \"./other\" */\nimport \"./b\"\n" + typeA,
		"/* doc */\nimport \"./b\"\n" + typeA,
		typeA + "import \"./b\"\n",
		"type A {\n\tid String primary\n}\nimport \"./b\"\ntype B {\n\tid String primary\n}\n",
	} {
		wrapped := block(doclint.TagSnippet, content).WrapForParsing()
		plain := "schema \"Test\"\n" + content
		want := messages(plain)
		assert.NotEmpty(t, want, "%q", content)
		assert.Equal(t, want, messages(wrapped), "%q", content)
		assert.Equal(t, typeKinds(plain), typeKinds(wrapped), "%q", content)
	}
}
