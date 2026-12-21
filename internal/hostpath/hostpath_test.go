package hostpath_test

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/hostpath"
)

func TestText_EvaluatesADotDotOnTheText(t *testing.T) {
	t.Parallel()
	sep := string(filepath.Separator)
	wd, err := os.Getwd()
	require.NoError(t, err)
	for _, c := range []struct{ in, want string }{
		{"", ""},
		{"f", "f"},
		{"d" + sep + ".." + sep + "f", "f"},
		{"d" + sep + "." + sep + "f" + sep, "d" + sep + "f" + sep},
		{"f" + sep + sep, "f" + sep},
		{"f" + sep + ".", "f" + sep},
		{"f" + sep + "." + sep + ".", "f" + sep},
		{".", "."},
		{sep + ".", sep},
		{"." + sep, "." + sep},
		{".." + sep, filepath.Dir(wd) + sep},
		{sep, sep},
		{"d" + sep + "link" + sep + ".." + sep + "f", "d" + sep + "f"},
		{"..", filepath.Dir(wd)},
		{".." + sep + "f", filepath.Join(filepath.Dir(wd), "f")},
		{"..f", "..f"},
		{sep + "a" + sep + ".." + sep + "b", sep + "b"},
	} {
		got, err := hostpath.Text(c.in)
		require.NoError(t, err, c.in)
		assert.Equal(t, c.want, got, c.in)
	}
}

// The kernel would climb from the directory the link reached.
func TestText_ClimbsFromTheWorkingDirectoryAsSpelled(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "phys", "inner"), 0o750))
	require.NoError(t, os.Mkdir(filepath.Join(root, "logical"), 0o750))
	cwd := filepath.Join(root, "logical", "cwd")
	symlink(t, filepath.Join(root, "phys", "inner"), cwd)
	t.Chdir(cwd)
	got, err := hostpath.Text(".." + string(filepath.Separator) + "x.ys")
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(root, "logical", "x.ys"), got)
}

func TestParent_KeepsEveryComponentBeforeTheLast(t *testing.T) {
	t.Parallel()
	sep := string(filepath.Separator)
	type row struct{ in, want string }
	rows := []row{
		{"f", "."},
		{"d" + sep + "f", "d"},
		{"d" + sep + sep + "f", "d"},
		{"d" + sep + "f" + sep, "d"},
		{"d" + sep + "link" + sep + ".." + sep + "f", "d" + sep + "link" + sep + ".."},
		{".." + sep + "f", ".."},
		{sep + "f", sep},
		{sep, sep},
		{sep + "d" + sep + "." + sep + "f", sep + "d" + sep + "."},
	}
	if runtime.GOOS == "windows" {
		rows = append(rows, row{`C:\f`, `C:\`}, row{`C:f`, `C:.`}, row{`C:\d\f`, `C:\d`})
	}
	for _, r := range rows {
		assert.Equal(t, r.want, hostpath.Parent(r.in), r.in)
	}
}

// The judge is the kernel: a file created at p is found in Parent(p) under p's last element.
func TestParent_NamesTheDirectoryTheKernelWritesIn(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "real", "deep", "x"), 0o750))
	link := filepath.Join(root, "link")
	symlink(t, filepath.Join("real", "deep", "x"), link)
	sep := string(filepath.Separator)
	for _, p := range []string{
		link + sep + ".." + sep + "f",
		link + sep + "." + sep + ".." + sep + "g",
		root + sep + "real" + sep + "deep" + sep + "x" + sep + ".." + sep + "h",
	} {
		require.NoError(t, os.WriteFile(p, []byte("k"), 0o600))
		want, err := os.Stat(p)
		require.NoError(t, err)
		got, err := os.Stat(hostpath.Parent(p) + sep + filepath.Base(p))
		require.NoError(t, err, "Parent(%q) = %q", p, hostpath.Parent(p))
		assert.True(t, os.SameFile(want, got), "Parent(%q) = %q names another directory", p, hostpath.Parent(p))
	}
}
