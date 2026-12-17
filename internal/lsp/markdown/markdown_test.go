package markdown_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/lsp/docstate"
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
			got := markdown.ExtractCodeBlocks(tt.input)
			sameID := cmp.Comparer(func(a, b location.SourceID) bool { return a == b })
			if diff := cmp.Diff(tt.want, got, cmpopts.EquateEmpty(), sameID); diff != "" {
				t.Errorf("ExtractCodeBlocks(%q) (-want +got):\n%s", tt.input, diff)
			}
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
		if local != tt.local || ok != tt.ok {
			t.Errorf("ToBlock(%d, %d) = %d, %v, want %d, %v", tt.line, tt.doc, local, ok, tt.local, tt.ok)
		}
		if got := b.ToDocument(tt.line, tt.local); tt.ok && got != tt.doc {
			t.Errorf("ToDocument(%d, %d) = %d, want %d", tt.line, tt.local, got, tt.doc)
		}
	}
	if got := b.ToDocument(1, 1); got != 0 {
		t.Errorf("ToDocument(1, 1) = %d, want the split tab's column 0", got)
	}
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
		if got := markdown.NeedsSchemaPrefix(tt.content); got != tt.want {
			t.Errorf("%s: NeedsSchemaPrefix(%q) = %v, want %v", tt.name, tt.content, got, tt.want)
		}
	}
}

func TestVirtualSourceID_IsSyntheticAndOnePerIndex(t *testing.T) {
	t.Parallel()
	seen := map[location.SourceID]int{}
	for i := range 3 {
		id, key := markdown.VirtualSourceID(i)
		if id.IsFilePath() || id.String() != markdown.SyntheticRoot+"/"+key {
			t.Errorf("block %d: identity %q from the key %q, want a synthetic identity under %s", i, id, key, markdown.SyntheticRoot)
		}
		if again, _ := markdown.VirtualSourceID(i); again != id {
			t.Errorf("block %d: two identities %q and %q", i, id, again)
		}
		if j, dup := seen[id]; dup {
			t.Errorf("blocks %d and %d share the identity %q", j, i, id)
		}
		seen[id] = i
	}
}

func TestExtractCodeBlocks_Fixtures(t *testing.T) {
	t.Parallel()
	for file, want := range map[string][]string{
		"simple.md":    {"schema \"test_simple\""},
		"multiple.md":  {"schema \"block_one\"", "schema \"block_two\""},
		"empty.md":     {"schema \"valid\""},
		"malformed.md": {"schema \"unclosed\""},
		"nested.md":    {"schema \"nested\""},
		"indented.md":  {"schema \"one_space\"", "schema \"three_space\"", "schema \"valid_indent\""},
	} {
		data, err := os.ReadFile(filepath.Join("..", "testdata", "lsp", "markdown", file))
		require.NoError(t, err)
		blocks := markdown.ExtractCodeBlocks(docstate.NormalizeLineEndings(string(data)))
		require.Len(t, blocks, len(want), file)
		for i, w := range want {
			assert.True(t, strings.HasPrefix(blocks[i].Content, w), "%s block %d: %q", file, i, blocks[i].Content)
		}
	}
}

func BenchmarkExtractCodeBlocks_ManyBlocks(b *testing.B) {
	var sb strings.Builder
	for i := range 50 {
		fmt.Fprintf(&sb, "# Block %d\n\n```yammm\nschema \"block_%d\"\n\ntype Type%d {\n\tid String primary\n}\n```\n\n", i, i, i)
	}
	content := sb.String()
	b.ResetTimer()
	for b.Loop() {
		_ = markdown.ExtractCodeBlocks(content)
	}
}
