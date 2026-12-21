package gittree_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/gittree"
)

func TestWriteFile_CreatesTheDirectoriesAboveTheFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	gittree.WriteFile(t, dir, "a/b/c.txt", []byte("c\n"))
	got, err := os.ReadFile(filepath.Join(dir, "a", "b", "c.txt"))
	require.NoError(t, err)
	assert.Equal(t, "c\n", string(got))
}

// Sorted by path, a-b comes before a/x.
func TestFiles_ReadsTheTreeOfEachRoot(t *testing.T) {
	t.Parallel()
	fill := func(dir string) {
		gittree.WriteFile(t, dir, "a/x", []byte("x\n"))
		gittree.WriteFile(t, dir, "a-b", []byte("b\n"))
		gittree.WriteFile(t, dir, ".github/w.yml", []byte("w\n"))
	}
	all := []string{".github/w.yml", "a-b", "a/x"}
	for _, tt := range []struct {
		name string
		root func(t *testing.T) string
		want []string
	}{
		{"no .git at or above, as the module cache holds a release", func(t *testing.T) string {
			t.Helper()
			dir := t.TempDir()
			fill(dir)
			return dir
		}, all},
		{"a copy inside a repository that tracks none of it", func(t *testing.T) string {
			t.Helper()
			dir := t.TempDir()
			gittree.WriteFile(t, dir, "top.txt", []byte("top\n"))
			gittree.Index(t, dir, "top.txt")
			fill(filepath.Join(dir, "copy"))
			return filepath.Join(dir, "copy")
		}, all},
		{"a root below the top that the repository tracks", func(t *testing.T) string {
			t.Helper()
			dir := t.TempDir()
			fill(filepath.Join(dir, "mod"))
			gittree.WriteFile(t, dir, "mod/untracked", []byte("u\n"))
			gittree.Index(t, dir, "mod/a", "mod/a-b")
			return filepath.Join(dir, "mod")
		}, []string{"a-b", "a/x"}},
		{"the top of a repository with an empty index", func(t *testing.T) string {
			t.Helper()
			dir := t.TempDir()
			gittree.Index(t, dir)
			fill(dir)
			return dir
		}, nil},
		{"the top of a repository", func(t *testing.T) string {
			t.Helper()
			dir := t.TempDir()
			fill(dir)
			gittree.Index(t, dir)
			gittree.WriteFile(t, dir, "untracked", []byte("u\n"))
			return dir
		}, all},
		{"a root that is a link", func(t *testing.T) string {
			t.Helper()
			target := t.TempDir()
			fill(target)
			link := filepath.Join(t.TempDir(), "link")
			if err := os.Symlink(target, link); err != nil {
				t.Skipf("this host makes no symbolic link: %v", err)
			}
			return link
		}, all},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := gittree.Files(tt.root(t))
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

// Read as a copy, such a root would judge a tree nobody tracks.
func TestFiles_RefusesARootGitCannotRead(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name string
		root func(t *testing.T) string
		want string
	}{
		{"a .git that names no repository", func(t *testing.T) string {
			t.Helper()
			dir := t.TempDir()
			gittree.WriteFile(t, dir, ".git", []byte("gitdir: "+filepath.Join(dir, "missing")+"\n"))
			return dir
		}, "git rev-parse --show-toplevel: "},
		{"a root inside .git", func(t *testing.T) string {
			t.Helper()
			dir := t.TempDir()
			gittree.Index(t, dir)
			return filepath.Join(dir, ".git")
		}, "git rev-parse --show-toplevel: "},
		{"an empty .git inside another repository", func(t *testing.T) string {
			t.Helper()
			dir := t.TempDir()
			gittree.Index(t, dir)
			require.NoError(t, os.MkdirAll(filepath.Join(dir, "sub", ".git"), 0o750))
			return filepath.Join(dir, "sub")
		}, "and the nearest .git is in "},
		{"a root that does not exist", func(t *testing.T) string {
			t.Helper()
			return filepath.Join(t.TempDir(), "missing")
		}, "reading the tree at "},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := tt.root(t)
			_, err := gittree.Files(root)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.want)
			assert.Contains(t, err.Error(), root)
		})
	}
}

// Not parallel: it points PATH at an empty directory for the whole process. The first read runs git, which
// the package asks once for the process.
func TestFiles_NeedsGitOnlyWhereItFindsAGitEntry(t *testing.T) {
	repo := t.TempDir()
	gittree.WriteFile(t, repo, "a", []byte("a\n"))
	gittree.Index(t, repo)
	got, err := gittree.Files(repo)
	require.NoError(t, err)
	require.Equal(t, []string{"a"}, got)
	plain := t.TempDir()
	gittree.WriteFile(t, plain, "a", []byte("a\n"))

	t.Setenv("PATH", t.TempDir())
	_, err = gittree.Files(repo)
	require.Error(t, err, "a repository read with no git on PATH")
	got, err = gittree.Files(plain)
	require.NoError(t, err)
	assert.Equal(t, []string{"a"}, got)
}
