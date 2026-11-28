package hover

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/internal/lsp/internal/analysis"
	"github.com/simon-lentz/yammm/internal/lsp/internal/lsputil"
	"github.com/simon-lentz/yammm/internal/lsp/internal/markdown"
	"github.com/simon-lentz/yammm/internal/lsp/internal/symbols"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/schema"
)

// A type in a markdown block names the markdown document as its source: the
// block is no file, and its key under the synthetic root names none.
func TestBuildHover_ATypeInABlockNamesItsDocument(t *testing.T) {
	t.Parallel()
	path := yammmtest.HostAbs("/p/doc.md")
	id, key := markdown.VirtualSourceID(0)
	doc := analysis.Document{URI: lsputil.PathToURI(path), ID: id, Key: key, Text: []byte("schema \"b\"\n\ntype A {\n\tid String primary\n}\n")}
	snap, err := analysis.NewAnalyzer(nil).Analyze(t.Context(), doc, []analysis.Document{doc},
		analysis.Load{SyntheticRoot: markdown.SyntheticRoot, NoImports: true})
	if err != nil || snap.Schema.IsZero() {
		t.Fatalf("the block does not load: %v %v", err, snap.Result)
	}
	sym := snap.FindSymbolByName(snap.EntrySourceID, "A", symbols.SymbolType)
	if sym == nil {
		t.Fatal("no symbol A")
	}
	h, err := BuildHoverForSymbolWithRange(sym, snap, nil)
	if err != nil || h == nil {
		t.Fatalf("no hover: %v", err)
	}
	content := h.Contents.Value
	if want := "- Source: `" + filepath.ToSlash(path) + "`\n"; !strings.Contains(content, want) {
		t.Errorf("the block's hover %q does not hold %q", content, want)
	}
}

// A type's Source line is one code span whatever its file's name holds.
func TestRenderSymbol_ASourceLineIsOneCodeSpan(t *testing.T) {
	t.Parallel()
	root := yammmtest.HostAbs("/test")
	entry := filepath.Join(root, "a`b.yammm")
	s, err := schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{entry: []byte("schema \"ab\"\n\ntype T {\n\tid String primary\n}\n")}, entry, schema.WithModuleRoot(root))
	if err != nil {
		t.Fatalf("load: %s", err)
	}
	typ, ok := s.Type("T")
	if !ok {
		t.Fatal("no type T")
	}
	sym := &symbols.Symbol{Name: "T", Kind: symbols.SymbolType, SourceID: s.SourceID(), Data: typ}
	got := RenderSymbol(sym, relativeSourcePath(sym.SourceID, root))
	if want := "- Source: ``./a`b.yammm``\n"; !strings.Contains(got, want) {
		t.Errorf("RenderSymbol = %q, want it to hold %q", got, want)
	}
}
