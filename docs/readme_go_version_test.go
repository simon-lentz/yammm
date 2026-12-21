package docs_test

import (
	"os"
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/mod/modfile"
)

const readmeFile = "../README.md"

// TestReadme_StatesGoModsGoDirective holds the README's sentence and badge to go.mod's go directive. Each
// form must occur exactly once, so a rewritten sentence fails here and does not pass unread.
func TestReadme_StatesGoModsGoDirective(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile("../go.mod")
	require.NoError(t, err)
	mod, err := modfile.ParseLax("go.mod", data, nil)
	require.NoError(t, err)
	require.NotNil(t, mod.Go, "go.mod names no go directive")
	readme, err := os.ReadFile(readmeFile)
	require.NoError(t, err)
	for form, re := range map[string]*regexp.Regexp{
		"requirement sentence": regexp.MustCompile(`Requires Go (\S+) or later\.`),
		"Go version badge":     regexp.MustCompile(`img\.shields\.io/badge/go-([0-9.]+)\+-`),
	} {
		matches := re.FindAllSubmatch(readme, -1)
		if assert.Len(t, matches, 1, form) {
			assert.Equal(t, mod.Go.Version, string(matches[0][1]), form)
		}
	}
}
