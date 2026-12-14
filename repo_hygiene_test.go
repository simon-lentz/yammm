package yammm_test

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/mod/zip"

	"github.com/simon-lentz/yammm/internal/gittree"
)

func trackedTree(t *testing.T) []string {
	t.Helper()
	files, err := gittree.Files(".")
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// A marker at the repository root would widen every fixture load's import sandbox to the whole checkout, and
// a wider sandbox fails nothing.
func TestRepository_TracksNoModuleRootMarker(t *testing.T) {
	t.Parallel()

	for _, path := range trackedTree(t) {
		if filepath.Base(path) != "yammm.mod" {
			continue
		}
		if slices.Contains(strings.Split(filepath.ToSlash(path), "/"), "testdata") {
			continue
		}
		t.Errorf("%s is tracked: a module-root marker outside testdata widens every fixture load's sandbox", path)
	}
}

// A test reading a file the module zip leaves out fails from the module cache, or passes with nothing to
// read.
func TestRepository_ModuleZipHoldsEveryTrackedFile(t *testing.T) {
	t.Parallel()

	var files []zip.File
	for _, path := range trackedTree(t) {
		if _, err := os.Lstat(filepath.FromSlash(path)); errors.Is(err, fs.ErrNotExist) {
			// The index still lists a file the working tree has deleted.
			continue
		}
		files = append(files, trackedFile(path))
	}
	checked, err := zip.CheckFiles(files)
	for _, f := range checked.Omitted {
		t.Errorf("%s is tracked, and the module zip leaves it out: %v", f.Path, f.Err)
	}
	for _, f := range checked.Invalid {
		t.Errorf("%s is tracked, and the module zip refuses it: %v", f.Path, f.Err)
	}
	if err != nil && len(checked.Omitted) == 0 && len(checked.Invalid) == 0 {
		t.Errorf("the tracked tree is not a valid module zip: %v", err)
	}
	if len(checked.Valid) == 0 {
		t.Error("the module zip would hold no tracked file")
	}
}

type trackedFile string

func (f trackedFile) Path() string { return string(f) }

func (f trackedFile) Lstat() (os.FileInfo, error) { return os.Lstat(filepath.FromSlash(string(f))) }

func (f trackedFile) Open() (io.ReadCloser, error) { return os.Open(filepath.FromSlash(string(f))) }
