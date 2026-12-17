package parse

import (
	"math/rand/v2"
	"strings"
	"testing"
)

// docTextBySentence applies the Comments rules of docs/SPEC.md one at a time, with no code of [DocText], to a
// content that starts at column col.
func docTextBySentence(content string, col int) string {
	// A line ends at a newline, U+000A or U+000D, a CR LF pair counting as one.
	var lines []string
	for rest := content; ; {
		i := strings.IndexAny(rest, "\r\n")
		if i < 0 {
			lines = append(lines, rest)
			break
		}
		lines = append(lines, rest[:i])
		if rest[i] == '\r' && i+1 < len(rest) && rest[i+1] == '\n' {
			i++
		}
		rest = rest[i+1:]
	}
	// A line's text leaves out the spaces and tabs that end it.
	for i, line := range lines {
		lines[i] = strings.TrimRight(line, " \t")
	}
	// The comment's trailing white space is removed.
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) == 0 {
		return ""
	}
	// Its leading white space is removed up to the first text, or up to the
	// start of that text's line when a newline comes before it.
	continuation := lines[1:]
	textAfterOpener := strings.TrimLeft(lines[0], " \t") != ""
	open := ""
	if textAfterOpener {
		open = lines[0][:len(lines[0])-len(strings.TrimLeft(lines[0], " \t"))]
		lines[0] = strings.TrimLeft(lines[0], " \t")
	} else {
		for lines[0] == "" {
			lines = lines[1:]
		}
		continuation = lines
	}
	// Each continuation line loses the leading spaces and tabs that every
	// continuation line holding text shares, compared byte by byte.
	shared, found := "", false
	for _, line := range continuation {
		if line == "" {
			continue
		}
		lead := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
		if !found {
			shared, found = lead, true
			continue
		}
		n := 0
		for n < len(shared) && n < len(lead) && shared[n] == lead[n] {
			n++
		}
		shared = shared[:n]
	}
	// When text follows "/*" on its line, a line loses them only up to the column where that text starts. A tab
	// moves to the next multiple of four columns, and any other character moves one column.
	if textAfterOpener {
		limit, n := columnBySentence(col, open), 0
		for n < len(shared) && columnBySentence(0, shared[:n+1]) <= limit {
			n++
		}
		shared = shared[:n]
	}
	for i, line := range continuation {
		continuation[i] = strings.TrimPrefix(line, shared)
	}
	// The documentation is the lines joined by U+000A.
	return strings.Join(lines, "\n")
}

// columnBySentence returns the column after s written from column from, as docs/SPEC.md counts it.
func columnBySentence(from int, s string) int {
	for _, r := range s {
		if r == '\t' {
			from = from/4*4 + 4
		} else {
			from++
		}
	}
	return from
}

// docText returns [DocText] of a comment holding content, written after prefix on the first line of a source.
func docText(prefix, content string) string {
	src := prefix + "/*" + content + "*/"
	return DocText(src, len(prefix)+len("/*"), len(src)-len("*/"))
}

func TestColumn_CountsFromTheLineStart(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		src    string
		offset int
		want   int
	}{
		{"ab", 2, 2},
		{"a\tb", 2, 4},
		{"abcd\tb", 5, 8},
		{"x\n\t\ty", 4, 8},
		{"x\r  y", 4, 2},
		{"\uFEFF/*", 3, 1},
		{"日本/*", 6, 2},
	} {
		if got := Column(c.src, c.offset); got != c.want {
			t.Errorf("Column(%q, %d) = %d, want %d", c.src, c.offset, got, c.want)
		}
	}
}

