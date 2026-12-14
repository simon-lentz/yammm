package schema_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/schema"
)

func writeSchemaDir(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		full := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	return dir
}

const importEntry = `schema "app"

import "./parts" as parts

type Widget {
    id String primary
}
`

const importedPart = `schema "parts"

type Part {
    id String primary
}
`

// A bare candidate would compile a file literally named "parts", of any content, against the extension rule
// docs/SPEC.md states.
func TestImportFile_ExtensionlessFileIsNotAnImport(t *testing.T) {
	dir := writeSchemaDir(t, map[string]string{
		"entry.yammm": importEntry,
		"parts":       importedPart,
	})

	_, err := schema.Load(t.Context(), filepath.Join(dir, "entry.yammm"))
	if err == nil {
		t.Fatal("a file named \"parts\" resolved an import written as \"./parts\"")
	}
}

func TestImportFile_SuffixedFileStillResolves(t *testing.T) {
	dir := writeSchemaDir(t, map[string]string{
		"entry.yammm": importEntry,
		"parts.yammm": importedPart,
	})

	if _, err := schema.Load(t.Context(), filepath.Join(dir, "entry.yammm")); err != nil {
		t.Errorf("an extensionless import did not resolve its .yammm file: %s", err)
	}
}

func TestImportFile_ExplicitSuffixIsUnchanged(t *testing.T) {
	dir := writeSchemaDir(t, map[string]string{
		"entry.yammm": strings.Replace(importEntry, `"./parts"`, `"./parts.yammm"`, 1),
		"parts.yammm": importedPart,
	})

	if _, err := schema.Load(t.Context(), filepath.Join(dir, "entry.yammm")); err != nil {
		t.Errorf("an explicit .yammm import did not resolve: %s", err)
	}
}
