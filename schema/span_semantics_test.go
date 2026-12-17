// The spans this package hands to every consumer: offsets are bytes, columns are runes, ends are exclusive,
// and the lexical stream elides nothing. A failure here means a span no longer slices back to the text it
// names, which the LSP's position conversion and every diagnostic renderer rest on.
package schema_test

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"

	"github.com/simon-lentz/yammm/internal/parse"
	"github.com/simon-lentz/yammm/schema"
)

// multibyteSource holds ASCII, two-byte Greek, three-byte kanji and a four-byte emoji. Names stay ASCII,
// since the language admits no others.
const multibyteSource = "schema \"nihongo\"\n" +
	"// αβγ comment 🎉\n" +
	"type Doc = String[1, 10]\n" +
	"type Record {\n" +
	"\tid String primary\n" +
	"\tstatus Enum[\"日\", \"🎉\"]\n" +
	"}\n"

func TestSpans_TokenOffsetsAreBytes(t *testing.T) {
	t.Parallel()
	for _, tok := range parse.Lex(multibyteSource) {
		if got := multibyteSource[tok.Start:tok.End]; got != tok.Value {
			t.Errorf("token %s at [%d,%d) slices to %q, want %q",
				tok.Kind, tok.Start, tok.End, got, tok.Value)
		}
	}
}

// Every token after the wide runes must sit at a byte offset the rune index does not reach, or the test above
// would pass on a byte-blind lexer too.
func TestSpans_ByteOffsetsAreNotRuneIndices(t *testing.T) {
	t.Parallel()
	toks := parse.Lex(multibyteSource)
	last := toks[len(toks)-1]

	runes := utf8.RuneCountInString(multibyteSource[:last.Start])
	if runes >= last.Start {
		t.Errorf("last token starts at byte %d and rune %d; the fixture does not "+
			"distinguish the two, so this file proves nothing", last.Start, runes)
	}
}

func TestSpans_EndIsExclusive(t *testing.T) {
	t.Parallel()
	file, issues := parse.Parse([]byte(multibyteSource), yammmtest.Must(location.NewSourceID("m.yammm")))
	if len(issues) != 0 {
		t.Fatalf("fixture does not parse cleanly: %v", issues)
	}

	span := file.Types[0].Properties[1].Constraint.EnumLits[0].Span
	width := span.End.Offset - span.Start.Offset
	if want := len(`"日"`); width != want {
		t.Errorf("enum-value span width = %d bytes, want %d — End must be exclusive", width, want)
	}
	if got := multibyteSource[span.Start.Offset:span.End.Offset]; got != `"日"` {
		t.Errorf("enum-value span slices to %q, want the quoted value", got)
	}
}

// A three-byte rune precedes the second enum value on its own line, the only shape where the byte and rune
// counts disagree.
func TestSpans_ColumnsCountRunes(t *testing.T) {
	t.Parallel()
	file, issues := parse.Parse([]byte(multibyteSource), yammmtest.Must(location.NewSourceID("m.yammm")))
	if len(issues) != 0 {
		t.Fatalf("fixture does not parse cleanly: %v", issues)
	}

	var status *parse.Property
	for _, decl := range file.Types {
		for _, prop := range decl.Properties {
			if prop.Name == "status" {
				status = prop
			}
		}
	}
	if status == nil || status.Constraint == nil || len(status.Constraint.EnumLits) != 2 {
		t.Fatal("the two-value enum property did not parse")
	}

	span := status.Constraint.EnumLits[1].Span
	line := lineOf(multibyteSource, span.Start.Line)
	byteInLine := strings.Index(line, `"🎉"`)
	wantColumn := utf8.RuneCountInString(line[:byteInLine]) + 1

	if span.Start.Column != wantColumn {
		t.Errorf("column = %d, want %d (runes, not bytes)", span.Start.Column, wantColumn)
	}
	if wantColumn == byteInLine+1 {
		t.Errorf("rune column %d equals the byte column; the fixture does not "+
			"distinguish the two, so this test proves nothing", wantColumn)
	}
}

// A formatter reads whitespace and comments from the lexical stream, since the node tree does not carry them.
func TestSpans_LexElidesNothing(t *testing.T) {
	t.Parallel()
	seen := make(map[string]bool)
	for _, tok := range parse.Lex(multibyteSource) {
		seen[tok.Kind] = true
	}
	for _, kind := range []string{"WS", "SL_COMMENT", "STRING", "UC_WORD", "LC_WORD"} {
		if !seen[kind] {
			t.Errorf("Lex elided %s; the un-elided stream must carry it", kind)
		}
	}
	if seen["EOF"] {
		t.Error("Lex returned an EOF token; the stream ends without one")
	}
}

// The newline belongs to the whitespace that follows, so a formatter can re-indent without eating it.
func TestSpans_LineCommentExcludesItsNewline(t *testing.T) {
	t.Parallel()
	var found bool
	for _, tok := range parse.Lex(multibyteSource) {
		if tok.Kind != "SL_COMMENT" {
			continue
		}
		found = true
		if strings.ContainsAny(tok.Value, "\r\n") {
			t.Errorf("SL_COMMENT %q contains a line break", tok.Value)
		}
	}
	if !found {
		t.Fatal("fixture carries no line comment")
	}
}

// The LSP converts the byte offset to an editor range.
func TestSpans_DiagnosticSpansSliceBackToSource(t *testing.T) {
	t.Parallel()
	src := multibyteSource + "type Broken {\n\tx Vector[0]\n}\n"
	_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadString(context.Background(), src, "m.yammm", schema.WithWarnings(warn))
	})

	var checked int
	for iss := range res.Issues() {
		span := iss.Span()
		if span.IsZero() {
			continue
		}
		if !span.Start.IsValid() {
			t.Errorf("%s span has no byte offset: %v", iss.Code(), span)
			continue
		}
		if span.Start.Offset < 0 || span.End.Offset > len(src) || span.End.Offset < span.Start.Offset {
			t.Errorf("%s span [%d,%d) is out of range for a %d-byte source",
				iss.Code(), span.Start.Offset, span.End.Offset, len(src))
			continue
		}
		if !utf8.ValidString(src[span.Start.Offset:span.End.Offset]) {
			t.Errorf("%s span [%d,%d) splits a rune", iss.Code(), span.Start.Offset, span.End.Offset)
		}
		checked++
	}
	if checked == 0 {
		t.Fatal("no span-bearing diagnostic to check")
	}
}

func lineOf(src string, line int) string {
	lines := strings.Split(src, "\n")
	if line < 1 || line > len(lines) {
		return ""
	}
	return lines[line-1]
}
