package analysis

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/simon-lentz/yammm/schema"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/lsp/symbols"
	"github.com/simon-lentz/yammm/internal/moduleroot"
)

// The operator's spelling can hold a link or a ".." element, and the hover's relative paths need the spelling
// the identities share.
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

// An explicit root is opened before any source is read, so one that is not on disk fails the load though the
// entry imports nothing.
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
		if issue.Severity() == diag.Fatal && issue.Code() == schema.E_LOAD_IO_FAILURE {
			return
		}
	}
	t.Errorf("an absent root given with no origin loaded: %v", snap.Result)
}

// A load refused before it reads the entry still indexes the entry's text, so its outline survives.
func TestAnalyze_ALoadRefusedBeforeItReadsTheEntryIndexesItsText(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	entry := filepath.Join(base, "main.yammm")
	text := "schema \"main\"\n\ntype A {\n\tid String primary\n}\n"
	snap, err := analyzePaths(t.Context(), t, NewAnalyzer(nil), entry, map[string][]byte{entry: []byte(text)},
		filepath.Join(base, "absent"), true)
	if err == nil {
		t.Fatal("an absent root loaded")
	}
	idx := snap.SymbolIndexAt(snap.EntrySourceID)
	if idx == nil || !slices.ContainsFunc(idx.Symbols, func(s symbols.Symbol) bool { return s.Name == "A" }) {
		t.Errorf("the refused load's entry has no outline: %v", idx)
	}
}
