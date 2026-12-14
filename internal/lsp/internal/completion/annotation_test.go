package completion

import (
	"slices"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/internal/annotation"
	"github.com/simon-lentz/yammm/internal/lsp/internal/docstate"
	"github.com/simon-lentz/yammm/internal/lsp/internal/protocol"
	"github.com/simon-lentz/yammm/internal/lsp/internal/testutil"
)

func annDoc(text string) *docstate.Snapshot {
	return &docstate.Snapshot{Text: text}
}

func completionLabels(items []protocol.CompletionItem) []string {
	labels := make([]string, len(items))
	for i, it := range items {
		labels[i] = it.Label
	}
	return labels
}

func TestDetectContext_Annotation(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		text string
		want Context
	}{
		{"property @ start", "schema \"m\"\ntype T {\n\tstate String @", AnnotationName},
		{"property @ midword", "schema \"m\"\ntype T {\n\tstate String @ind", AnnotationName},
		{"type @@ start", "schema \"m\"\ntype T {\n\t@@", AnnotationName},
		{"type @@ midword", "schema \"m\"\ntype T {\n\t@@ind", AnnotationName},
		{"vector args open", "schema \"m\"\ntype T {\n\te Vector[8] @vector(", AnnotationArgs},
		{"vector args midword", "schema \"m\"\ntype T {\n\te Vector[8] @vector(cos", AnnotationArgs},
		{"vector args open with trailing space", "schema \"m\"\ntype T {\n\te Vector[8] @vector( ", AnnotationArgs},
		{"closed args fall through to type body", "schema \"m\"\ntype T {\n\te Vector[8] @vector(cosine)", TypeBody},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			// The cursor sits at the end of the last line.
			lines := strings.Split(tt.text, "\n")
			line := len(lines) - 1
			char := len(lines[line])
			if got, _ := DetectContext(annDoc(tt.text), line, char); got != tt.want {
				t.Errorf("DetectContext(%q) = %v, want %v", tt.text, got, tt.want)
			}
		})
	}
}

func TestDetectContext_AnnotationNotInString(t *testing.T) {
	t.Parallel()
	text := "schema \"m\"\ntype T {\n\temail Pattern[\" @tag"
	lines := strings.Split(text, "\n")
	line := len(lines) - 1
	char := len(lines[line])
	if got, _ := DetectContext(annDoc(text), line, char); got == AnnotationName || got == AnnotationArgs {
		t.Errorf("annotation context must not fire inside a string literal, got %v", got)
	}
}

func TestAnnotationNameCompletions_Property(t *testing.T) {
	t.Parallel()
	labels := completionLabels(AnnotationNameCompletions(annotation.Property))
	for _, want := range []string{"index", "vector", "writeOnce", "fulltext"} {
		if !slices.Contains(labels, want) {
			t.Errorf("property annotation completions missing %q; got %v", want, labels)
		}
	}
}

func TestAnnotationNameCompletions_Type(t *testing.T) {
	t.Parallel()
	labels := completionLabels(AnnotationNameCompletions(annotation.Type))
	for _, want := range []string{"index", "fulltext"} {
		if !slices.Contains(labels, want) {
			t.Errorf("type annotation completions missing %q; got %v", want, labels)
		}
	}
	if slices.Contains(labels, "writeOnce") {
		t.Errorf("type annotation completions should not include property-only writeOnce; got %v", labels)
	}
}

func TestAnnotationArgCompletions_Vector(t *testing.T) {
	t.Parallel()
	labels := completionLabels(AnnotationArgCompletions(annotation.Property, "vector"))
	for _, want := range []string{"cosine", "euclidean"} {
		if !slices.Contains(labels, want) {
			t.Errorf("@vector arg completions missing %q; got %v", want, labels)
		}
	}
	if got := AnnotationArgCompletions(annotation.Property, "index"); len(got) != 0 {
		t.Errorf("non-@vector annotation should offer no keyword completions, got %v", completionLabels(got))
	}
}

// The loader refuses @@vector.
func TestComplete_TypePlacedVectorOffersNoKeyword(t *testing.T) {
	t.Parallel()
	for _, text := range []string{
		"schema \"m\"\ntype T {\n\t@@vector(",
		"schema \"m\"\ntype T {\n\t@@vector(eu",
	} {
		lines := strings.Split(text, "\n")
		line := len(lines) - 1
		if got := Complete(nil, annDoc(text), line, len(lines[line]), testutil.DiscardLogger()); len(got) != 0 {
			t.Errorf("Complete at %q offered %v, want nothing", lines[line], completionLabels(got))
		}
	}
}

// annDocWithState returns a snapshot with the per-line brace and block-comment state the server computes on
// every change.
func annDocWithState(text string) *docstate.Snapshot {
	depths, inComment := docstate.ComputeBraceDepths(text)
	return &docstate.Snapshot{
		Text:      text,
		Version:   1,
		LineState: &docstate.LineState{Version: 1, BraceDepth: depths, InBlockComment: inComment},
	}
}

