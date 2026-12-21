//go:build unix && !aix && !solaris

package schema_test

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/internal/diagnostictest"
	"github.com/simon-lentz/yammm/internal/moduleroot"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

var impImporterSchema = testdataSchema("imp_importer")

func TestLoad_RefusesAModuleRootItCannotOpenAsADirectory(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for name, content := range map[string]string{
		"solo.yammm":    soloSchema,
		"main.yammm":    importingSchema,
		"lib/dep.yammm": depSchema,
	} {
		path := filepath.Join(dir, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o750))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	}
	fifo := filepath.Join(dir, "fifo")
	require.NoError(t, syscall.Mkfifo(fifo, 0o600))
	notDir := syscall.ENOTDIR.Error()
	type rootCase struct{ root, cause string }
	roots := map[string]rootCase{"a FIFO": {fifo, notDir}, "a device": {os.DevNull, notDir}}
	if os.Geteuid() != 0 {
		locked := filepath.Join(dir, "locked")
		require.NoError(t, os.Mkdir(locked, 0o700))
		require.NoError(t, os.Chmod(locked, 0))
		t.Cleanup(func() {
			assert.NoError(t, os.Chmod(locked, 0o700)) //nolint:gosec // restoring the test's own directory so TempDir can remove it
		})
		roots["a directory it cannot open"] = rootCase{locked, syscall.EACCES.Error()}
	}
	if notUTF8 := filepath.Join(dir, "d\xff"); os.Mkdir(notUTF8, 0o750) == nil {
		if entries, err := os.ReadDir(dir); err == nil && slices.ContainsFunc(entries, func(e os.DirEntry) bool { return e.Name() == "d\xff" }) {
			roots["a directory named in bytes that are not UTF-8"] = rootCase{notUTF8, location.ErrInvalidUTF8Path.Error()}
		}
	}
	for _, entry := range []string{"solo.yammm", "main.yammm"} {
		for name, c := range roots {
			t.Run(entry+", "+name, func(t *testing.T) {
				t.Parallel()
				done := make(chan struct{})
				go func() {
					defer close(done)
					checkRefusedRoot(t, filepath.Join(dir, entry), c.root, c.cause)
				}()
				select {
				case <-done:
				case <-time.After(30 * time.Second):
					require.FailNow(t, "the load did not return", c.root)
				}
			})
		}
	}
}

// Opening a FIFO waits for a writer, so the load must refuse the root without blocking.
func TestLoadSourcesWithEntry_AFIFORootNeverBlocks(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	fifo := filepath.Join(dir, "fifo")
	require.NoError(t, syscall.Mkfifo(fifo, 0o600))
	entry := filepath.Join(dir, "main.yammm")
	sources := map[string][]byte{entry: []byte(importingSchema)}
	done := make(chan diagnostic.Result, 1)
	go func() {
		_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
			return schema.LoadSourcesWithEntry(context.Background(), sources, entry, schema.WithModuleRoot(fifo), schema.WithWarnings(warn))
		})
		done <- res
	}()
	select {
	case res := <-done:
		wantCounts(t, res, map[diagnostic.Code]int{schema.E_LOAD_IO_FAILURE: 1})
		for issue := range res.Issues() {
			assert.Equal(t, diagnostic.Fatal, issue.Severity())
			assert.Contains(t, issue.Message(), "invalid module root")
		}
	case <-time.After(30 * time.Second):
		require.FailNow(t, "LoadSourcesWithEntry under a FIFO root did not return")
	}
}

