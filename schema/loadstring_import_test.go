package schema_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/schema"
)

// The file at the import's relative path is in the working directory and nowhere else, so a loader that fell
// back to a working-directory read would find it and load clean.
func TestLoadString_ImportDoesNotReadTheWorkingDirectory(t *testing.T) {
	dir := t.TempDir()
	const imported = "shared.yammm"
	// A relative path reaches findImport, and a bare name is refused a tier earlier as module-style.
	const importSpec = "./" + imported
	if err := os.WriteFile(filepath.Join(dir, imported), []byte(`schema "shared"

type Shared {
	id String primary
}
`), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	t.Chdir(dir)

	// With an empty module root and no synthetic root, only the in-memory set can answer, and it holds the
	// entry file alone.
	sources := map[string][]byte{"main.yammm": []byte(`schema "main"

import "` + importSpec + `"

type Main {
	id String primary
}
`)}
	_, res := schema.LoadSourcesWithEntry(t.Context(), sources, "main.yammm")
	if res == nil {
		t.Fatal("the import resolved with no module root in play: the working directory was read")
	}
	if got := res.Error(); !strings.Contains(got, "not among the pre-registered sources, and no module root is in play") {
		t.Errorf("want findImport's no-module-root refusal; got %v", got)
	}
}
