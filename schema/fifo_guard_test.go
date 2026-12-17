//go:build unix && !aix && !solaris

package schema_test

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/moduleroot"
	"github.com/simon-lentz/yammm/schema"
)

// Opening a FIFO blocks until a writer appears, and neither the open nor the read takes a context. The load
// runs in a goroutine, so a regression fails on timeout instead of hanging CI.

func loadWithWatchdog(t *testing.T, load func() diag.Result) diag.Result {
	t.Helper()
	done := make(chan diag.Result, 1)
	go func() { done <- load() }()
	select {
	case res := <-done:
		return res
	case <-time.After(5 * time.Second):
		t.Fatal("Load blocked on a FIFO: the file-kind guard is gone")
		return diag.Result{}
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

	res := loadWithWatchdog(t, func() diag.Result {
		_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
			return schema.Load(t.Context(), fifo, schema.WithModuleRoot(dir), schema.WithWarnings(warn))
		})
		return res
	})
	if diagtest.Err(res) == nil {
		t.Fatal("a FIFO in place of a schema must not load")
	}
	if !strings.Contains(diagtest.Err(res).Error(), "not a regular file") {
		t.Errorf("the refusal should name the file kind; got %v", res)
	}
}

func TestLoad_RefusesANonRegularImport(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	mkfifo(t, filepath.Join(dir, "imp.yammm"))
	entry := filepath.Join(dir, "main.yammm")
	if err := os.WriteFile(entry, []byte("schema \"main\"\n\nimport \"./imp.yammm\" as i\n\ntype T {\n    id String primary\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	res := loadWithWatchdog(t, func() diag.Result {
		_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
			return schema.Load(t.Context(), entry, schema.WithModuleRoot(dir), schema.WithWarnings(warn))
		})
		return res
	})
	if diagtest.Err(res) == nil {
		t.Fatal("a FIFO in place of an import must not load")
	}
	if !strings.Contains(diagtest.Err(res).Error(), "not a regular file") {
		t.Errorf("the refusal should name the file kind; got %v", res)
	}
}

// The marker is read before either schema file, by the discovery walk of a load with no explicit root.
func TestLoad_RefusesANonRegularModuleRootMarker(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	mkfifo(t, filepath.Join(dir, moduleroot.Marker))
	entry := filepath.Join(dir, "main.yammm")
	if err := os.WriteFile(entry, []byte("schema \"main\"\n\ntype T {\n    id String primary\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	res := loadWithWatchdog(t, func() diag.Result {
		_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
			return schema.Load(t.Context(), entry, schema.WithWarnings(warn))
		})
		return res
	})
	if !res.HasCode(diag.E_LOAD_MODULE_ROOT_MALFORMED) {
		t.Fatalf("a FIFO in place of the marker must be a malformed marker; got %v", res)
	}
	if !strings.Contains(diagtest.Err(res).Error(), "not a regular file") {
		t.Errorf("the refusal should name the file kind; got %v", res)
	}
}

// shortTempDir is a temporary directory short enough to hold a unix socket, whose path is bounded by
// sun_path.
func shortTempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "ys") //nolint:usetesting // t.TempDir's path exceeds sun_path
	if err != nil {
		t.Fatalf("temp dir: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

// A socket's open fails outright where a FIFO's succeeds, so the kind cannot be read from a descriptor.
func mksocket(t *testing.T, path string) {
	t.Helper()
	var lc net.ListenConfig
	l, err := lc.Listen(t.Context(), "unix", path)
	if err != nil {
		t.Fatalf("unix socket at %q: %v", path, err)
	}
	t.Cleanup(func() { _ = l.Close() })
}

func TestLoad_RefusesASocketAsASchema(t *testing.T) {
	t.Parallel()

	dir := shortTempDir(t)
	sock := filepath.Join(dir, "entry.yammm")
	mksocket(t, sock)

	res := loadWithWatchdog(t, func() diag.Result {
		_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
			return schema.Load(t.Context(), sock, schema.WithModuleRoot(dir), schema.WithWarnings(warn))
		})
		return res
	})
	if diagtest.Err(res) == nil {
		t.Fatal("a socket in place of a schema must not load")
	}
	if !strings.Contains(diagtest.Err(res).Error(), "not a regular file") {
		t.Errorf("the refusal should name the file kind; got %v", res)
	}
}

func TestLoad_RefusesASocketAsAModuleRootMarker(t *testing.T) {
	t.Parallel()

	dir := shortTempDir(t)
	mksocket(t, filepath.Join(dir, "yammm.mod"))
	if err := os.WriteFile(filepath.Join(dir, "entry.yammm"), []byte("schema \"s\"\n\ntype T {\n\tid String primary\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	res := loadWithWatchdog(t, func() diag.Result {
		_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
			return schema.Load(t.Context(), filepath.Join(dir, "entry.yammm"), schema.WithWarnings(warn))
		})
		return res
	})
	if diagtest.Err(res) == nil {
		t.Fatal("a socket in place of the module-root marker must not load")
	}
	if !strings.Contains(diagtest.Err(res).Error(), "not a regular file") {
		t.Errorf("the refusal should name the file kind; got %v", res)
	}
}

// This read is the only one of the loader's three whose stat goes through the module root rather than the
// filesystem.
func TestLoad_RefusesASocketAsAnImport(t *testing.T) {
	t.Parallel()

	dir := shortTempDir(t)
	mksocket(t, filepath.Join(dir, "imp.yammm"))
	entry := filepath.Join(dir, "main.yammm")
	if err := os.WriteFile(entry, []byte("schema \"main\"\n\nimport \"./imp.yammm\" as i\n\ntype T {\n    id String primary\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	res := loadWithWatchdog(t, func() diag.Result {
		_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
			return schema.Load(t.Context(), entry, schema.WithModuleRoot(dir), schema.WithWarnings(warn))
		})
		return res
	})
	if diagtest.Err(res) == nil {
		t.Fatal("a socket in place of an import must not load")
	}
	if !strings.Contains(diagtest.Err(res).Error(), "not a regular file") {
		t.Errorf("the refusal should name the file kind; got %v", res)
	}
}
