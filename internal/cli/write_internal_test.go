package cli

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/graph/snapshot"
	"github.com/simon-lentz/yammm/internal/hostpath"
)

// A scan reports any name that ends in .ys, so the suffix alone hides the staging file.
func TestStagingName_IsInvisibleToADirectoryScan(t *testing.T) {
	t.Parallel()
	scanned := func(dir string) []string {
		var names []string
		for entry, err := range snapshot.ScanDir(t.Context(), dir) {
			require.NoError(t, err)
			names = append(names, filepath.Base(entry.Path))
		}
		return names
	}
	dir := t.TempDir()
	stage, err := hostpath.Stage(filepath.Join(dir, "out.ys"), NewFileMode, stagingName)
	require.NoError(t, err)
	defer stage.Discard()
	require.NoError(t, stage.File.Close())
	assert.Equal(t, snapshot.TmpSuffix, filepath.Ext(stage.File.Name()))
	assert.Empty(t, scanned(dir))

	const visible = ".yammm-save-999999.ys"
	require.NoError(t, os.WriteFile(filepath.Join(dir, visible), []byte("{}"), 0o600))
	assert.Equal(t, []string{visible}, scanned(dir))
}

// A directory that takes the target's place after the target is judged refuses the rename on every host.
func TestReplace_ARefusedRenameLeavesNoStagingFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "target")
	target, err := resolveWriteTarget(path)
	require.NoError(t, err)
	require.NoError(t, os.Mkdir(path, 0o750))

	err = replace(target, []byte("payload\n"))

	require.ErrorContains(t, err, "rename into place: ")
	assert.NotContains(t, err.Error(), dir)
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "target", entries[0].Name())
}

// The staging file has the target's mode before any byte is written.
func TestReplace_StagesAtTheModeTheWriteEndsWith(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Windows keeps no Unix permission bits")
	}
	target, err := resolveWriteTarget(filepath.Join(t.TempDir(), "out.ys"))
	require.NoError(t, err)
	stage, err := target.walk.Stage(target.mode, stagingName)
	require.NoError(t, err)
	defer stage.Discard()
	info, err := stage.File.Stat()
	require.NoError(t, err)
	assert.Zero(t, info.Mode().Perm()&^NewFileMode, "the staging file has mode %v", info.Mode().Perm())
}