// x/link/../f names the directory x/f, though the link's target holds a regular file of that name beside it.
func TestLoadSourcesWithEntry_JudgesARootAfterTheDotDotTextRule(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for _, d := range []string{"x/f", "y/z"} {
		require.NoError(t, os.MkdirAll(filepath.Join(dir, d), 0o750))
	}
	require.NoError(t, os.WriteFile(filepath.Join(dir, "y", "f"), nil, 0o600))
	require.NoError(t, os.Symlink(filepath.Join(dir, "y", "z"), filepath.Join(dir, "x", "link")))
	root := filepath.Join(dir, "x", "link") + string(filepath.Separator) + ".." + string(filepath.Separator) + "f"
	_, err := schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{
		"main.yammm": []byte("schema \"main\"\n\ntype T { id String primary }\n"),
	}, "main.yammm", schema.WithModuleRoot(root))
	assert.NoError(t, err, "the root %q is the directory x/f by the text rule", root)
}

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
	require.NoError(t, os.Chmod(dir, 0o311))       //nolint:gosec // a root the process may search and not list is the case under test
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) }) //nolint:gosec // restoring the test's own directory so TempDir can remove it

	s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.Load(t.Context(), entry, schema.WithWarnings(warn))
	})
	require.True(t, s.IsZero(), "the load succeeded")
	wantCounts(t, res, map[diagnostic.Code]int{schema.E_LOAD_IO_FAILURE: 1})
	// The root's last two elements name it, since its own base, such as 001, can recur in its parent's.
	tail := filepath.Join(filepath.Base(filepath.Dir(dir)), filepath.Base(dir))
	for issue := range res.Issues() {
		assert.Equal(t, 1, strings.Count(issue.Message(), tail), issue.Message())
	}
	for issue := range res.Issues() {
		assert.Equal(t, diagnostic.Fatal, issue.Severity())
		assert.Equal(t, 3, issue.Span().Start.Line, "the first import")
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
			require.NoError(t, err)
			file := filepath.Join(append([]string{dir}, elems...)...)
			writeHostPathFile(t, file, sandboxedZone)
			sub := filepath.Join(dir, "sub")
			require.NoError(t, os.Chmod(sub, row.mode))
			t.Cleanup(func() { _ = os.Chmod(sub, 0o700) }) //nolint:gosec // restoring the test's own directory so TempDir can remove it
			entry := filepath.Join(dir, "main.yammm")
			importPath := "./" + strings.TrimSuffix(strings.Join(elems, "/"), ".yammm")
			sources := map[string][]byte{
				entry: []byte(importerOf("main", [2]string{importPath, "Zone"})),
				file:  []byte(sandboxedZone),
			}
			s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
				return schema.LoadSourcesWithEntry(t.Context(), sources, entry, schema.WithWarnings(warn))
			})
			require.True(t, s.IsZero(), "the load succeeded")
			wantCounts(t, res, map[diagnostic.Code]int{schema.E_LOAD_IO_FAILURE: 1})
			for issue := range res.Issues() {
				assert.Equal(t, diagnostic.Fatal, issue.Severity(), "%q %s", issue.Message(), sub)
				assert.Equal(t, 3, issue.Span().Start.Line, "%q %s", issue.Message(), sub)
				assert.Equal(t, 1, strings.Count(issue.Message(), sub), "%q %s", issue.Message(), sub)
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
	s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.Load(t.Context(), entry, schema.WithModuleRoot(dir), schema.WithWarnings(warn))
	})
	require.True(t, s.IsZero(), "the import loaded")
	wantCounts(t, res, map[diagnostic.Code]int{schema.E_LOAD_IO_FAILURE: 1})
	for issue := range res.Issues() {
		assert.Equal(t, diagnostic.Fatal, issue.Severity())
		assert.Equal(t, 3, issue.Span().Start.Line, "the declaration")
	}
}

func TestLoad_ALinkedRootThatIsNoDirectoryIsNamedAsTyped(t *testing.T) {
	t.Parallel()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	target := filepath.Join(dir, "afile")
	require.NoError(t, os.WriteFile(target, nil, 0o600))
	link := filepath.Join(dir, "lnkfile")
	if err := os.Symlink("afile", link); err != nil {
		t.Skipf("the host makes no symbolic link: %v", err)
	}
	entry := filepath.Join(dir, "main.yammm")
	main := importerOf("main", [2]string{"./dep", "Zone"})
	writeHostPathFile(t, entry, main)
	loads := map[string]struct {
		load func(warn func(diagnostic.Issue)) (schema.Schema, error)
		says string
	}{
		"Load": {func(warn func(diagnostic.Issue)) (schema.Schema, error) {
			return schema.Load(t.Context(), entry, schema.WithModuleRoot(link), schema.WithWarnings(warn))
		}, "invalid module root"},
		"LoadSourcesWithEntry": {func(warn func(diagnostic.Issue)) (schema.Schema, error) {
			return schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{entry: []byte(main)}, entry,
				schema.WithModuleRoot(link), schema.WithWarnings(warn))
		}, "invalid module root"},
	}
	for name, row := range loads {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s, res := diagnostictest.Capture(t, row.load)
			require.True(t, s.IsZero(), "the load succeeded")
			wantCounts(t, res, map[diagnostic.Code]int{schema.E_LOAD_IO_FAILURE: 1})
			for issue := range res.Issues() {
				assert.Contains(t, issue.Message(), row.says, link)
				assert.Equal(t, 1, strings.Count(issue.Message(), link), "the root once as typed, %s", link)
				assert.NotContains(t, issue.Message(), target, "never the link's target")
			}
		})
	}
}

// Opening a FIFO blocks until a writer appears, and neither the open nor the read takes a context. The load
// runs in a goroutine, so a regression fails on timeout instead of hanging CI.

func loadWithWatchdog(t *testing.T, load func() diagnostic.Result) diagnostic.Result {
	t.Helper()
	done := make(chan diagnostic.Result, 1)
	go func() { done <- load() }()
	select {
	case res := <-done:
		return res
	case <-time.After(5 * time.Second):
		require.FailNow(t, "Load blocked on a FIFO: the file-kind guard is gone")
		return diagnostic.Result{}
	}
}

func mkfifo(t *testing.T, path string) {
	t.Helper()
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Skipf("mkfifo unavailable: %v", err)
	}
	t.Cleanup(func() { _ = os.Remove(path) })
}

