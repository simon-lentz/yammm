package analysis

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/simon-lentz/yammm/diag"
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

// A load given a module root and no origin reads the root as given explicitly,
// as Load.Origin states: the root is opened before any source is read, so a
// root that is not on disk fails the load though the entry imports nothing.
func TestAnalyze_AnEmptyOriginOpensTheRootAtTheStart(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	entry := filepath.Join(base, "main.yammm")
	snap, err := analyzePaths(t.Context(), t, NewAnalyzer(nil), entry, map[string][]byte{entry: []byte("schema \"main\"\n")},
		filepath.Join(base, "absent"), true)
	if err == nil {
		t.Fatalf("an absent root given with no origin loaded: %v", snap.Result)
	}
	for issue := range snap.Result.Issues() {
		if issue.Severity() == diag.Fatal && issue.Code() == diag.E_LOAD_IO_FAILURE {
			return
		}
	}
	t.Errorf("an absent root given with no origin loaded: %v", snap.Result)
}
