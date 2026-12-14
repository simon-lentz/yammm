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

// The process may search the root and not read it. The second import meets the same failure and draws nothing
// more.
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
	// The root's last two elements name it, since its own base, such as 001, can recur in its parent's.
	tail := filepath.Join(filepath.Base(filepath.Dir(dir)), filepath.Base(dir))
	for issue := range res.Issues() {
		if n := strings.Count(issue.Message(), tail); n != 1 {
			t.Errorf("message %q names the root %d times, want once", issue.Message(), n)
		}
	}
	for issue := range res.Issues() {
		if issue.Severity() != diag.Fatal || issue.Span().Start.Line != 3 {
			t.Errorf("got %v at line %d; want a Fatal at the first import, line 3", issue.Severity(), issue.Span().Start.Line)
		}
	}
}

// No listing gives the element's spelling, and an unjudged one keys one file under two names.
func TestLoadSourcesWithEntry_AnImportInADirectoryItCannotListIsFatal(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root reads a directory of any mode")
	}
	for _, row := range []struct {
		name  string
		elems []string
		mode  os.FileMode
	}{
		{"the file's own directory", []string{"sub", "dep.yammm"}, 0o311},
		{"a directory above it", []string{"sub", "inner", "dep.yammm"}, 0o311},
		{"the file's own directory, not searchable", []string{"sub", "dep.yammm"}, 0o000},
		{"a directory above it, not searchable", []string{"sub", "inner", "dep.yammm"}, 0o000},
		{"a directory written alone", []string{"sub", "dep.yammm"}, 0o200},
	} {
		name, elems := row.name, row.elems
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(append([]string{dir}, elems...)...)
			writeHostPathFile(t, file, sandboxedZone)
			sub := filepath.Join(dir, "sub")
			if err := os.Chmod(sub, row.mode); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(sub, 0o700) }) //nolint:gosec // restoring the test's own directory so TempDir can remove it
			entry := filepath.Join(dir, "main.yammm")
			importPath := "./" + strings.TrimSuffix(strings.Join(elems, "/"), ".yammm")
			sources := map[string][]byte{
				entry: []byte(importerOf("main", [2]string{importPath, "Zone"})),
				file:  []byte(sandboxedZone),
			}
			s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
				return schema.LoadSourcesWithEntry(t.Context(), sources, entry, schema.WithWarnings(warn))
			})
			if !s.IsZero() {
				t.Fatal("the load succeeded")
			}
			wantCounts(t, res, map[diag.Code]int{diag.E_LOAD_IO_FAILURE: 1})
			for issue := range res.Issues() {
				if issue.Severity() != diag.Fatal || issue.Span().Start.Line != 3 || strings.Count(issue.Message(), sub) != 1 {
					t.Errorf("got %v %q at line %d; want a Fatal at the import, line 3, naming %s once", issue.Severity(), issue.Message(), issue.Span().Start.Line, sub)
				}
			}
		})
	}
}

// The file is there and the load cannot name it. A filesystem that refuses such a name skips the test.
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

func TestLoad_ALinkedRootThatIsNoDirectoryIsNamedAsTyped(t *testing.T) {
	t.Parallel()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "afile")
	if err := os.WriteFile(target, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "lnkfile")
	if err := os.Symlink("afile", link); err != nil {
		t.Skipf("the host makes no symbolic link: %v", err)
	}
	entry := filepath.Join(dir, "main.yammm")
	main := importerOf("main", [2]string{"./dep", "Zone"})
	writeHostPathFile(t, entry, main)
	loads := map[string]struct {
		load func(warn func(diag.Issue)) (schema.Schema, error)
		says string
	}{
		"Load": {func(warn func(diag.Issue)) (schema.Schema, error) {
			return schema.Load(t.Context(), entry, schema.WithModuleRoot(link), schema.WithWarnings(warn))
		}, "invalid module root"},
		"LoadSourcesWithEntry": {func(warn func(diag.Issue)) (schema.Schema, error) {
			return schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{entry: []byte(main)}, entry,
				schema.WithModuleRoot(link), schema.WithWarnings(warn))
		}, "invalid module root"},
	}
	for name, row := range loads {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s, res := diagtest.Capture(t, row.load)
			if !s.IsZero() {
				t.Fatal("the load succeeded")
			}
			wantCounts(t, res, map[diag.Code]int{diag.E_LOAD_IO_FAILURE: 1})
			for issue := range res.Issues() {
				if !strings.Contains(issue.Message(), row.says) || strings.Count(issue.Message(), link) != 1 || strings.Contains(issue.Message(), target) {
					t.Errorf("message %q; want %s, naming the root once as typed, %s, and never %s", issue.Message(), row.says, link, target)
				}
			}
		})
	}
}
