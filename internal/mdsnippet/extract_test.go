package mdsnippet_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/mdsnippet"
	"github.com/simon-lentz/yammm/internal/yammmtest"
)

func TestExtract(t *testing.T) {
	t.Parallel()
	const typeA = "type A { id UUID primary }\n"
	tests := []struct {
		name   string
		source string
		want   []mdsnippet.Block
	}{
		{
			name: "collects the yammm tags and ignores others",
			source: strings.Join([]string{
				"# Doc",
				"```yammm",
				"type A { id UUID primary }",
				"```",
				"```go",
				"func main() {}",
				"```",
				"```text",
				"--> NAME (multiplicity) Target",
				"```",
				"```yammm-invalid",
				"id UUID primary required",
				"```",
				"```yammm-snippet",
				"name String",
				"```",
				"```yammm-schema",
				"type A { id UUID primary }",
				"```",
			}, "\n"),
			want: []mdsnippet.Block{
				{Tag: mdsnippet.TagYammm, Content: typeA, File: "test.md", Line: 2},
				{Tag: mdsnippet.TagInvalid, Content: "id UUID primary required\n", File: "test.md", Line: 11},
				{Tag: mdsnippet.TagSnippet, Content: "name String\n", File: "test.md", Line: 14},
				{Tag: mdsnippet.TagSchema, Content: typeA, File: "test.md", Line: 17},
			},
		},
		{
			// CommonMark ends an unclosed fence with the document.
			name:   "an unclosed fence runs to the end",
			source: "```yammm\n" + typeA,
			want:   []mdsnippet.Block{{Tag: mdsnippet.TagYammm, Content: typeA, File: "test.md", Line: 1}},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			yammmtest.Diff(t, tc.want, mdsnippet.Extract("test.md", tc.source))
		})
	}
}

func TestExtractFiles_ReadsEveryPathInOrder(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	first, second := filepath.Join(dir, "b.md"), filepath.Join(dir, "a.md")
	require.NoError(t, os.WriteFile(first, []byte("```yammm\nx String\n```\n```yammm-schema\ny String\n```\n"), 0o600))
	require.NoError(t, os.WriteFile(second, []byte("prose\n```yammm-snippet\nz String\n```\n"), 0o600))

	got, err := mdsnippet.ExtractFiles(first, second)
	require.NoError(t, err)
	want := []mdsnippet.Block{
		{Tag: mdsnippet.TagYammm, Content: "x String\n", File: first, Line: 1},
		{Tag: mdsnippet.TagSchema, Content: "y String\n", File: first, Line: 4},
		{Tag: mdsnippet.TagSnippet, Content: "z String\n", File: second, Line: 2},
	}
	yammmtest.Diff(t, want, got)

	got, err = mdsnippet.ExtractFiles(first, filepath.Join(dir, "missing.md"))
	require.ErrorIs(t, err, fs.ErrNotExist)
	assert.Nil(t, got)
}

func TestBlock_DiagnosticCode(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		content string
		want    string
		wantOK  bool
	}{
		{"named in a line comment", "// WRONG: E_SYNTAX\nid UUID primary required\n", "E_SYNTAX", true},
		{"warning code", "// drops it: W_ANNOTATION_SHADOWED\nx String\n", "W_ANNOTATION_SHADOWED", true},
		{"no comment", "id UUID primary\n", "", false},
		// A property whose name starts with E_ is no expectation.
		{"property named like a code", "E_NOT_A_CODE String required\n", "", false},
		{"named in a block comment", "/* E_UNKNOWN_TYPE */\nx Missing\n", "E_UNKNOWN_TYPE", true},
		{"a line comment's text inside a string", "x String = \"// E_NOT_A_CODE\"\n", "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, ok := block(mdsnippet.TagSnippet, tc.content).DiagnosticCode()
			assert.Equal(t, tc.want, got)
			assert.Equal(t, tc.wantOK, ok)
		})
	}
}
