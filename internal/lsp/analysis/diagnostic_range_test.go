package analysis

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/simon-lentz/yammm/internal/yammmtest"
)

// rangeLine is line 5 of the fixture. Its regex literal does not compile, and the diagnostic starts at the
// literal:
//
//	! "🎉日🎉日🎉日" title =~ /(/
//	                         ^24   UTF-16 units
//	                         ^36   bytes
//	                         ^21   runes
const rangeLine = "\t! \"🎉日🎉日🎉日\" title =~ /(/"

// rangeSource is the fixture both range tests analyze.
const rangeSource = "schema \"ranges\"\n" +
	"\n" +
	"type Doc {\n" +
	"\tid String primary\n" +
	"\ttitle String\n" +
	rangeLine + "\n" +
	"}\n"

// wantDiagnosticStarts holds the fixture's diagnostic columns in UTF-16 units.
var wantDiagnosticStarts = []uint32{24}

// The parser reports byte offsets and rune columns, and hover and go-to-definition convert only symbol spans.
func TestAnalyze_DiagnosticRangesConvertFromParseSpans(t *testing.T) {
	t.Parallel()

	const src = rangeSource

	dir := t.TempDir()
	path := filepath.Join(dir, "main.yammm")
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatalf("write fixture: %v", err)
	}

	// A failing load still returns its snapshot.
	a := NewAnalyzer(slog.New(slog.NewTextHandler(io.Discard, nil)))
	snap, _ := analyzePaths(t.Context(), t, a, path, map[string][]byte{path: []byte(src)}, dir, true)
	if snap == nil {
		t.Fatal("analyze returned no snapshot")
	}
	if len(snap.LSPDiagnostics) == 0 {
		t.Fatal("the fixture reports no diagnostics, so nothing is converted")
	}

	lines := strings.Split(src, "\n")
	var starts []uint32
	for _, ud := range snap.LSPDiagnostics {
		start, end := ud.Diagnostic.Range.Start, ud.Diagnostic.Range.End
		if int(start.Line) >= len(lines) {
			t.Errorf("range starts on line %d, past the %d-line source", start.Line, len(lines))
			continue
		}
		line := lines[start.Line]
		if want := len(utf16.Encode([]rune(line))); int(start.Character) > want {
			t.Errorf("range starts at character %d, past the %d units on line %d (%q)",
				start.Character, want, start.Line, line)
		}
		if end.Line == start.Line && end.Character < start.Character {
			t.Errorf("range is inverted: %d..%d", start.Character, end.Character)
		}
		starts = append(starts, start.Character)
	}
	if !slices.Equal(starts, wantDiagnosticStarts) {
		t.Errorf("starts = %v, want %v", starts, wantDiagnosticStarts)
	}
}

// The workspace path is not resolved first, so the analysis meets the symlinked path the client sent.
func TestAnalyze_DiagnosticRangesConvertAcrossSymlinkedPaths(t *testing.T) {
	t.Parallel()

	const src = rangeSource

	// Spell the base as the filesystem lists it, so the symlink below is the only indirection.
	base, err := yammmtest.DiskSpelling(t.TempDir())
	if err != nil {
		t.Fatalf("spell temp base: %v", err)
	}
	realDir := filepath.Join(base, "real")
	if err := os.MkdirAll(realDir, 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	linkDir := filepath.Join(base, "link")
	if err := os.Symlink(realDir, linkDir); err != nil {
		t.Skipf("symlinks not supported: %v", err)
	}

	path := filepath.Join(linkDir, "main.yammm")
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatalf("write fixture: %v", err)
	}

	a := NewAnalyzer(slog.New(slog.NewTextHandler(io.Discard, nil)))
	snap, _ := analyzePaths(t.Context(), t, a, path, map[string][]byte{path: []byte(src)}, linkDir, true)
	if snap == nil {
		t.Fatal("analyze returned no snapshot")
	}
	if len(snap.LSPDiagnostics) == 0 {
		t.Fatal("the fixture reports no diagnostics, so nothing is converted")
	}
	var starts []uint32
	for _, ud := range snap.LSPDiagnostics {
		starts = append(starts, ud.Diagnostic.Range.Start.Character)
	}
	if !slices.Equal(starts, wantDiagnosticStarts) {
		t.Errorf("starts = %v, want %v", starts, wantDiagnosticStarts)
	}
}

// The fixture proves nothing unless its three column counts disagree.
func TestAnalyze_DiagnosticRangeFixtureDistinguishesItsCounts(t *testing.T) {
	t.Parallel()

	line := rangeLine
	bytes := len(line)
	runes := utf8.RuneCountInString(line)
	units := len(utf16.Encode([]rune(line)))

	if bytes == runes || runes == units || bytes == units {
		t.Errorf("bytes=%d runes=%d utf16=%d; the fixture must distinguish all three",
			bytes, runes, units)
	}
}
