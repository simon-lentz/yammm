package completion_test

import (
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/internal/lsp/analysis"
	"github.com/simon-lentz/yammm/internal/lsp/completion"
	"github.com/simon-lentz/yammm/internal/lsp/docstate"
	"github.com/simon-lentz/yammm/internal/lsp/protocol"
	"github.com/simon-lentz/yammm/internal/lsp/testutil"
	"github.com/simon-lentz/yammm/internal/yammmtest"
)

// complete asks for the completions at marked's ‸. Its text can be newer than the one snapshot read.
func complete(t *testing.T, snapshot *analysis.Snapshot, marked string) []protocol.CompletionItem {
	t.Helper()
	text, offset := cut(t, marked)
	head := text[:offset]
	char := len(utf16.Encode([]rune(head[strings.LastIndexByte(head, '\n')+1:])))
	return completion.Complete(snapshot, &docstate.Snapshot{Text: text}, strings.Count(head, "\n"), char, slog.New(slog.DiscardHandler))
}

func labels(items []protocol.CompletionItem) []string {
	var out []string
	for _, item := range items {
		out = append(out, item.Label)
	}
	return out
}

// A golden holds the whole answer: labels, order, kinds, snippets and documentation.
func TestComplete_WhereNoDeclarationIsOffered(t *testing.T) {
	t.Parallel()
	snapshot, _ := testutil.AnalyzeText(t, "schema \"main\"\n")
	for golden, marked := range map[string]string{
		"top_level":                 "‸",
		"type_body":                 "type A {\n\t‸",
		"edge_body":                 "type A {\n\t--> TO A {\n\t\t‸",
		"property_type":             "type A {\n\tname ‸",
		"import_path":               "import ‸",
		"property_annotation":       "type A {\n\tname String @‸",
		"type_annotation":           "type A {\n\t@@‸",
		"property_vector_arguments": "type A {\n\tplace Vector[8] @vector(‸",
	} {
		yammmtest.GoldenJSON(t, golden, complete(t, snapshot, marked))
	}
	for name, marked := range map[string]string{
		"a comment":                          "// ‸",
		"a supertype with no type to extend": "type A extends ‸",
		"arguments that name a property":     "type A {\n\t@@index(‸",
		"arguments of no annotation":         "type A {\n\t@@vector(eu‸",
	} {
		assert.Empty(t, complete(t, snapshot, marked), name)
	}
}

func TestComplete_OffersTheTypesALoadAccepts(t *testing.T) {
	t.Parallel()
	snapshot, doc := testutil.AnalyzeFile(t, filepath.Join("testdata", "people.yammm"))
	require.False(t, snapshot.Schema.IsZero())
	for name, tt := range map[string]struct {
		edit string
		want []string
	}{
		"a new type's supertypes":                             {"type Car extends ‸", []string{"Employee", "Named", "Person", "p.Maker", "p.Thing"}},
		"a type's supertypes, with none below it":             {"type Person extends Named, ‸", []string{"Named", "p.Maker", "p.Thing"}},
		"a part type's supertypes":                            {"part type Rim extends ‸", []string{"Named", "Wheel", "p.Bolt", "p.Thing"}},
		"an abstract type's supertypes":                       {"abstract type Car extends ‸", []string{"Named", "p.Thing"}},
		"the supertypes of an abstract type the schema holds": {"abstract type Named extends ‸", []string{"p.Thing"}},
		"the supertypes of a type with no name":               {"type extends ‸", []string{"Employee", "Named", "Person", "p.Maker", "p.Thing"}},
		"an association's targets":                            {"type Car {\n\t--> OWNER (one) ‸", []string{"Employee", "Person", "p.Maker"}},
		"the targets with no multiplicity":                    {"type Car {\n\t--> OWNER ‸", []string{"Employee", "Person", "p.Maker"}},
		"a composition's targets":                             {"type Car {\n\t*-> WHEELS (many) ‸", []string{"Rim", "Wheel", "p.Bolt"}},
		"an association in a part type":                       {"part type Hub {\n\t--> MAKER ‸", nil},

		// What stands before a header changes nothing.
		"a part type after a comment":             {"/* d\n e */ part type Rim extends ‸", []string{"Named", "Wheel", "p.Bolt", "p.Thing"}},
		"an abstract type after a comment":        {"/* d */ abstract type Car extends ‸", []string{"Named", "p.Thing"}},
		"a type after another on its line":        {"part type Hub { size Integer } type Car {\n\t--> OWNER ‸", []string{"Employee", "Person", "p.Maker"}},
		"a part type with a property named type":  {"part type Hub {\n\ttype String\n\t--> MAKER ‸", nil},
		"a part type after a brace in a comment":  {"// {\npart type Hub {\n\t--> MAKER ‸", nil},
		"a cursor after a rune of two code units": {"/* 😀 */ part type Rim extends ‸, p.Bolt {", []string{"Named", "Wheel", "p.Bolt", "p.Thing"}},
	} {
		assert.Equal(t, tt.want, labels(complete(t, snapshot, doc.Text+"\n"+tt.edit)), name)
	}

	yammmtest.GoldenJSON(t, "supertypes", complete(t, snapshot, doc.Text+"\npart type Nut extends ‸"))
	offered := complete(t, snapshot, doc.Text+"\ntype Car {\n\tname ‸")
	yammmtest.GoldenJSON(t, "datatypes", offered[len(completion.BuiltinTypes):])

	// A line the text no longer has is its end.
	assert.Equal(t, complete(t, snapshot, "type A {\n\tname ‸"),
		completion.Complete(snapshot, &docstate.Snapshot{Text: "type A {\n\tname "}, 99, 0, slog.New(slog.DiscardHandler)))
}

// The declarations are those the parser read.
func TestComplete_AfterAFailedLoad(t *testing.T) {
	t.Parallel()
	const text = `schema "main"
import "./gone" as gone
type Word = String
type A {
	id Missing primary
}
abstract type Base {
}
`
	snapshot, _ := testutil.AnalyzeText(t, text)
	require.True(t, snapshot.Schema.IsZero())
	assert.Equal(t, []string{"A", "Base"}, labels(complete(t, snapshot, text+"type B extends ‸")))
	assert.Empty(t, complete(t, snapshot, text+"abstract type Base extends ‸"), "the type itself")
	assert.Equal(t, append(append([]string(nil), completion.BuiltinTypes...), "Word"), labels(complete(t, snapshot, text+"type B {\n\tname ‸")))
}

// A path the resolver refuses gives its document no identity, so it has no declarations to offer.
func TestComplete_InARefusedDocument(t *testing.T) {
	t.Parallel()
	refused := analysis.Document{URI: "file:///refused.yammm"}
	snapshot, err := analysis.NewAnalyzer(slog.New(slog.DiscardHandler)).SnapshotForResult(refused, nil, diagnostic.Result{})
	require.NoError(t, err)
	assert.Empty(t, complete(t, snapshot, "type A extends ‸"))
	assert.Equal(t, completion.BuiltinTypes, labels(complete(t, snapshot, "type A {\n\tname ‸")))
}
