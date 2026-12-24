package schematest_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/module"
	"github.com/simon-lentz/yammm/internal/schematest"
)

func TestRequireNoModuleRoot_FailsTheTestUnderAMarker(t *testing.T) {
	dir := t.TempDir()
	below := filepath.Join(dir, "a", "b")
	require.NoError(t, os.MkdirAll(below, 0o750))
	t.Chdir(below)
	schematest.RequireNoModuleRoot(t)

	for text, want := range map[string]string{
		"":             "a module-root marker in ",
		"module foo\n": "a malformed module-root marker sits above this test's package directory",
	} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, module.Marker), []byte(text), 0o600))
		got := fatalOf(t, func(tb *recordingTB) { schematest.RequireNoModuleRoot(tb) })
		assert.Contains(t, got.message, want)
	}
}
