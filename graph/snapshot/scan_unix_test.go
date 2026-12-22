//go:build unix && !aix && !solaris

package snapshot_test

import (
	"cmp"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/graph/snapshot"
)

// An open that waits for a writer never returns, so each scan runs under a deadline.
func TestScanDir_SkipsAFIFO(t *testing.T) {
	t.Parallel()
	asFIFO := func(path string) error { return syscall.Mkfifo(path, 0o600) }
	asLink := func(path string) error {
		return cmp.Or(syscall.Mkfifo(path+".fifo", 0o600), os.Symlink(path+".fifo", path))
	}
	for name, c := range map[string]struct {
		before func(path string) error // makes b.ys before the scan
		during func(path string) error // runs once the scan has read a.ys
	}{
		"listed":           {before: asFIFO},
		"behind a link":    {before: asLink},
		"renamed in later": {before: func(path string) error { return os.WriteFile(path, nil, 0o600) }, during: func(path string) error { return cmp.Or(os.Remove(path), asFIFO(path)) }},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			b := filepath.Join(dir, "b.ys")
			seedValidYS(t, filepath.Join(dir, "a.ys"))
			seedValidYS(t, filepath.Join(dir, "c.ys"))
			require.NoError(t, c.before(b))
			var names []string
			var scanErr error
			done := make(chan struct{})
			go func() {
				defer close(done)
				for entry, err := range snapshot.ScanDir(t.Context(), dir) {
					scanErr = cmp.Or(scanErr, err, entry.Err)
					names = append(names, entry.Name)
					if entry.Name == "a.ys" && c.during != nil {
						scanErr = cmp.Or(scanErr, c.during(b))
					}
				}
			}()
			select {
			case <-done:
			case <-time.After(time.Minute):
				require.FailNow(t, "the scan waits for a writer")
			}
			require.NoError(t, scanErr)
			assert.Equal(t, []string{"a.ys", "c.ys"}, names)
		})
	}
}

// An open of the FIFO would release the writer, and its write would fail once the scan closed it.
func TestScanDir_LeavesTheWriterOfAFIFOWaiting(t *testing.T) {
	t.Parallel()
	for name, listed := range map[string]string{"listed": "a.ys", "behind a link": "fifo"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			fifo := filepath.Join(dir, listed)
			require.NoError(t, syscall.Mkfifo(fifo, 0o600))
			if listed != "a.ys" {
				require.NoError(t, os.Symlink(fifo, filepath.Join(dir, "a.ys")))
			}
			opened := make(chan error, 1)
			go func() {
				w, err := os.OpenFile(fifo, os.O_WRONLY, 0)
				if err == nil {
					err = w.Close()
				}
				opened <- err
			}()
			// The scans repeat while the writer reaches its open, which nothing reports.
			for end := time.Now().Add(200 * time.Millisecond); time.Now().Before(end); {
				entries, err := collectScanDir(t, t.Context(), dir)
				require.NoError(t, err)
				if !assert.Empty(t, entries) {
					break
				}
			}
			select {
			case err := <-opened:
				assert.Fail(t, "the scan released the writer", "its open and close gave %v", err)
			default:
				r, err := os.Open(fifo)
				require.NoError(t, err)
				defer r.Close()
				assert.NoError(t, <-opened)
			}
		})
	}
}
