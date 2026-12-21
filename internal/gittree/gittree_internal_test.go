package gittree

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWithoutRepositoryVars_RemovesTheVariablesGitNames(t *testing.T) {
	t.Parallel()
	env := []string{"GIT_DIR=/other/.git", "PATH=/bin", "GIT_INDEX_FILE=/other/.git/index", "GIT_AUTHOR_NAME=a", "GIT_WORK_TREE=/other"}
	assert.Equal(t, []string{"PATH=/bin", "GIT_AUTHOR_NAME=a"}, withoutRepositoryVars(t, env))
}

// runGit runs git in dir with the repository variables removed, and returns its standard output.
func runGit(t *testing.T, dir string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Dir = dir
	cmd.Env = withoutRepositoryVars(t, os.Environ())
	out, err := cmd.Output()
	return string(out), err
}

func TestIndex_AddsTheNamedPathsOrEveryFileAndCommitsNothing(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	WriteFile(t, dir, "a.txt", []byte("a\n"))
	WriteFile(t, dir, "sub/b.txt", []byte("b\n"))

	Index(t, dir, "a.txt")
	got, err := Files(dir)
	require.NoError(t, err)
	assert.Equal(t, []string{"a.txt"}, got)
	Index(t, dir)
	got, err = Files(dir)
	require.NoError(t, err)
	assert.Equal(t, []string{"a.txt", "sub/b.txt"}, got)
	head, err := runGit(t, dir, "rev-parse", "--verify", "-q", "HEAD")
	require.Error(t, err, "Index committed: HEAD is %s", head)
}

// Not parallel: it sets GIT_DIR for the whole process, as a linked worktree's hook does.
func TestEnv_KeepsTheRepositoryVariablesAtTheEnclosingTopAlone(t *testing.T) {
	top, err := enclosingTop()
	require.NoError(t, err)
	if top == "" {
		t.Skip("no enclosing repository: the tree is not a git work tree")
	}
	const gitDir = "GIT_DIR=/elsewhere/.git"
	t.Setenv("GIT_DIR", "/elsewhere/.git")
	for root, keep := range map[string]bool{top: true, filepath.Join(top, "internal"): false, t.TempDir(): false} {
		env, err := gitEnv(root)
		require.NoError(t, err)
		assert.Equal(t, keep, slices.Contains(env, gitDir), root)
	}
}

// Not parallel: it points PATH at an empty directory for the whole process.
func TestLocalEnvVars_NamesTheCommandThatFailed(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	_, err := localEnvVars()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "git rev-parse --local-env-vars: ")
}

func TestFiles_ReadsALinkedWorktreeWhoseGitIsAFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	WriteFile(t, dir, "a/x", []byte("x\n"))
	WriteFile(t, dir, "a-b", []byte("b\n"))
	WriteFile(t, dir, ".github/w.yml", []byte("w\n"))
	Index(t, dir)
	_, err := runGit(t, dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "commit", "-q", "--no-verify", "-m", "m")
	require.NoError(t, err)
	linked := filepath.Join(t.TempDir(), "linked")
	_, err = runGit(t, dir, "worktree", "add", "-q", linked)
	require.NoError(t, err)
	WriteFile(t, linked, "untracked", []byte("u\n"))
	got, err := Files(linked)
	require.NoError(t, err)
	assert.Equal(t, []string{".github/w.yml", "a-b", "a/x"}, got)
}

// A commit with -a runs its hook with GIT_INDEX_FILE naming a temporary index, which is the tree being
// committed.
//
// Not parallel: it sets each variable for the whole process.
func TestFiles_FollowTheRepositoryVariablesAtTheTopAlone(t *testing.T) {
	top, err := enclosingTop()
	require.NoError(t, err)
	if top == "" {
		t.Skip("no enclosing repository: the tree is not a git work tree")
	}
	for _, name := range []string{"GIT_INDEX_FILE", "GIT_DIR"} {
		t.Run(name, func(t *testing.T) {
			// Cleared first, so name is the one variable set.
			kept := withoutRepositoryVars(t, os.Environ())
			for _, kv := range os.Environ() {
				if enclosing, _, _ := strings.Cut(kv, "="); !slices.Contains(kept, kv) {
					t.Setenv(enclosing, "")
					require.NoError(t, os.Unsetenv(enclosing))
				}
			}
			other := t.TempDir()
			WriteFile(t, other, "held.go", []byte("package held\n"))
			Index(t, other)
			index := filepath.Join(other, ".git", "index")
			before, err := os.ReadFile(index)
			require.NoError(t, err)
			if name == "GIT_INDEX_FILE" {
				t.Setenv(name, index)
			} else {
				t.Setenv(name, filepath.Join(other, ".git"))
			}

			got, err := Files(top)
			require.NoError(t, err)
			assert.Equal(t, []string{"held.go"}, got, "the top reads the named index")
			listed := t.TempDir()
			WriteFile(t, listed, "held.txt", []byte("held\n"))
			Index(t, listed)
			got, err = Files(listed)
			require.NoError(t, err)
			assert.Equal(t, []string{"held.txt"}, got, "another tree reads its own index")
			after, err := os.ReadFile(index)
			require.NoError(t, err)
			assert.True(t, bytes.Equal(before, after), "a read wrote the index of the repository %s names", name)
		})
	}
}
