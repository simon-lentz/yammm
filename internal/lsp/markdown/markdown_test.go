package markdown_test

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/internal/lsp/markdown"
	"github.com/simon-lentz/yammm/location"
)

// block is a code block as ExtractCodeBlocks returns it, each line at the column the test gives.
func block(content string, start, end int, columns ...markdown.Column) markdown.CodeBlock {
	if columns == nil {
		columns = make([]markdown.Column, strings.Count(content, "\n")+1)
	}
	return markdown.CodeBlock{Content: content, StartLine: start, EndLine: end, Columns: columns}
}

func TestExtractCodeBlocks(t *testing.T) {
	t.Parallel()
	schema := "schema \"s\""
	for _, tt := range []struct {
		name, input string
		want        []markdown.CodeBlock
	}{
		{"a backtick fence", "# H\n\n```yammm\n" + schema + "\n```\n", []markdown.CodeBlock{block(schema, 3, 4)}},
		{"a tilde fence", "~~~yammm\n" + schema + "\n~~~\n", []markdown.CodeBlock{block(schema, 1, 2)}},
		{"two blocks", "```yammm\na\n```\n\n~~~yammm\nb\n~~~\n", []markdown.CodeBlock{block("a", 1, 2), block("b", 5, 6)}},
		{"another language", "```go\nfunc main() {}\n```\n", nil},
		{"no info string", "```\n" + schema + "\n```\n", nil},
		{"a prefix of the language", "```yam\n" + schema + "\n```\n", nil},
		{"the language in any case", "```yAmMm\na\n```\n", []markdown.CodeBlock{block("a", 1, 2)}},
		{"words after the language", "```yammm title=x\na\n```\n", []markdown.CodeBlock{block("a", 1, 2)}},
		{"blanks around the info string", "```  yammm  \na\n```\n", []markdown.CodeBlock{block("a", 1, 2)}},
		{"a longer closing fence", "```yammm\na\n`````\n", []markdown.CodeBlock{block("a", 1, 2)}},
		{"blanks after the closing fence", "```yammm\na\n```   \n", []markdown.CodeBlock{block("a", 1, 2)}},
		{"a shorter fence is content", "`````yammm\n// ```\na\n`````\n", []markdown.CodeBlock{block("// ```\na", 1, 3)}},
		{"an unclosed fence ends with the document", "```yammm\na\n~~~\n", []markdown.CodeBlock{block("a\n~~~", 1, 3)}},
		{"text after a closing fence makes it content", "```yammm\na\n``` x\n", []markdown.CodeBlock{block("a\n``` x", 1, 3)}},
		{"a fence indented three spaces", "   ```yammm\n   a\n   ```\n", []markdown.CodeBlock{block("a", 1, 2, markdown.Column{Start: 3})}},
		{"a closing fence indented four spaces is content", "```yammm\na\n    ```\n", []markdown.CodeBlock{block("a\n    ```", 1, 3)}},
		{"an indented code block", "    ```yammm\n    a\n", nil},
		{"a yammm fence inside another fence", "````markdown\n```yammm\nbad\n```\n````\n", nil},
		{"a fence and its lines indented by different widths", " ```yammm\na\n  b\n ```\n", []markdown.CodeBlock{block("a\n b", 1, 3, markdown.Column{}, markdown.Column{Start: 1})}},
		{"a tab in a list item", "- ```yammm\n\ta\n  ```\n", []markdown.CodeBlock{block("  a", 1, 2, markdown.Column{Start: 1, Pad: 2})}},
		{"in a blockquote", "> ```yammm\n> a\n> ```\n", []markdown.CodeBlock{block("a", 1, 2, markdown.Column{Start: 2})}},
		{"in a list item", "1. x\n\n   ```yammm\n   a\n   ```\n", []markdown.CodeBlock{block("a", 3, 4, markdown.Column{Start: 3})}},
		{"an empty block", "```yammm\n```\n", nil},
		{"a block of blanks", "```yammm\n   \n\n```\n", nil},
		{"a block of a comment", "```yammm\n// a\n```\n", []markdown.CodeBlock{block("// a", 1, 2)}},
		{"no newline at the end", "```yammm\na\n```", []markdown.CodeBlock{block("a", 1, 2)}},
		{"empty input", "", nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			sameID := cmp.Comparer(func(a, b location.SourceID) bool { return a == b })
			assert.Empty(t, cmp.Diff(tt.want, markdown.ExtractCodeBlocks(tt.input), cmpopts.EquateEmpty(), sameID))
		})
	}
}

// A column inside a container's markers is the line's first, and a split tab's spaces are the tab's.
func TestCodeBlock_ToBlockAndToDocument(t *testing.T) {
	t.Parallel()
	b := markdown.CodeBlock{Columns: []markdown.Column{{Start: 2}, {Start: 1, Pad: 2}}}
	for _, tt := range []struct {
		line, doc, local int
		ok               bool
	}{
		{0, 0, 0, false},
		{0, 1, 0, false},
		{0, 2, 0, true},
		{0, 5, 3, true},
		{1, 0, 0, true},
		{1, 1, 2, true},
		{1, 3, 4, true},
		{2, 7, 7, true},
	} {
		local, ok := b.ToBlock(tt.line, tt.doc)
		assert.Equal(t, tt.ok, ok, "line %d, column %d", tt.line, tt.doc)
		assert.Equal(t, tt.local, local, "line %d, column %d", tt.line, tt.doc)
		if tt.ok {
			assert.Equal(t, tt.doc, b.ToDocument(tt.line, tt.local), "line %d, block column %d", tt.line, tt.local)
		}
	}
	assert.Zero(t, b.ToDocument(1, 1), "the split tab's column")
}

func TestNeedsSchemaPrefix(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, content string
		want          bool
	}{
		{"a declaration", "schema \"s\"\n\ntype A {}", false},
		{"a declaration after comments", "// header\n/* doc */\nschema \"s\"", false},
		{"a declaration with no space before its name", "schema\"s\"", false},
		{"a type", "type A {\n\tid String primary\n}", true},
		{"a property named schema", "type A {\n\tschema String\n}", true},
		{"a declaration in a comment", "// schema \"s\"", true},
		{"blanks", "  \n", true},
	} {
		assert.Equal(t, tt.want, markdown.NeedsSchemaPrefix(tt.content), tt.name)
	}
}

func TestVirtualSourceID_IsSyntheticAndOnePerIndex(t *testing.T) {
	t.Parallel()
	for index, want := range []string{"block-0.yammm", "block-1.yammm"} {
		id, key := markdown.VirtualSourceID(index)
		assert.Equal(t, want, key)
		assert.Equal(t, markdown.SyntheticRoot+"/"+want, id.String())
		assert.False(t, id.IsFilePath())
	}
}
