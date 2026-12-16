package schema_test

import (
	"regexp"
	"testing"

	"github.com/simon-lentz/yammm/schema"
)

// lineEnd matches a line end of a comment, which a property's copy of the comment follows with a tab.
var lineEnd = regexp.MustCompile("\r\n|\r|\n")

// The Comments section of docs/SPEC.md states the rules.
func TestLoad_DocTextLosesTheIndentationItsContinuationLinesShare(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name, comment, want string
	}{
		{"one line", "/*   Only.   */", "Only."},
		{"aligned continuation", "/* First.\n   Second. */", "First.\nSecond."},
		{"a paragraph after a blank line", "/* First.\n\n   Para.\n     Deeper. */", "First.\n\nPara.\n  Deeper."},
		{"a blank line shorter than the indent", "/* First.\n  \n   Text. */", "First.\n\nText."},
		{"a blank line longer than the indent", "/* First.\n       \n   Text. */", "First.\n\nText."},
		{"a tab and spaces share nothing", "/* First.\n\tTabbed.\n    Spaced. */", "First.\n\tTabbed.\n    Spaced."},
		{"a shared tab after a tab", "/*\tFirst.\n\t\tTwo.\n\tOne. */", "First.\n\tTwo.\nOne."},
		{"a shared tab past the text", "/* First.\n\t\tTwo.\n\tOne. */", "First.\n\t\tTwo.\n\tOne."},
		{"lines short of the text", "/* First.\n Second.\n  Third. */", "First.\nSecond.\n Third."},
		{"a list past the text", "/* Steps:\n     - one\n     - two */", "Steps:\n  - one\n  - two"},
		{"a code block past the text", "/* Call it as:\n\n       t.Drive() */", "Call it as:\n\n    t.Drive()"},
		{"a first line indented after the delimiter", "/*\n    Body.\n    More.\n*/", "Body.\nMore."},
		{"CR LF line ends", "/* First.\r\n   Second. */", "First.\nSecond."},
		{"CR line ends", "/* First.\r\r   Second.\r   Third. */", "First.\n\nSecond.\nThird."},
		{"an LF CR pair is two line ends", "/* First.\n\r   Second. */", "First.\n\nSecond."},
		{"blanks that end a line", "/* First.  \n   Second.\t\r\n   Third. \t */", "First.\nSecond.\nThird."},
		{"a backslash that ends a line is text", "/* First.\\\n   Second. */", "First.\\\nSecond."},
		{"blank lines around the text", "/*\n  \n\t\n    Body.\n \n\t\n*/", "Body."},
		{"a no-break space is text", "/* \u00a0First.\u00a0 */", "\u00a0First.\u00a0"},
		{"a form feed is text", "/* A.\n  \fX.\n  \fY. */", "A.\n\fX.\n\fY."},
		{"indents that differ past their first byte", "/*\tA.\n\t  X.\n\t\tY. */", "A.\n  X.\n\tY."},
		{"a delimiter alone on its line and a deeper line", "/*\n    Call it as:\n\n        t.Drive()\n*/", "Call it as:\n\n    t.Drive()"},
		{"a delimiter alone on its line and a deeper first line", "/*\n      Deeper.\n    Next.\n*/", "  Deeper.\nNext."},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			shifted := lineEnd.ReplaceAllString(c.comment, "$0\t")
			src := c.comment + "\nschema \"s\"\n\n" + c.comment + "\ntype T {\n\t" + shifted + "\n\tid String primary\n}\n"
			s, err := schema.LoadString(t.Context(), src, "s.yammm")
			if err != nil {
				t.Fatalf("load: %v", err)
			}
			typ, ok := s.Type("T")
			if !ok {
				t.Fatal("type T missing")
			}
			id, ok := typ.Property("id")
			if !ok {
				t.Fatal("property id missing")
			}
			for what, got := range map[string]string{"schema": s.Documentation(), "type": typ.Documentation(), "property": id.Documentation()} {
				if got != c.want {
					t.Errorf("%s doc = %q, want %q", what, got, c.want)
				}
			}
		})
	}
}
