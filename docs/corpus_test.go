package docs_test

import (
	"io/fs"
	"path/filepath"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/internal/mdsnippet"
)

// These gates live here and not beside the files they read, since claude-plugin/ ships as a Claude Code
// plugin and holds no Go source.

const (
	readmeFile = "../README.md"
	pluginRoot = "../claude-plugin/skills"
)

// corpusFiles returns README.md and every Markdown file of the plugin's skills tree, in a fixed order.
func corpusFiles(t *testing.T) []string {
	t.Helper()
	files := []string{readmeFile}
	err := filepath.WalkDir(pluginRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(path, ".md") {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walking %s: %v", pluginRoot, err)
	}
	// A shrunken walk would gate one file and pass.
	if len(files) < 10 {
		t.Fatalf("expected the plugin skills tree to contribute many Markdown files, walked %d: %v",
			len(files), files)
	}
	return files
}

func corpusBlocks(t *testing.T) []mdsnippet.Block {
	t.Helper()
	blocks, err := mdsnippet.ExtractFiles(corpusFiles(t)...)
	if err != nil {
		t.Fatalf("extracting blocks: %v", err)
	}
	if len(blocks) == 0 {
		t.Fatal("no yammm code blocks found across README.md and the plugin corpus")
	}
	return blocks
}

func TestCorpusExamples(t *testing.T) {
	t.Parallel()
	checked := mdsnippet.AssertParses(t, corpusBlocks(t))
	if checked == 0 {
		t.Error("no block was parse-checked; this test is asserting nothing")
	}
	t.Logf("parse-checked %d blocks", checked)
}

func TestCorpusLoadableExamples(t *testing.T) {
	t.Parallel()
	checked := mdsnippet.AssertLoads(t, corpusBlocks(t))
	if checked == 0 {
		t.Errorf("no ```%s blocks found; the load gate is asserting nothing", mdsnippet.TagSchema)
	}
	t.Logf("load-checked %d blocks", checked)
}

// TestCorpusInvalidExamples holds each WRONG example to its diagnostic, so a loosened loader cannot leave the
// plugin teaching a valid form as a mistake.
func TestCorpusInvalidExamples(t *testing.T) {
	t.Parallel()
	checked := mdsnippet.AssertInvalid(t, corpusBlocks(t))
	if checked == 0 {
		t.Errorf("no ```%s blocks found; the WRONG-example gate is asserting nothing",
			mdsnippet.TagInvalid)
	}
	t.Logf("invalid-checked %d blocks", checked)
}

// TestCorpusDocumentedDiagnostics logs its count: the corpus names codes in its WRONG examples, which
// [TestCorpusInvalidExamples] judges.
func TestCorpusDocumentedDiagnostics(t *testing.T) {
	t.Parallel()
	t.Logf("diagnostic-checked %d blocks", mdsnippet.AssertDocumentedDiagnostics(t, corpusBlocks(t)))
}
