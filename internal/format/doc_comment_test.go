package format

import (
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/internal/parse"
	"github.com/simon-lentz/yammm/location"
)

// TestFormatDocComment_RewritesOnlyWhatTheDocumentationLeavesOut pins the
// white space a block comment is written with: the shared indentation as one
// block of tabs and spaces, no blank ending a line, and every byte the
// documentation holds as written.
func TestFormatDocComment_RewritesOnlyWhatTheDocumentationLeavesOut(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct{ name, in, want string }{
		{"one line", "/* One.   */", "/* One.   */"},
		{"blanks that end a line", "/* First.  \n   Second.\t\n*/", "/* First.\n   Second.\n*/"},
		{"shared spaces become tabs", "/*\n        Eight.\n          Ten.\n*/", "/*\n\t\tEight.\n\t\t  Ten.\n*/"},
		{"lines that share no indentation keep their own", "/* A.\n\tB.\n    C. */", "/* A.\n\tB.\n    C. */"},
		{"a line of blanks is empty", "/* A.\n   \n   B. */", "/* A.\n\n   B. */"},
		{"a closer on its own line", "/* A.\n    B.\n    */", "/* A.\n\tB.\n\t*/"},
		{"lines around the text", "/*  \n\n    A.\n\n  */", "/*\n\n\tA.\n\n  */"},
		{"white space alone", "/* \t\n  */", "/*\n  */"},
		{"empty", "/**/", "/**/"},
	} {
		got := formatDocComment(tt.in)
		if got != tt.want {
			t.Errorf("%s: formatDocComment(%q) = %q, want %q", tt.name, tt.in, got, tt.want)
		}
		if docText(got) != docText(tt.in) {
			t.Errorf("%s: the documentation moved from %q to %q", tt.name, docText(tt.in), docText(got))
		}
	}
}

// TestSource_KeepsTheDocumentationOfEveryDocComment draws doc comments and
// holds the formatter to the documentation a parse reads: the schema's, a
// type's and a property's are the same before and after, and the output is a
// fixed point.
func TestSource_KeepsTheDocumentationOfEveryDocComment(t *testing.T) {
	t.Parallel()

	const alphabet = "   \t\t\n\n\rab\\"
	rng := rand.New(rand.NewPCG(20261128, 1)) //nolint:gosec // a seeded generator makes the draws repeatable
	for range 5_000 {
		b := make([]byte, rng.IntN(18))
		for i := range b {
			b[i] = alphabet[rng.IntN(len(alphabet))]
		}
		c := "/*" + string(b) + "*/"
		src := c + "\nschema \"s\"\n\n" + c + "\ntype T {\n\t" + c + "\n\tid String primary\n}\n"
		out, err := formatText(src)
		if err != nil {
			t.Fatalf("Source(%q): %v", src, err)
		}
		if got, want := docsOf(t, out), docsOf(t, src); got != want {
			t.Fatalf("Source(%q) moved the documentation from %q to %q:\n%s", src, want, got, out)
		}
		if again, err := formatText(out); err != nil || again != out {
			t.Fatalf("Source is no fixed point on %q (err %v):\n%s\n%s", src, err, out, again)
		}
	}
}

// docsOf returns the documentation of src's schema, type T and property id,
// as the parser reads it.
func docsOf(t *testing.T, src string) string {
	t.Helper()
	file, _, _ := parse.LexAndParse(src, location.SourceID{})
	if len(file.Unparsed) > 0 || len(file.Types) != 1 || len(file.Types[0].Properties) != 1 {
		t.Fatalf("the source does not parse to one type and one property:\n%s", src)
	}
	return strings.Join([]string{file.Doc, file.Types[0].Doc, file.Types[0].Properties[0].Doc}, "\x00")
}
