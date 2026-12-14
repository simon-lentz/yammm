package doclint_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// storedModuleFile is the stored name of a fixture's go.mod. A module zip leaves out every directory that
// holds a go.mod, so the fixture would be missing from the module cache.
const storedModuleFile = "go.mod.fixture"

// materialize copies testdata/name to a temporary directory, restores each go.mod, and returns the copy's
// root. The copy holds no repository, so a gate reads its files on disk.
func materialize(t *testing.T, name string) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), name)
	if err := os.CopyFS(root, os.DirFS(filepath.Join("testdata", name))); err != nil {
		t.Fatalf("copying fixture %s: %v", name, err)
	}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() != storedModuleFile {
			return err
		}
		return os.Rename(p, filepath.Join(filepath.Dir(p), "go.mod"))
	})
	if err != nil {
		t.Fatalf("restoring fixture %s's module files: %v", name, err)
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("fixture %s stores no %s at its root, so the gate has no module to read: %v", name, storedModuleFile, err)
	}
	return root
}
