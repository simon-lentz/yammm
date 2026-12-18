package source

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSyntheticImportKey_RefusesAPathThatNamesNoFile(t *testing.T) {
	t.Parallel()
	for importer, paths := range map[string][]string{
		"m.yammm":     {"sub/b/", "sub/b//", "sub/b.yammm/", "./sub/b/", "/"},
		"sub/m.yammm": {"", "./", "../", ".", "..", "./a/..", "/", "//"},
	} {
		for _, importPath := range paths {
			key, err := SyntheticImportKey(importer, importPath)
			assert.Error(t, err, "SyntheticImportKey(%q, %q) = %q", importer, importPath, key)
		}
	}
}