func TestLoad_RefusesANonRegularFile(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	fifo := filepath.Join(dir, "entry.yammm")
	mkfifo(t, fifo)

	res := loadWithWatchdog(t, func() diagnostic.Result {
		_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
			return schema.Load(t.Context(), fifo, schema.WithModuleRoot(dir), schema.WithWarnings(warn))
		})
		return res
	})
	require.Error(t, diagnostictest.Err(res), "a FIFO in place of a schema must not load")
	assert.Equal(t, []string{fmt.Sprintf("E_LOAD_IO_FAILURE@0:0 schema path %q is not a regular file", fifo)}, issueLines(res))
}

func TestLoad_RefusesANonRegularImport(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	mkfifo(t, filepath.Join(dir, "imp.yammm"))
	entry := filepath.Join(dir, "main.yammm")
	require.NoError(t, os.WriteFile(entry, []byte(impImporterSchema), 0o600))

	res := loadWithWatchdog(t, func() diagnostic.Result {
		_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
			return schema.Load(t.Context(), entry, schema.WithModuleRoot(dir), schema.WithWarnings(warn))
		})
		return res
	})
	require.Error(t, diagnostictest.Err(res))
	assert.Contains(t, diagnostictest.Err(res).Error(), "not a regular file", "%v", res)
}

// The marker is read before either schema file, by the discovery walk of a load with no explicit root.
func TestLoad_RefusesANonRegularModuleRootMarker(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	mkfifo(t, filepath.Join(dir, moduleroot.Marker))
	entry := filepath.Join(dir, "main.yammm")
	require.NoError(t, os.WriteFile(entry, []byte("schema \"main\"\n\ntype T {\n    id String primary\n}\n"), 0o600))

	res := loadWithWatchdog(t, func() diagnostic.Result {
		_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
			return schema.Load(t.Context(), entry, schema.WithWarnings(warn))
		})
		return res
	})
	require.True(t, res.HasCode(schema.E_LOAD_MODULE_ROOT_MALFORMED), "a FIFO in place of the marker must be a malformed marker; got %v", res)
	assert.Contains(t, diagnostictest.Err(res).Error(), "not a regular file", "%v", res)
}

// shortTempDir is a temporary directory short enough to hold a unix socket, whose path is bounded by
// sun_path.
func shortTempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "ys") //nolint:usetesting // t.TempDir's path exceeds sun_path
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

// A socket's open fails outright where a FIFO's succeeds, so the kind cannot be read from a descriptor.
func mksocket(t *testing.T, path string) {
	t.Helper()
	var lc net.ListenConfig
	l, err := lc.Listen(t.Context(), "unix", path)
	require.NoError(t, err, path)
	t.Cleanup(func() { _ = l.Close() })
}

func TestLoad_RefusesASocketAsASchema(t *testing.T) {
	t.Parallel()

	dir := shortTempDir(t)
	sock := filepath.Join(dir, "entry.yammm")
	mksocket(t, sock)

	res := loadWithWatchdog(t, func() diagnostic.Result {
		_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
			return schema.Load(t.Context(), sock, schema.WithModuleRoot(dir), schema.WithWarnings(warn))
		})
		return res
	})
	require.Error(t, diagnostictest.Err(res), "a socket in place of a schema must not load")
	assert.Equal(t, []string{fmt.Sprintf("E_LOAD_IO_FAILURE@0:0 schema path %q is not a regular file", sock)}, issueLines(res))
}

func TestLoad_RefusesASocketAsAModuleRootMarker(t *testing.T) {
	t.Parallel()

	dir := shortTempDir(t)
	mksocket(t, filepath.Join(dir, "yammm.mod"))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "entry.yammm"), []byte(sSchema), 0o600))

	res := loadWithWatchdog(t, func() diagnostic.Result {
		_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
			return schema.Load(t.Context(), filepath.Join(dir, "entry.yammm"), schema.WithWarnings(warn))
		})
		return res
	})
	require.Error(t, diagnostictest.Err(res))
	assert.Contains(t, diagnostictest.Err(res).Error(), "not a regular file", "%v", res)
}

// This read is the only one of the loader's three whose stat goes through the module root rather than the
// filesystem.
func TestLoad_RefusesASocketAsAnImport(t *testing.T) {
	t.Parallel()

	dir := shortTempDir(t)
	mksocket(t, filepath.Join(dir, "imp.yammm"))
	entry := filepath.Join(dir, "main.yammm")
	require.NoError(t, os.WriteFile(entry, []byte(impImporterSchema), 0o600))

	res := loadWithWatchdog(t, func() diagnostic.Result {
		_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
			return schema.Load(t.Context(), entry, schema.WithModuleRoot(dir), schema.WithWarnings(warn))
		})
		return res
	})
	require.Error(t, diagnostictest.Err(res))
	assert.Contains(t, diagnostictest.Err(res).Error(), "not a regular file", "%v", res)
}
