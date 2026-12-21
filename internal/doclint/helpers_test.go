package doclint_test

import (
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// recorder is a [doclint.TB] that keeps each failure, so a test reads what a gate reports.
type recorder struct{ msgs []string }

func (r *recorder) Helper() {}

func (r *recorder) Errorf(format string, args ...any) {
	r.msgs = append(r.msgs, fmt.Sprintf(format, args...))
}

// storedModuleFile is the stored name of a fixture's go.mod. A module zip leaves out every directory that
// holds a go.mod, so the fixture would be missing from the module cache.
const storedModuleFile = "go.mod.fixture"

// materialize copies testdata/name to a temporary directory, restores each go.mod, and returns the copy's
// root. The copy holds no repository, so a gate reads its files on disk.
func materialize(t *testing.T, name string) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), name)
	require.NoError(t, os.CopyFS(root, os.DirFS(filepath.Join("testdata", name))))
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() != storedModuleFile {
			return err
		}
		return os.Rename(p, filepath.Join(filepath.Dir(p), "go.mod"))
	})
	require.NoError(t, err)
	require.FileExists(t, filepath.Join(root, "go.mod"))
	return root
}

// writeModule writes files, by slash-separated path under a new root, beside a go.mod for module m that
// files may replace, and returns the root.
func writeModule(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	all := map[string]string{"go.mod": "module m\n\ngo 1.27\n"}
	maps.Copy(all, files)
	for name, text := range all {
		p := filepath.Join(root, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o750))
		require.NoError(t, os.WriteFile(p, []byte(text), 0o600))
	}
	return root
}

// relativeReports returns msgs with each path under root made relative, with forward slashes.
func relativeReports(root string, msgs []string) []string {
	var out []string
	for _, m := range msgs {
		out = append(out, strings.ReplaceAll(strings.TrimPrefix(m, root+string(filepath.Separator)), string(filepath.Separator), "/"))
	}
	return out
}

// gadgetPackage is a package the fixtures of these tests name.
const gadgetPackage = "package gadget\n\ntype Gadget struct{ Size int }\n\nfunc New(size int) (Gadget, error) { return Gadget{size}, nil }\n"
