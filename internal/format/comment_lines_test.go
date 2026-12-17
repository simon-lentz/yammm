package format

import (
	"strings"
	"testing"
)

// The comment's second line has the shape of a property named is.
const docCommentContinuation = `schema "t"

type T {
	/* Census GEOID: the state FIPS code followed by the county FIPS code. "06037"
	   is Los Angeles County, California. */
	geoid String primary
}
`

func TestSource_DocCommentInteriorIsNotAligned(t *testing.T) {
	t.Parallel()

	got, err := formatText(docCommentContinuation)
	if err != nil {
		t.Fatalf("Source: %v", err)
	}
	if got != docCommentContinuation {
		t.Errorf("a doc-comment interior line was rewritten:\n got %q\nwant %q", got, docCommentContinuation)
	}
}

// The comment's first word is longer than any member name, so a column it set would show.
func TestSource_DocCommentDoesNotSetTheColumnWidth(t *testing.T) {
	t.Parallel()

	input := `schema "t"

type T {
	id String primary
	/* A note on the code. The value
	   identifies Something specific. */
	code String
}
`
	want := `schema "t"

type T {
	id String primary
	/* A note on the code. The value
	   identifies Something specific. */
	code String
}
`
	got, err := formatText(input)
	if err != nil {
		t.Fatalf("Source: %v", err)
	}
	if got != want {
		t.Errorf("members aligned to a comment word:\n got %q\nwant %q", got, want)
	}
}

// The comment spells an Enum.
func TestSource_LongCommentLineIsNotWrapped(t *testing.T) {
	t.Parallel()

	comment := "\t// state Enum[\"pending_review\", \"approved\", \"rejected\", \"needs_revision\", \"escalated\", \"archived\"] was the old shape\n"
	if displayWidth(strings.TrimSuffix(comment, "\n")) <= lineWidthThreshold {
		t.Fatal("fixture comment must exceed the threshold")
	}
	input := "schema \"t\"\n\ntype T {\n" + comment + "\tid String primary\n}\n"

	got, err := formatText(input)
	if err != nil {
		t.Fatalf("Source: %v", err)
	}
	if got != input {
		t.Errorf("a long comment line was wrapped:\n got %q\nwant %q", got, input)
	}
}

// The construct is re-indented and keeps its lines, since folding would move the comment.
func TestSource_CommentInsideMultilineEnumIsKept(t *testing.T) {
	t.Parallel()

	input := `schema "t"

type T {
	id String primary
	state Enum[
		"a",
		// b is retired, see [1
		"c",
	]
}
`
	got, err := formatText(input)
	if err != nil {
		t.Fatalf("Source: %v", err)
	}
	if got != input {
		t.Errorf("an Enum holding a comment was rewritten:\n got %q\nwant %q", got, input)
	}
}

func TestSource_CommentInsideMultilineExtendsIsKept(t *testing.T) {
	t.Parallel()

	input := `schema "t"

abstract type A {
	id String primary
}

abstract type B {
	name String
}

type C extends
	A,
	// B carries the name
	B
{
	code String
}
`
	got, err := formatText(input)
	if err != nil {
		t.Fatalf("Source: %v", err)
	}
	if got != input {
		t.Errorf("an extends list holding a comment was rewritten:\n got %q\nwant %q", got, input)
	}
}

func TestClassifyText(t *testing.T) {
	t.Parallel()

	text := "schema \"t\"\n\n// line comment\n/* head\n   interior\n   tail */\n/* one line */\n\tid String // trailing\n"
	want := []lineClass{
		lineContent, // schema "t"
		lineBlank,   //
		lineComment, // // line comment
		lineComment, // /* head
		lineComment, //    interior
		lineComment, //    tail */
		lineComment, // /* one line */
		lineContent, // id String // trailing
		lineBlank,   // the empty tail after the final newline
	}
	got := recordLines(text)
	if len(got) != len(want) {
		t.Fatalf("recordLines returned %d lines, want %d", len(got), len(want))
	}
	for i, ln := range got {
		if ln.class != want[i] {
			t.Errorf("line %d %q: class = %v, want %v", i, ln.text, ln.class, want[i])
		}
	}
	if joined := joinLines(got); joined != text {
		t.Errorf("joinLines(recordLines(text)) != text:\n got %q\nwant %q", joined, text)
	}
}