func TestDocText_IsItsLinesJoinedByLFWithoutTheBlanksThatEndThem(t *testing.T) {
	t.Parallel()

	cases := []struct{ name, content, want string }{
		{"one line", "   Only.   ", "Only."},
		{"LF", " First.\n   Second. ", "First.\nSecond."},
		{"CR LF", " First.\r\n   Second. ", "First.\nSecond."},
		{"a lone CR", " First.\r   Second. ", "First.\nSecond."},
		{"two CRs are two line ends", " First.\r\r   Second.\r   Third. ", "First.\n\nSecond.\nThird."},
		{"LF CR is two line ends", " First.\n\r   Second. ", "First.\n\nSecond."},
		{"mixed line ends", " A.\r\n  B.\r  C.\n  D. ", "A.\nB.\nC.\nD."},
		{"spaces that end the first line", " First.  \n   Second. ", "First.\nSecond."},
		{"a tab that ends a continuation line", " First.\n   Second.\t\n   Third. ", "First.\nSecond.\nThird."},
		{"blanks before a CR LF", " First. \t\r\n   Second. ", "First.\nSecond."},
		{"a line of blanks shorter than the indentation", " First.\n  \n   Text. ", "First.\n\nText."},
		{"a line of blanks longer than the indentation", " First.\n       \n   Text. ", "First.\n\nText."},
		{"a line of one tab between a CR and an LF", "bb\t\r\t\n\n\ta ab", "bb\n\n\n\ta ab"},
		{"a line past the text keeps the difference", " Steps:\n     - one\n     - two ", "Steps:\n  - one\n  - two"},
		{"lines short of the text lose what they share", " First.\n Second.\n  Third. ", "First.\nSecond.\n Third."},
		{"a tab past the text is kept", " First.\n\tSecond. ", "First.\n\tSecond."},
		{"a tab after the opener reaches the next tab stop", "\tFirst.\n\tSecond. ", "First.\nSecond."},
		{"a backslash that ends a line stays", " First.\\\n   Second. ", "First.\\\nSecond."},
		{"a backslash before blanks ends the line's text", " First.\\  \n   Second. ", "First.\\\nSecond."},
		{"blanks inside a line stay", " A  B\t C.\n   D \t E. ", "A  B\t C.\nD \t E."},
		{"a deeper line keeps the difference", "\r\n    Call it as:\r\n\r\n        t.Drive()  \r\n", "Call it as:\n\n    t.Drive()"},
		{"a tab and spaces share nothing", " First.\r\n\tTabbed.\r\n    Spaced. ", "First.\n\tTabbed.\n    Spaced."},
		{"a no-break space is text", " A.\u00a0\n   B.\u00a0 ", "A.\u00a0\nB.\u00a0"},
		{"a form feed is text", " A.\f\n  \fX. \n  \fY. ", "A.\f\n\fX.\n\fY."},
		{"a vertical tab is text", " A.\v\n   B. ", "A.\v\nB."},
		{"white space alone", " \t\r\n \r \n", ""},
		{"empty", "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if got := docText("", c.content); got != c.want {
				t.Errorf("DocText(%q) = %q, want %q", c.content, got, c.want)
			}
			if got := docTextBySentence(c.content, 2); got != c.want {
				t.Errorf("the paragraph read by sentence gives %q for %q, want %q", got, c.content, c.want)
			}
		})
	}
}

// The text of drawn contents is the paragraph's read by sentence, the same under LF, CR LF and CR, and the
// same with no blank ending a line.
func TestDocText_DoesNotDependOnLineEndsOrOnBlanksThatEndALine(t *testing.T) {
	t.Parallel()

	const alphabet = "  \t\t\n\nab\\\f"
	rng := rand.New(rand.NewPCG(20261004, 1)) //nolint:gosec // a seeded generator makes the draws repeatable
	for range 20_000 {
		b := make([]byte, rng.IntN(14))
		for i := range b {
			b[i] = alphabet[rng.IntN(len(alphabet))]
		}
		lf := string(b)
		prefix := []byte("    x\t"[:rng.IntN(7)])
		rng.Shuffle(len(prefix), func(i, j int) { prefix[i], prefix[j] = prefix[j], prefix[i] })
		want := docTextBySentence(lf, columnBySentence(0, string(prefix))+len("/*"))
		if strings.Contains(want, "\r") {
			t.Fatalf("the paragraph read by sentence gives %q for %q, which holds a CR", want, lf)
		}
		for line := range strings.SplitSeq(want, "\n") {
			if line != strings.TrimRight(line, " \t") {
				t.Fatalf("the paragraph read by sentence gives %q for %q, a line of which ends in a blank", want, lf)
			}
		}
		lines := strings.Split(lf, "\n")
		for i, line := range lines {
			lines[i] = strings.TrimRight(line, " \t")
		}
		forms := map[string]string{
			"LF":                        lf,
			"CR LF":                     strings.ReplaceAll(lf, "\n", "\r\n"),
			"CR":                        strings.ReplaceAll(lf, "\n", "\r"),
			"no blank ending a line":    strings.Join(lines, "\n"),
			"CR LF after a line's tabs": strings.ReplaceAll(lf, "\n", "\t\r\n"),
		}
		for form, content := range forms {
			if got := docText(string(prefix), content); got != want {
				t.Fatalf("DocText(%q) after %q = %q, want %q (the %s form of %q)", content, prefix, got, want, form, lf)
			}
		}
	}
}

