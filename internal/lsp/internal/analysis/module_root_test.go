package analysis

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/simon-lentz/yammm/internal/moduleroot"
)

// The snapshot's root is the root the loader resolved, whatever spelling the
// operator typed — a link, a ".." element — so the hover's relative paths read
// against the spelling the identities share.
func TestAnalyze_TheSnapshotsRootIsTheLoadersSpelling(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	root := filepath.Join(base, "real")
	if err := os.MkdirAll(filepath.Join(root, "lib"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, moduleroot.Marker), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	typed := root
	if link := filepath.Join(base, "link"); os.Symlink(root, link) == nil {
		typed = link
	}
	typed = filepath.Join(typed, "lib") + string(filepath.Separator) + ".."

	want, found, err := moduleroot.Find(filepath.Join(root, "lib"))
	if err != nil || !found {
		t.Fatalf("moduleroot.Find = (%q, %v, %v)", want, found, err)
	}
	entry := filepath.Join(root, "main.yammm")
	snap, err := analyzePaths(t.Context(), t, NewAnalyzer(nil), entry, map[string][]byte{entry: []byte("schema \"main\"\n")}, typed, true)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Root != want {
		t.Errorf("Analyze under the root %q holds the root %q, want the loader's %q", typed, snap.Root, want)
	}
}
