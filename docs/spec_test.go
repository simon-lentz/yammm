package docs_test

import (
	"testing"

	"github.com/simon-lentz/yammm/internal/mdsnippet"
)

// Loading is opt-in by the yammm-schema fence tag: most of SPEC.md's examples are fragments that only parse.

const specFile = "SPEC.md"

func specBlocks(t *testing.T) []mdsnippet.Block {
	t.Helper()
	blocks, err := mdsnippet.ExtractFiles(specFile)
	if err != nil {
		t.Fatalf("extracting blocks: %v", err)
	}
	if len(blocks) == 0 {
		t.Fatalf("no yammm code blocks found in %s", specFile)
	}
	return blocks
}

func TestSpecExamples(t *testing.T) {
	t.Parallel()
	checked := mdsnippet.AssertParses(t, specBlocks(t))
	if checked == 0 {
		t.Error("no block was parse-checked; this test is asserting nothing")
	}
	t.Logf("parse-checked %d blocks", checked)
}

func TestSpecLoadableExamples(t *testing.T) {
	t.Parallel()
	checked := mdsnippet.AssertLoads(t, specBlocks(t))
	if checked == 0 {
		t.Errorf("no ```%s blocks found; the load gate is asserting nothing", mdsnippet.TagSchema)
	}
	t.Logf("load-checked %d blocks", checked)
}

func TestSpecInvalidExamples(t *testing.T) {
	t.Parallel()
	// SPEC.md need not hold an invalid example, so the count is logged.
	t.Logf("invalid-checked %d blocks", mdsnippet.AssertInvalid(t, specBlocks(t)))
}

func TestSpecDocumentedDiagnostics(t *testing.T) {
	t.Parallel()
	checked := mdsnippet.AssertDocumentedDiagnostics(t, specBlocks(t))
	if checked == 0 {
		t.Error("no example names a diagnostic code in a comment; this test is asserting nothing")
	}
	t.Logf("diagnostic-checked %d blocks", checked)
}