// written returns the content a layout divides, with every line end an LF and no blank before one.
func (l DocLayout) written() string {
	var b strings.Builder
	b.WriteString(strings.Repeat("\n", l.Before))
	b.WriteString(l.Open)
	for i, line := range l.Lines {
		if i > 0 {
			b.WriteByte('\n')
		}
		if i >= l.First && line != "" {
			b.WriteString(l.Indent)
		}
		b.WriteString(line)
	}
	b.WriteString(strings.Repeat("\n", l.After))
	b.WriteString(l.Close)
	return b.String()
}

// withoutEndingBlanks writes every line end of content as an LF and drops the spaces and tabs before each.
func withoutEndingBlanks(content string) string {
	lines := strings.Split(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(content), "\n")
	for i := range len(lines) - 1 {
		lines[i] = strings.TrimRight(lines[i], " \t")
	}
	return strings.Join(lines, "\n")
}

func TestLayoutDoc_DividesAContent(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name, content string
		want          DocLayout
	}{
		{"one line", "  One. \t", DocLayout{Open: "  ", Lines: []string{"One."}, First: 1, Close: " \t"}},
		{"text after the opener", " Title\n   a\n     b \n   c\n  ", DocLayout{Open: " ", Lines: []string{"Title", "a", "  b", "c"}, First: 1, Indent: "   ", After: 1, Close: "  "}},
		{"a lone opener", " \t\r\n\n\ta\n\t  b\n", DocLayout{Before: 2, Lines: []string{"a", "  b"}, Indent: "\t", After: 1}},
		{"a deeper first line", "\n    a\n  b ", DocLayout{Before: 1, Lines: []string{"  a", "b"}, Indent: "  ", Close: " "}},
		{"lines that share nothing", "a\n\tb\n  c", DocLayout{Lines: []string{"a", "\tb", "  c"}, First: 1}},
		{"a line of blanks", " a\n   b\n     \n   c", DocLayout{Open: " ", Lines: []string{"a", "b", "", "c"}, First: 1, Indent: "   "}},
		{"lines past the text", " a\n     b\n      c", DocLayout{Open: " ", Lines: []string{"a", "  b", "   c"}, First: 1, Indent: "   "}},
		{"white space alone", "  \n \t\r\n   ", DocLayout{After: 2, Close: "   "}},
		{"blanks alone", "   ", DocLayout{Close: "   "}},
		{"nothing", "", DocLayout{}},
	} {
		got := LayoutDoc(c.content, 2)
		if got.Before != c.want.Before || got.After != c.want.After || got.Open != c.want.Open || got.Close != c.want.Close ||
			got.First != c.want.First || got.Indent != c.want.Indent || strings.Join(got.Lines, "|") != strings.Join(c.want.Lines, "|") || len(got.Lines) != len(c.want.Lines) {
			t.Errorf("%s: LayoutDoc(%q) = %+v, want %+v", c.name, c.content, got, c.want)
		}
	}
}

// A layout's parts written back are the content, less the blanks that end a line and with LF line ends.
func TestLayoutDoc_HoldsTheWholeContent(t *testing.T) {
	t.Parallel()

	const alphabet = "   \t\t\n\n\rab\\"
	rng := rand.New(rand.NewPCG(20261004, 2)) //nolint:gosec // a seeded generator makes the draws repeatable
	for range 20_000 {
		b := make([]byte, rng.IntN(16))
		for i := range b {
			b[i] = alphabet[rng.IntN(len(alphabet))]
		}
		content := string(b)
		col := len("/*") + rng.IntN(9)
		l := LayoutDoc(content, col)
		if got, want := l.written(), withoutEndingBlanks(content); got != want {
			t.Fatalf("LayoutDoc(%q) = %+v, which writes %q, want %q", content, l, got, want)
		}
		if got, want := strings.Join(l.Lines, "\n"), docTextBySentence(content, col); got != want {
			t.Fatalf("LayoutDoc(%q) holds the lines %q, want the text %q", content, l.Lines, want)
		}
		if got := docText(strings.Repeat(" ", col-len("/*")), content); got != strings.Join(l.Lines, "\n") {
			t.Fatalf("DocText(%q) = %q, and the layout's lines give %q", content, got, strings.Join(l.Lines, "\n"))
		}
		if l.Before > 0 && (l.First != 0 || l.Open != "") || l.Before == 0 && len(l.Lines) > 0 && l.First != 1 {
			t.Fatalf("LayoutDoc(%q) = %+v: First is 0 exactly when a line end precedes the text, and Open is empty then", content, l)
		}
	}
}
