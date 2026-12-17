package snapshot_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/snapshot"
)

// detailOf returns the named detail of the first issue carrying code.
func detailOf(res diag.Result, code diag.Code, key string) (string, bool) {
	for issue := range res.Issues() {
		if issue.Code() != code {
			continue
		}
		for _, d := range issue.Details() {
			if d.Key == key {
				return d.Value, true
			}
		}
	}
	return "", false
}

// A broken symbolic link is admitted by the scan, and its open fails.
func TestScanIODetail_PerFileCarriesTheOSError(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(dir, "broken.ys")
	if err := os.Symlink(filepath.Join(dir, "does-not-exist.ys"), link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	var entries []snapshot.ScanEntry
	for entry, err := range snapshot.ScanDir(t.Context(), dir) {
		if err != nil {
			t.Fatalf("the scan itself failed: %v", err)
		}
		entries = append(entries, entry)
	}
	if len(entries) != 1 {
		t.Fatalf("scanned %d entries, want 1", len(entries))
	}

	res := diagtest.Failures(t, entries[0].Err)
	if _, ok := detailOf(res, diag.E_SNAPSHOT_IO, diag.DetailKeyFilePath); !ok {
		t.Errorf("E_SNAPSHOT_IO carries no %q detail: %s", diag.DetailKeyFilePath, res)
	}

	detail, ok := detailOf(res, diag.E_SNAPSHOT_IO, diag.DetailKeyDetail)
	if !ok {
		t.Fatalf("E_SNAPSHOT_IO carries no %q detail: %s", diag.DetailKeyDetail, res)
	}
	// The error's text differs by host, so the want is the errno a stat of the same link reports.
	_, statErr := os.Stat(link)
	pathErr, ok := errors.AsType[*fs.PathError](statErr)
	if !ok {
		t.Fatalf("following the dangling link returned %v, want a *fs.PathError", statErr)
	}
	if !strings.Contains(detail, "broken.ys") || !strings.Contains(detail, pathErr.Err.Error()) {
		t.Errorf("detail = %q, want the underlying os error %q", detail, pathErr.Err)
	}
}
