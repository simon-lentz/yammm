//go:build unix && !aix && !solaris

package snapshot_test

import (
	"cmp"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"time"

	"github.com/simon-lentz/yammm/snapshot"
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
			if err := c.before(b); err != nil {
				t.Fatal(err)
			}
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
				t.Fatal("the scan waits for a writer")
			}
			if want := []string{"a.ys", "c.ys"}; scanErr != nil || !slices.Equal(names, want) {
				t.Errorf("the scan yields %q beside %v, want %q", names, scanErr, want)
			}
		})
	}
}

// An open of the link's target would release the writer, and its write would fail once the scan closed it.
func TestScanDir_LeavesTheWriterOfALinkedFIFOWaiting(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	fifo := filepath.Join(dir, "fifo")
	if err := cmp.Or(syscall.Mkfifo(fifo, 0o600), os.Symlink(fifo, filepath.Join(dir, "a.ys"))); err != nil {
		t.Fatal(err)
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
		if entries, err := collectScanDir(t.Context(), dir); err != nil || len(entries) != 0 {
			t.Errorf("the scan yields %v beside %v, want nothing", entries, err)
		}
	}
	select {
	case err := <-opened:
		t.Errorf("the scan released the writer, whose open and close gave %v", err)
	default:
		r, err := os.Open(fifo)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		if err := <-opened; err != nil {
			t.Error(err)
		}
	}
}
