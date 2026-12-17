package completion

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"

	"github.com/simon-lentz/yammm/internal/lsp/analysis"
	"github.com/simon-lentz/yammm/internal/lsp/protocol"
	"github.com/simon-lentz/yammm/internal/lsp/symbols"
)

// The goldens pin every static list: labels, kinds, snippet bodies, formats and documentation.
func TestCompletionLists_Golden(t *testing.T) {
	t.Parallel()

	yammmtest.GoldenJSON(t, "completions_top_level", TopLevelCompletions())
	yammmtest.GoldenJSON(t, "completions_type_body", TypeBodyCompletions())
	yammmtest.GoldenJSON(t, "completions_edge_body", EdgeBodyCompletions())
	yammmtest.GoldenJSON(t, "completions_property_type", PropertyTypeCompletions(nil, location.SourceID{}))
	yammmtest.GoldenJSON(t, "completions_import", ImportCompletions())
	yammmtest.GoldenJSON(t, "builtin_types", BuiltinTypes)
}

func TestTypeCompletions_NilSnapshot(t *testing.T) {
	t.Parallel()

	items := TypeCompletions(nil, location.SourceID{}, everyType)

	assert.NotNil(t, items, "expected non-nil slice")
	assert.Empty(t, items, "expected empty slice, got %d items", len(items))
}

func TestTypeCompletions_EmptySchema(t *testing.T) {
	t.Parallel()

	sch, _ := schema.LoadString(t.Context(), `schema "test"
`, "types.yammm")
	sourceID := sch.SourceID()

	snapshot := &analysis.Snapshot{
		Schema:          sch,
		SymbolsBySource: make(map[location.SourceID]*symbols.SymbolIndex),
	}

	items := TypeCompletions(snapshot, sourceID, everyType)

	assert.NotNil(t, items, "expected non-nil slice")
}

func TestTypeBodySnippets_NoCommasBeforeModifiers(t *testing.T) {
	// Modifiers are space-separated: "${N|, required|}" inserts " required", and "${N| , required|}" would
	// insert " , required".
	t.Parallel()

	completions := TypeBodyCompletions()

	invalidPatterns := []string{
		"| ,",
	}

	for _, item := range completions {
		if item.InsertText == nil {
			continue
		}
		insertText := *item.InsertText

		for _, pattern := range invalidPatterns {
			assert.NotContains(t, insertText, pattern,
				"snippet %q contains invalid pattern %q; this would produce a comma in output",
				item.Label, pattern)
		}
	}

	for _, item := range completions {
		if item.InsertText == nil {
			continue
		}
		insertText := *item.InsertText

		if strings.Contains(insertText, "required") {
			assert.False(t, strings.Contains(insertText, "| , required") || strings.Contains(insertText, "|required"),
				"snippet %q has incorrect modifier choice format", item.Label)
		}
	}
}

func TestTypeBodySnippets_ModifierChoicesValid(t *testing.T) {
	// The empty first choice allows no modifier.
	t.Parallel()

	completions := TypeBodyCompletions()

	for _, item := range completions {
		if item.InsertText == nil {
			continue
		}
		insertText := *item.InsertText

		if strings.Contains(insertText, "required") || strings.Contains(insertText, "primary") {
			assert.False(t, strings.Contains(insertText, "|required") || strings.Contains(insertText, "|primary"),
				"snippet %q has malformed modifier choice; expected '|, modifier' pattern for optional modifiers",
				item.Label)
		}
	}
}

func TestTopLevelSnippets_ValidStructure(t *testing.T) {
	t.Parallel()

	completions := TopLevelCompletions()

	for _, item := range completions {
		if item.Kind != nil && *item.Kind == protocol.CompletionItemKindSnippet {
			assert.True(t, item.InsertText != nil && *item.InsertText != "",
				"snippet %q has empty InsertText", item.Label)
		}
	}
}

func TestImportSnippets_ValidStructure(t *testing.T) {
	t.Parallel()

	completions := ImportCompletions()

	for _, item := range completions {
		if item.Label == "import" && item.InsertText != nil {
			insertText := *item.InsertText

			assert.True(t, strings.Contains(insertText, "${1:") && strings.Contains(insertText, "${2:"),
				"import snippet should have ${1:} and ${2:} placeholders; got %q", insertText)

			assert.Contains(t, insertText, "import",
				"import snippet should contain 'import'; got %q", insertText)
		}
	}
}
