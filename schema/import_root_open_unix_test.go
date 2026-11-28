//go:build unix && !aix && !solaris

package schema_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/schema"
)

// TestLoad_AModuleRootThatCannotBeOpenedIsOneFatal holds a defaulted root the
// process may search and not read to the answer an explicit one draws: the
// load reads the entry, and the first import that needs the root draws one
// Fatal E_LOAD_IO_FAILURE. The second import meets the same failure and draws
// nothing more.
func TestLoad_AModuleRootThatCannotBeOpenedIsOneFatal(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root reads a directory of mode 0311")
	}
	dir := t.TempDir()
	entry := filepath.Join(dir, "main.yammm")
	writeHostPathFile(t, entry, importerOf("main", [2]string{"./a", "Zone"}, [2]string{"./b", "Zone"}))
	writeHostPathFile(t, filepath.Join(dir, "a.yammm"), sandboxedZone)
	if err := os.Chmod(dir, 0o311); err != nil { //nolint:gosec // a root the process may search and not list is the case under test
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) }) //nolint:gosec // restoring the test's own directory so TempDir can remove it

	s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.Load(t.Context(), entry, schema.WithWarnings(warn))
	})
	if !s.IsZero() {
		t.Fatal("the load succeeded")
	}
	wantCounts(t, res, map[diag.Code]int{diag.E_LOAD_IO_FAILURE: 1})
	for issue := range res.Issues() {
		if n := strings.Count(issue.Message(), filepath.Base(dir)); n != 1 {
			t.Errorf("message %q names the root %d times, want once", issue.Message(), n)
		}
	}
	for issue := range res.Issues() {
		if issue.Severity() != diag.Fatal || issue.Span().Start.Line != 3 {
			t.Errorf("got %v at line %d; want a Fatal at the first import, line 3", issue.Severity(), issue.Span().Start.Line)
		}
	}
}

// TestLoadSourcesWithEntry_ADirectoryItCannotListLeavesItsSpellingUnjudged
// holds a load with no module root to the in-memory source it binds when the
// file's directory on disk may be searched and not listed: the spelling of
// that directory's entry cannot be read, so it is not judged.
func TestLoadSourcesWithEntry_ADirectoryItCannotListLeavesItsSpellingUnjudged(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root reads a directory of mode 0311")
	}
	dir := t.TempDir()
	sub := filepath.Join(dir, "sub")
	writeHostPathFile(t, filepath.Join(sub, "dep.yammm"), sandboxedZone)
	if err := os.Chmod(sub, 0o311); err != nil { //nolint:gosec // a directory the process may search and not list is the case under test
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(sub, 0o700) }) //nolint:gosec // restoring the test's own directory so TempDir can remove it
	entry := filepath.Join(dir, "main.yammm")
	sources := map[string][]byte{
		entry:                           []byte(importerOf("main", [2]string{"./sub/dep", "Zone"})),
		filepath.Join(sub, "dep.yammm"): []byte(sandboxedZone),
	}
	s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadSourcesWithEntry(t.Context(), sources, entry, schema.WithWarnings(warn))
	})
	if s.IsZero() || res.Len() != 0 {
		t.Fatalf("drew %v; want the import bound from memory", issueCodes(res))
	}
}

// TestLoadSourcesWithEntry_ADirectoryBelowOneItCannotListIsJudged holds the
// elements below a directory the process may search and not list to the
// disk's spelling: only the element that directory holds is left unjudged.
func TestLoadSourcesWithEntry_ADirectoryBelowOneItCannotListIsJudged(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root reads a directory of mode 0311")
	}
	dir := t.TempDir()
	sub := filepath.Join(dir, "sub")
	inner := filepath.Join(sub, "inner")
	writeHostPathFile(t, filepath.Join(inner, "dep.yammm"), sandboxedZone)
	if _, err := os.Stat(filepath.Join(inner, "Dep.yammm")); err != nil {
		t.Skipf("the filesystem tells case apart, so no other spelling finds the file: %v", err)
	}
	if err := os.Chmod(sub, 0o311); err != nil { //nolint:gosec // a directory the process may search and not list is the case under test
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(sub, 0o700) }) //nolint:gosec // restoring the test's own directory so TempDir can remove it
	entry := filepath.Join(dir, "main.yammm")
	sources := map[string][]byte{
		entry:                             []byte(importerOf("main", [2]string{"./sub/inner/Dep", "Zone"})),
		filepath.Join(inner, "Dep.yammm"): []byte(sandboxedZone),
	}
	_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadSourcesWithEntry(t.Context(), sources, entry, schema.WithWarnings(warn))
	})
	for issue := range res.Issues() {
		if issue.Code() == diag.E_IMPORT_RESOLVE && strings.Contains(issue.Message(), `it spells "Dep.yammm", which the disk spells "dep.yammm"`) {
			return
		}
	}
	t.Fatalf("drew %v; want E_IMPORT_RESOLVE naming the disk's spelling dep.yammm", issueCodes(res))
}

// TestLoad_AnImportWhoseFileResolvesToANameNotValidUTF8IsFatal holds an import
// whose link inside the root resolves to a file whose name is not valid UTF-8
// to one Fatal E_LOAD_IO_FAILURE at its declaration: the file is there and the
// load cannot name it. A filesystem that refuses such a name skips it.
func TestLoad_AnImportWhoseFileResolvesToANameNotValidUTF8IsFatal(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "b\xff.yammm"), []byte(sandboxedZone), 0o600); err != nil {
		t.Skipf("the filesystem refuses a name that is not valid UTF-8: %v", err)
	}
	if err := os.Symlink("b\xff.yammm", filepath.Join(dir, "lnk.yammm")); err != nil {
		t.Skipf("the host makes no symbolic link: %v", err)
	}
	entry := filepath.Join(dir, "main.yammm")
	writeHostPathFile(t, entry, importerOf("main", [2]string{"./lnk", "Zone"}))
	s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.Load(t.Context(), entry, schema.WithModuleRoot(dir), schema.WithWarnings(warn))
	})
	if !s.IsZero() {
		t.Fatal("the import loaded")
	}
	wantCounts(t, res, map[diag.Code]int{diag.E_LOAD_IO_FAILURE: 1})
	for issue := range res.Issues() {
		if issue.Severity() != diag.Fatal || issue.Span().Start.Line != 3 {
			t.Errorf("got %v at line %d; want a Fatal at the declaration, line 3", issue.Severity(), issue.Span().Start.Line)
		}
	}
}
