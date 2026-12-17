package format

import (
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/internal/parse"
	"github.com/simon-lentz/yammm/location"
)

func TestFormatDocComment_RewritesOnlyWhatTheDocumentationLeavesOut(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct{ name, in, want string }{
		{"one line", "/* One.   */", "/* One.   */"},
		{"blanks that end a line", "/* First.  \n   Second.\t\n*/", "/* First.\n   Second.\n*/"},
		{"shared spaces become tabs", "/*\n        Eight.\n          Ten.\n*/", "/*\n\t\tEight.\n\t\t  Ten.\n*/"},
		{"lines that share no indentation keep their own", "/* A.\n\tB.\n    C. */", "/* A.\n\tB.\n    C. */"},
		{"a line of blanks is empty", "/* A.\n   \n   B. */", "/* A.\n\n   B. */"},
		{"a closer on its own line", "/* A.\n   B.\n    */", "/* A.\n   B.\n\t*/"},
		{"a line past the text keeps the difference", "/* A.\n    B.\n    */", "/* A.\n    B.\n\t*/"},
		{"a shared tab past the text", "/* A:\n\t- b\n\t- c */", "/* A:\n   \t- b\n   \t- c */"},
		{"lines around the text", "/*  \n\n    A.\n\n  */", "/*\n\n\tA.\n\n  */"},
		{"white space alone", "/* \t\n  */", "/*\n  */"},
		{"empty", "/**/", "/**/"},
	} {
		got := formatDocComment(tt.in, 2, 2)
		if got != tt.want {
			t.Errorf("%s: formatDocComment(%q) = %q, want %q", tt.name, tt.in, got, tt.want)
		}
		if commentDoc("", got) != commentDoc("", tt.in) {
			t.Errorf("%s: the documentation moved from %q to %q", tt.name, commentDoc("", tt.in), commentDoc("", got))
		}
	}
}

// The continuation lines of a comment whose "/*" moves keep their place against its first line's text.
func TestFormatDocComment_KeepsTheDocumentationWhereverItsOpenerMoves(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name, in string
		from, to int
		want     string
	}{
		{"a list past the text follows it left", "/* Steps:\n             - one\n             - two */", 10, 6, "/* Steps:\n\t     - one\n\t     - two */"},
		{"a list past the text follows it right", "/* Steps:\n     - one */", 2, 6, "/* Steps:\n\t     - one */"},
		{"lines level with the text stay when it moves right", "/* A.\n   B. */", 2, 6, "/* A.\n   B. */"},
		{"lines level with the text follow it left", "/* A.\n           B. */", 10, 6, "/* A.\n\t   B. */"},
		{"lines short of the text stay", "/* A.\n\tB. */", 18, 6, "/* A.\n\tB. */"},
		{"a tab after the opener", "/*\tA.\n\t\t- b */", 6, 2, "/*\tA.\n\t- b */"},
	} {
		got := formatDocComment(tt.in, tt.from, tt.to)
		if got != tt.want {
			t.Errorf("%s: formatDocComment(%q, %d, %d) = %q, want %q", tt.name, tt.in, tt.from, tt.to, got, tt.want)
		}
		before, after := commentDoc(strings.Repeat(" ", tt.from-2), tt.in), commentDoc(strings.Repeat(" ", tt.to-2), got)
		if before != after {
			t.Errorf("%s: the documentation moved from %q to %q", tt.name, before, after)
		}
	}
}

// commentDoc returns the documentation of comment written after prefix on a line.
func commentDoc(prefix, comment string) string {
	src := prefix + comment
	return parse.DocText(src, len(prefix)+len("/*"), len(src)-len("*/"))
}

// TestSource_KeepsTheDocumentationOfEveryDocComment holds the formatter to the documentation a parse reads
// from drawn doc comments, and the output to a fixed point.
func TestSource_KeepsTheDocumentationOfEveryDocComment(t *testing.T) {
	t.Parallel()

	const alphabet = "   \t\t\n\n\rab\\"
	indents := []string{"\t", "  ", "        ", " \t", "\t ", "      "}
	rng := rand.New(rand.NewPCG(20261128, 1)) //nolint:gosec // a seeded generator makes the draws repeatable
	for range 5_000 {
		b := make([]byte, rng.IntN(18))
		for i := range b {
			b[i] = alphabet[rng.IntN(len(alphabet))]
		}
		c := "/*" + string(b) + "*/"
		in, pad := indents[rng.IntN(len(indents))], strings.Repeat(" ", 1+rng.IntN(6))
		src := c + "\nschema \"s\"\n\n" + c + "\ntype T {\n" + in + c + "\n" + in + "id String primary" + pad + c + "\n" + in + "name String\n}\n"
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

func docsOf(t *testing.T, src string) string {
	t.Helper()
	file, _, _ := parse.LexAndParse(src, location.SourceID{})
	if len(file.Unparsed) > 0 || len(file.Types) != 1 || len(file.Types[0].Properties) != 2 {
		t.Fatalf("the source does not parse to one type and two properties:\n%s", src)
	}
	ps := file.Types[0].Properties
	return strings.Join([]string{file.Doc, file.Types[0].Doc, ps[0].Doc, ps[1].Doc}, "\x00")
}