// The current line alone reads clean, so the detector must use the block-comment state carried into the line.
func TestDetectContext_AnnotationNotInMultiLineComment(t *testing.T) {
	t.Parallel()
	text := "schema \"m\"\ntype T {\n\t/* notes\n\t   @ind"
	lines := strings.Split(text, "\n")
	line := len(lines) - 1
	char := len(lines[line])
	if got, _ := DetectContext(annDocWithState(text), line, char); got == AnnotationName || got == AnnotationArgs {
		t.Errorf("annotation context must not fire inside a block comment, got %v", got)
	}
}

// An annotation needs no whitespace before it: `state String@index` loads clean. Anchoring on whitespace
// would also read two adjacent annotations as one name.
func TestDetectContext_AnnotationWithoutLeadingWhitespace(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		text      string
		want      Context
		wantName  string
		wantPlace annotation.Placement
	}{
		{
			"property annotation flush against the datatype",
			"schema \"m\"\ntype T {\n\tstate String@ind",
			AnnotationName, "ind", annotation.Property,
		},
		{
			"argument list flush against the datatype",
			"schema \"m\"\ntype T {\n\te Vector[8]@vector(cos",
			AnnotationArgs, "vector", annotation.Property,
		},
		{
			"second of two adjacent annotations",
			"schema \"m\"\ntype T {\n\tstate String @index@vector(cos",
			AnnotationArgs, "vector", annotation.Property,
		},
		{
			"type annotation flush against the datatype keeps its placement",
			"schema \"m\"\ntype T {\n\tstate String@@ind",
			AnnotationName, "ind", annotation.Type,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			lines := strings.Split(tt.text, "\n")
			line := len(lines) - 1
			char := len(lines[line])
			got, ann := DetectContext(annDoc(tt.text), line, char)
			if got != tt.want {
				t.Errorf("DetectContext(%q) = %v, want %v", lines[line], got, tt.want)
			}
			if ann.name != tt.wantName {
				t.Errorf("annotation name = %q, want %q", ann.name, tt.wantName)
			}
			if ann.placement != tt.wantPlace {
				t.Errorf("annotation placement = %v, want %v", ann.placement, tt.wantPlace)
			}
		})
	}
}

// An email pattern in an invariant holds an '@'.
func TestDetectContext_AnnotationNotInRegex(t *testing.T) {
	t.Parallel()
	text := "schema \"m\"\ntype T {\n\t! \"bad\" email =~ /^[a-z]+@example[.]com$/"
	lines := strings.Split(text, "\n")
	line := len(lines) - 1
	char := len(lines[line])
	if got, _ := DetectContext(annDoc(text), line, char); got == AnnotationName || got == AnnotationArgs {
		t.Errorf("annotation context must not fire inside a regex literal, got %v", got)
	}
}

// A slash with no partner on the line is the division operator.
func TestDetectContext_AnnotationAfterDivisionSlash(t *testing.T) {
	t.Parallel()
	text := "schema \"m\"\ntype T {\n\tratio Float\n\tstate String @ind"
	lines := strings.Split(text, "\n")
	line := len(lines) - 1
	char := len(lines[line])
	if got, _ := DetectContext(annDoc(text), line, char); got != AnnotationName {
		t.Errorf("annotation head after ordinary text should still fire, got %v", got)
	}
}

// The parentheses appear only for an annotation that takes arguments, with the cursor inside.
func TestAnnotationNameCompletions_ItemsCarryTheEntry(t *testing.T) {
	t.Parallel()
	type item struct{ label, detail, sort, insert string }
	read := func(items []protocol.CompletionItem) []item {
		var out []item
		for _, it := range items {
			var insert string
			if it.InsertText != nil {
				insert = *it.InsertText
				if it.InsertTextFormat == nil || *it.InsertTextFormat != protocol.InsertTextFormatSnippet {
					t.Errorf("%s inserts %q but not as a snippet", it.Label, insert)
				}
			}
			if it.Kind == nil || *it.Kind != protocol.CompletionItemKindKeyword {
				t.Errorf("%s is not a keyword item", it.Label)
			}
			out = append(out, item{it.Label, *it.Detail, *it.SortText, insert})
		}
		return out
	}
	if got, want := read(AnnotationNameCompletions(annotation.Property)), []item{
		{"fulltext", "Single-property fulltext index on a text property (String, Pattern, or Enum).", "0_fulltext", ""},
		{"index", "Single-property range index on a scalar property.", "0_index", ""},
		{"vector", "Approximate-nearest-neighbour vector index on a Vector property.", "0_vector", "vector($1)"},
		{"writeOnce", "Marks a property immutable after node creation (set on create only).", "0_writeOnce", ""},
	}; !slices.Equal(got, want) {
		t.Errorf("property items %+v\nwant %+v", got, want)
	}
	if got, want := read(AnnotationNameCompletions(annotation.Type)), []item{
		{"fulltext", "Fulltext index over one or more text properties, scored across fields.", "0_fulltext", "fulltext($1)"},
		{"index", "Composite range index over ordered scalar properties.", "0_index", "index($1)"},
	}; !slices.Equal(got, want) {
		t.Errorf("type items %+v\nwant %+v", got, want)
	}
}
