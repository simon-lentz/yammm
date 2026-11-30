package snapshot

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/internal/hostpath"
)

// TestCreateStaging_NameKeepsTheExtensionBeforeTmpSuffix pins the staging
// name's shape: beside path, the stem, a token, then the extension and
// TmpSuffix. A sweep keyed on ".ys"+TmpSuffix still recognizes a crashed
// write's residue, and no two writers share a name.
func TestCreateStaging_NameKeepsTheExtensionBeforeTmpSuffix(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for _, base := range []string{"snap.ys", "a.b.ys", "noext"} {
		path := filepath.Join(dir, base)
		ext := filepath.Ext(base)
		stem := strings.TrimSuffix(base, ext)

		first, err := stagingFor(t, path)
		if err != nil {
			t.Fatalf("%s: %v", base, err)
		}
		second, err := stagingFor(t, path)
		if err != nil {
			t.Fatalf("%s: %v", base, err)
		}
		for _, st := range []*hostpath.Staging{first, second} {
			name := st.File.Name()
			if err := st.File.Close(); err != nil {
				t.Fatal(err)
			}
			defer st.Discard()
			got := filepath.Base(name)
			if filepath.Dir(name) != dir {
				t.Errorf("%s: staging file %s is not beside the target", base, name)
			}
			if !strings.HasPrefix(got, stem+".") || !strings.HasSuffix(got, ext+TmpSuffix) {
				t.Errorf("%s: staging name %q is not stem, token, extension and %q", base, got, TmpSuffix)
			}
			if got == base+TmpSuffix {
				t.Errorf("%s: staging name %q is the one every writer shares", base, got)
			}
		}
		if first.File.Name() == second.File.Name() {
			t.Errorf("%s: two writers got one staging file %s", base, first.File.Name())
		}
	}
}

// TestCreateStaging_ModeMatchesOSCreate pins that the staging file, and so the
// committed file, gets the mode os.Create gives under the process umask.
func TestCreateStaging_ModeMatchesOSCreate(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	st, err := stagingFor(t, filepath.Join(dir, "snap.ys"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Discard()
	f := st.File
	ref, err := os.Create(filepath.Join(dir, "reference"))
	if err != nil {
		t.Fatal(err)
	}
	defer ref.Close()

	got, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	want, err := ref.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if got.Mode().Perm() != want.Mode().Perm() {
		t.Errorf("staging mode %v, os.Create gives %v", got.Mode().Perm(), want.Mode().Perm())
	}
}

// stagingFor is createStaging for the element a walk from path reaches.
func stagingFor(t *testing.T, path string) (*hostpath.Staging, error) {
	t.Helper()
	walk, err := hostpath.WalkLinks(path)
	if err != nil {
		return nil, err
	}
	return createStaging(walk)
}
