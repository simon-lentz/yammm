package hostpath

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/internal/yammmtest"
)

// lexicalTarget is the Windows kernel's rule, which only Windows reaches through Resolve; here it runs on
// every host.
func TestLexicalTarget_EvaluatesADotDotOnTheText(t *testing.T) {
	t.Parallel()
	base := yammmtest.HostAbs("/base")
	root := filepath.VolumeName(base) + string(filepath.Separator)
	for _, row := range []struct{ name, dir, target, want string }{
		{"a relative target with .. after a name", base, filepath.FromSlash("sub/../x"), filepath.Join(base, "x")},
		{"a relative target with .. after two names", base, filepath.FromSlash("sub/../alias/../x"), filepath.Join(base, "x")},
		{"a relative target that climbs out of the directory", filepath.Join(base, "real", "dir"), filepath.FromSlash("../x"), filepath.Join(base, "real", "x")},
		{"a relative target with no ..", filepath.Join(base, "dir"), "x", filepath.Join(base, "dir", "x")},
		{"a target of .", filepath.Join(base, "dir"), ".", filepath.Join(base, "dir")},
		{"an absolute target with ..", base, base + filepath.FromSlash("/sub/../x"), filepath.Join(base, "x")},
		{"a rooted target with ..", base, filepath.FromSlash("/r/../x"), filepath.Join(root, "x")},
	} {
		assert.Equal(t, row.want, lexicalTarget(row.dir, row.target), row.name)
	}
}
