package doclint_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// repositoryVars returns the variables that set git's repository, index or configuration whatever the working
// directory. A commit with -a gives its hook GIT_INDEX_FILE.
func repositoryVars(t *testing.T) []string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", "rev-parse", "--local-env-vars")
	cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git rev-parse --local-env-vars: %v", err)
	}
	return strings.Fields(string(out))
}

// isolateFromEnclosingRepository unsets every repository variable for the rest of the test, so the test's own
// repository is the one git reads. t.Setenv refuses a parallel test.
func isolateFromEnclosingRepository(t *testing.T) {
	t.Helper()
	for _, name := range repositoryVars(t) {
		value, ok := os.LookupEnv(name)
		if !ok {
			continue
		}
		t.Logf("cleared %s", name)
		t.Setenv(name, value) // restores the value at cleanup
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
	}
}

// A hook in a linked worktree runs with an absolute GIT_DIR, and git then reads that repository from any
// directory.
func TestPackage_PassesUnderAnAbsoluteGitDir(t *testing.T) {
	t.Parallel()
	cmd := exec.CommandContext(t.Context(), "git", "rev-parse", "--absolute-git-dir")
	out, err := cmd.Output()
	if err != nil {
		t.Skip("no enclosing repository: the tree is not a git work tree")
	}
	//nolint:gosec // runs this test binary again
	child := exec.CommandContext(t.Context(), os.Args[0], "-test.count=1", "-test.skip=^"+t.Name()+"$")
	child.Env = append(os.Environ(), "GIT_DIR="+strings.TrimSpace(string(out)))
	if out, err := child.CombinedOutput(); err != nil {
		t.Errorf("the package fails under GIT_DIR: %v\n%s", err, out)
	}
}

func TestFixtureRepositories_IgnoreTheEnclosingRepositorysIndex(t *testing.T) {
	t.Parallel()
	vars := repositoryVars(t)
	clean := slices.DeleteFunc(os.Environ(), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return slices.Contains(vars, name)
	})
	other := t.TempDir()
	if err := os.WriteFile(filepath.Join(other, "held.go"), []byte("package held\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "held.go"}} {
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = other
		cmd.Env = clean
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	index := filepath.Join(other, ".git", "index")
	before, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}

	targets := []string{
		"TestAssertCitedCodesExist_ReadsShellComments",
		"TestAssertInvocationsExist_ReadsTheTrackedMarkdown",
		"TestAssertCitedCodesExist_ReportsAFileItCannotRead",
		"TestAssertCitedCodesExist_ReadsATrackedTreeBelowTheRepositoryTop",
		"TestAssertNoDanglingLinks_ReadsTheTrackedTreeOnly",
		"TestAssertDependencyLines_ReadsTheTrackedFilesOnly",
	}
	//nolint:gosec // runs this test binary again
	child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^("+strings.Join(targets, "|")+")$", "-test.count=1", "-test.v")
	child.Env = slices.Concat(clean, []string{"GIT_INDEX_FILE=" + index})
	out, err := child.CombinedOutput()
	if err != nil {
		t.Errorf("the child run failed: %v\n%s", err, out)
	}
	if n := bytes.Count(out, []byte("cleared GIT_INDEX_FILE")); n != len(targets) {
		t.Errorf("the child run cleared GIT_INDEX_FILE %d times, want once per test\n%s", n, out)
	}
	for _, target := range targets {
		if !bytes.Contains(out, []byte("--- PASS: "+target)) {
			t.Errorf("the child run does not pass %s\n%s", target, out)
		}
	}
	after, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Errorf("a fixture's git wrote the index GIT_INDEX_FILE names\n%s", out)
	}
}
