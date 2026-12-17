package snapshot_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/simon-lentz/yammm/snapshot"
)

func TestScanDir_PopulatesFileSize(t *testing.T) {
	dir := t.TempDir()
	seedValidYS(t, filepath.Join(dir, "a.ys"))
	seedValidYS(t, filepath.Join(dir, "b.ys"))

	var seen int
	for entry, err := range snapshot.ScanDir(t.Context(), dir) {
		if err != nil {
			t.Fatalf("ScanDir: %v", err)
		}
		seen++
		info, statErr := os.Stat(entry.Path)
		if statErr != nil {
			t.Fatalf("stat %s: %v", entry.Path, statErr)
		}
		if info.Size() == 0 {
			t.Fatalf("fixture %s is empty, so this asserts nothing", entry.Path)
		}
		if entry.FileSize != info.Size() {
			t.Errorf("%s: ScanEntry.FileSize = %d, want %d", entry.Name, entry.FileSize, info.Size())
		}
		if entry.Header == nil {
			t.Fatalf("%s: header is nil on a valid fixture", entry.Name)
		}
	}
	if seen != 2 {
		t.Errorf("scanned %d entries, want 2", seen)
	}
}

func TestScanDir_PopulatesFileSizeForACorruptEntry(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "corrupt.ys")
	seedCorruptYS(t, path)

	var seen int
	for entry, err := range snapshot.ScanDir(t.Context(), dir) {
		if err != nil {
			t.Fatalf("ScanDir: %v", err)
		}
		seen++
		if entry.Err == nil {
			t.Fatal("the corrupt fixture parsed cleanly, so this asserts nothing")
		}
		if entry.Header != nil {
			t.Error("Header is non-nil on an error-severity entry")
		}
		info, statErr := os.Stat(path)
		if statErr != nil {
			t.Fatalf("stat: %v", statErr)
		}
		if entry.FileSize != info.Size() {
			t.Errorf("ScanEntry.FileSize = %d, want %d", entry.FileSize, info.Size())
		}
	}
	if seen != 1 {
		t.Errorf("scanned %d entries, want 1", seen)
	}
}

// os.ReadDir reports the link as a symlink, and os.Open of the directory succeeds.
func TestScanDir_SkipsASymlinkToADirectory(t *testing.T) {
	dir := t.TempDir()
	seedValidYS(t, filepath.Join(dir, "real.ys"))

	target := filepath.Join(dir, "subdir")
	if err := os.Mkdir(target, 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.Symlink(target, filepath.Join(dir, "link.ys")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	var names []string
	for entry, err := range snapshot.ScanDir(t.Context(), dir) {
		if err != nil {
			t.Fatalf("ScanDir: %v", err)
		}
		names = append(names, entry.Name)
	}
	if len(names) != 1 || names[0] != "real.ys" {
		t.Errorf("scanned %v, want only [real.ys]", names)
	}
}

func TestScanDir_FollowsASymlinkToARegularFile(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target.dat")
	seedValidYS(t, target)
	if err := os.Symlink(target, filepath.Join(dir, "link.ys")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	var seen int
	for entry, err := range snapshot.ScanDir(t.Context(), dir) {
		if err != nil {
			t.Fatalf("ScanDir: %v", err)
		}
		seen++
		if entry.Name != "link.ys" {
			t.Errorf("scanned %q, want link.ys", entry.Name)
		}
		if entry.Err != nil {
			t.Errorf("link.ys reported errors: %v", entry.Err)
		}
		// f.Stat answers for the link's target, the file that was read.
		info, err := os.Stat(target)
		if err != nil {
			t.Fatalf("stat: %v", err)
		}
		if entry.FileSize != info.Size() {
			t.Errorf("FileSize = %d, want the target's %d", entry.FileSize, info.Size())
		}
	}
	if seen != 1 {
		t.Errorf("scanned %d entries, want 1", seen)
	}
}

func TestScanDir_BrokenSymlinkStillYieldsAnIOEntry(t *testing.T) {
	dir := t.TempDir()
	if err := os.Symlink(filepath.Join(dir, "nothing-here"), filepath.Join(dir, "broken.ys")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	var seen int
	for entry, err := range snapshot.ScanDir(t.Context(), dir) {
		if err != nil {
			t.Fatalf("ScanDir: %v", err)
		}
		seen++
		if entry.Err == nil {
			t.Errorf("broken.ys reported no error")
		}
		if entry.FileSize != 0 {
			t.Errorf("FileSize = %d on an unopenable file, want 0", entry.FileSize)
		}
	}
	if seen != 1 {
		t.Errorf("scanned %d entries, want 1", seen)
	}
}
