package doclint_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/doclint"
	"github.com/simon-lentz/yammm/internal/gittree"
)

func TestGates_ReportATreeTheyCannotRead(t *testing.T) {
	t.Parallel()
	refused := t.TempDir()
	gittree.WriteFile(t, refused, ".git", []byte("gitdir: "+filepath.Join(refused, "missing")+"\n"))
	gittree.WriteFile(t, refused, "go.mod", []byte("module example.com/refused\n"))
	roots := []struct{ name, root string }{
		{"missing", filepath.Join(t.TempDir(), "absent")},
		{"refused by git", refused},
	}
	gates := []struct {
		name string
		// prefix opens the one report, before the root.
		prefix string
		run    func(doclint.TB, string) any
		zero   any
	}{
		{"AssertNoDanglingLinks", "loading", func(tb doclint.TB, root string) any { return doclint.AssertNoDanglingLinks(tb, root) }, 0},
		{"AssertDocCommentsRender", "loading", func(tb doclint.TB, root string) any { return doclint.AssertDocCommentsRender(tb, root) }, 0},
		{"AssertCommentLengths", "listing the Go files of", func(tb doclint.TB, root string) any { return doclint.AssertCommentLengths(tb, root) }, 0},
		{"AssertCitedCodesExist", "listing the paths of", func(tb doclint.TB, root string) any {
			return doclint.AssertCitedCodesExist(tb, root, doclint.CodeRules{})
		}, doclint.CodeCitations{}},
		{"AssertInvocationsExist", "listing the paths of", func(tb doclint.TB, root string) any {
			return doclint.AssertInvocationsExist(tb, root, doclint.CommandRules{Program: "yammm", Commands: []doclint.Command{{Path: ""}}})
		}, 0},
		{"AssertSnippetsCompile", "loading", func(tb doclint.TB, root string) any {
			return doclint.AssertSnippetsCompile(tb, root, doclint.SnippetRules{})
		}, doclint.SnippetCount{}},
		{"AssertQualifiedNamesExist", "loading", func(tb doclint.TB, root string) any { return doclint.AssertQualifiedNamesExist(tb, root) }, doclint.QualifiedNameCount{}},
		{"AssertMarkdownLinksResolve", "listing the paths of", func(tb doclint.TB, root string) any { return doclint.AssertMarkdownLinksResolve(tb, root) }, 0},
		{"AssertProcessFreeNames", "listing the paths of", func(tb doclint.TB, root string) any {
			paths, tests := doclint.AssertProcessFreeNames(tb, root)
			return [2]int{paths, tests}
		}, [2]int{}},
	}
	for _, root := range roots {
		for _, g := range gates {
			t.Run(root.name+"/"+g.name, func(t *testing.T) {
				t.Parallel()
				r := &recorder{}
				assert.Equal(t, g.zero, g.run(r, root.root))
				require.Len(t, r.msgs, 1)
				assert.True(t, strings.HasPrefix(r.msgs[0], g.prefix+" "+root.root+": "), r.msgs[0])
			})
		}
	}
}

// A hook in a linked worktree runs with an absolute GIT_DIR, and git then reads that repository from any
// directory.
func TestPackage_PassesUnderAnAbsoluteGitDir(t *testing.T) {
	t.Parallel()
	gitDir, err := exec.CommandContext(t.Context(), "git", "rev-parse", "--absolute-git-dir").Output()
	if err != nil {
		t.Skip("no enclosing repository: the tree is not a git work tree")
	}
	//nolint:gosec // runs this test binary again
	child := exec.CommandContext(t.Context(), os.Args[0], "-test.count=1", "-test.skip=^"+t.Name()+"$")
	child.Env = append(os.Environ(), "GIT_DIR="+strings.TrimSpace(string(gitDir)))
	out, err := child.CombinedOutput()
	require.NoError(t, err, "the package fails under GIT_DIR:\n%s", out)
}

// A commit with -a gives its hook GIT_INDEX_FILE, which names the index whatever the working directory.
func TestFixtureRepositories_IgnoreTheEnclosingRepositorysIndex(t *testing.T) {
	t.Parallel()
	out, err := exec.CommandContext(t.Context(), "git", "rev-parse", "--local-env-vars").Output()
	require.NoError(t, err)
	vars := strings.Fields(string(out))
	env := slices.DeleteFunc(os.Environ(), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return slices.Contains(vars, name)
	})
	other := t.TempDir()
	gittree.WriteFile(t, other, "held.go", []byte("package held\n"))
	gittree.Index(t, other, "held.go")
	index := filepath.Join(other, ".git", "index")
	before, err := os.ReadFile(index)
	require.NoError(t, err)

	targets := []string{
		"TestAssertNoDanglingLinks_ReadsTheTrackedTreeOnly",
		"TestAssertCitedCodesExist_ReadsTheTrackedTreeBelowTheRepositoryTop",
		"TestAssertInvocationsExist_ReadsTheTrackedMarkdown",
		"TestAssertProcessFreeNames_ReadsACopyInsideARepositoryThatTracksNoneOfIt",
	}
	//nolint:gosec // runs this test binary again
	child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^("+strings.Join(targets, "|")+")$", "-test.count=1", "-test.v")
	child.Env = slices.Concat(env, []string{"GIT_INDEX_FILE=" + index})
	out, err = child.CombinedOutput()
	require.NoError(t, err, "the child run failed:\n%s", out)
	for _, target := range targets {
		assert.Contains(t, string(out), "--- PASS: "+target)
	}
	after, err := os.ReadFile(index)
	require.NoError(t, err)
	assert.Equal(t, before, after, "a fixture's git wrote the index GIT_INDEX_FILE names")
}
