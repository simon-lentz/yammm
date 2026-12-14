//go:build unix && !aix && !solaris

package schema_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

func TestLoad_RefusesAModuleRootItCannotOpenAsADirectory(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for name, content := range map[string]string{
		"solo.yammm":    soloSchema,
		"main.yammm":    importingSchema,
		"lib/dep.yammm": depSchema,
	} {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	fifo := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	notDir := syscall.ENOTDIR.Error()
	type rootCase struct{ root, cause string }
	roots := map[string]rootCase{"a FIFO": {fifo, notDir}, "a device": {os.DevNull, notDir}}
	if os.Geteuid() != 0 {
		locked := filepath.Join(dir, "locked")
		if err := os.Mkdir(locked, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(locked, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := os.Chmod(locked, 0o700); err != nil { //nolint:gosec // restoring the test's own directory so TempDir can remove it
				t.Error(err)
			}
		})
		roots["a directory it cannot open"] = rootCase{locked, syscall.EACCES.Error()}
	}
	if notUTF8 := filepath.Join(dir, "d\xff"); os.Mkdir(notUTF8, 0o750) == nil {
		if entries, err := os.ReadDir(dir); err == nil && holdsEntry(entries, "d\xff") {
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
					t.Fatalf("Load under module root %s did not return", c.root)
				}
			})
		}
	}
}

func holdsEntry(entries []os.DirEntry, name string) bool {
	for _, e := range entries {
		if e.Name() == name {
			return true
		}
	}
	return false
}

// Opening a FIFO waits for a writer, so the load must refuse the root without blocking.
func TestLoadSourcesWithEntry_AFIFORootNeverBlocks(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	fifo := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	entry := filepath.Join(dir, "main.yammm")
	sources := map[string][]byte{entry: []byte(importingSchema)}
	done := make(chan diag.Result, 1)
	go func() {
		_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
			return schema.LoadSourcesWithEntry(context.Background(), sources, entry, schema.WithModuleRoot(fifo), schema.WithWarnings(warn))
		})
		done <- res
	}()
	select {
	case res := <-done:
		wantCounts(t, res, map[diag.Code]int{diag.E_LOAD_IO_FAILURE: 1})
		for issue := range res.Issues() {
			if issue.Severity() != diag.Fatal || !strings.Contains(issue.Message(), "invalid module root") {
				t.Errorf("got %v %q; want a Fatal refusing the module root", issue.Severity(), issue.Message())
			}
		}
	case <-time.After(30 * time.Second):
		t.Fatal("LoadSourcesWithEntry under a FIFO root did not return")
	}
}

// x/link/../f names the directory x/f, though the link's target holds a regular file of that name beside it.
func TestLoadSourcesWithEntry_JudgesARootAfterTheDotDotTextRule(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for _, d := range []string{"x/f", "y/z"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "y", "f"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "y", "z"), filepath.Join(dir, "x", "link")); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(dir, "x", "link") + string(filepath.Separator) + ".." + string(filepath.Separator) + "f"
	_, err := schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{
		"main.yammm": []byte("schema \"main\"\n\ntype T { id String primary }\n"),
	}, "main.yammm", schema.WithModuleRoot(root))
	if err != nil {
		t.Errorf("the root %q, the directory x/f by the text rule, was refused: %v", root, err)
	}
}
