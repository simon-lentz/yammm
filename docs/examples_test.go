package docs_test

import (
	"io/fs"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/doclint"
)

// TestDocumentedExamples holds the yammm examples of SPEC.md, README.md and the plugin's skills to the four
// example gates. The plugin's gates live here because claude-plugin/ ships as a Claude Code plugin and holds no Go source.
func TestDocumentedExamples(t *testing.T) {
	t.Parallel()
	plugin := []string{readmeFile}
	require.NoError(t, filepath.WalkDir("../claude-plugin/skills", func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(path, ".md") {
			plugin = append(plugin, path)
		}
		return err
	}))
	// A shrunken walk would gate one file and pass.
	require.GreaterOrEqual(t, len(plugin), 10, "the plugin skills tree contributes too few Markdown files: %v", plugin)

	for _, corpus := range []struct {
		name  string
		files []string
		// mayBeEmpty names the one gate that may check no block of the corpus.
		mayBeEmpty string
	}{
		// SPEC.md need not hold a WRONG example.
		{"SPEC.md", []string{"SPEC.md"}, "invalid"},
		// The plugin names its codes in WRONG examples, which the invalid gate judges.
		{"README.md and the plugin skills", plugin, "documented diagnostics"},
	} {
		t.Run(corpus.name, func(t *testing.T) {
			t.Parallel()
			blocks, err := doclint.ReadExamples(corpus.files...)
			require.NoError(t, err)
			require.NotEmpty(t, blocks)
			for _, gate := range []struct {
				name   string
				assert func(doclint.TB, []doclint.Example) int
			}{
				{"parses", doclint.AssertExamplesParse},
				// Loading is opt-in by the yammm-schema fence tag: most examples are fragments that only parse.
				{"loads", doclint.AssertExamplesLoad},
				{"invalid", doclint.AssertInvalidExamplesFail},
				{"documented diagnostics", doclint.AssertExamplesDrawTheirCodes},
			} {
				t.Run(gate.name, func(t *testing.T) {
					t.Parallel()
					checked := gate.assert(t, blocks)
					if gate.name != corpus.mayBeEmpty {
						assert.Positive(t, checked, "the gate checked no block")
					}
					t.Logf("checked %d blocks", checked)
				})
			}
		})
	}
}
