package parse

import (
	"math/rand/v2"
	"strings"
	"testing"
)

// docTextBySentence reads the Comments paragraph of docs/SPEC.md one sentence
// at a time, with no code of [DocText].
func docTextBySentence(content string) string {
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
	if strings.TrimLeft(lines[0], " \t") != "" {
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
	for i, line := range continuation {
		continuation[i] = strings.TrimPrefix(line, shared)
	}
	// The documentation is the lines joined by U+000A.
	return strings.Join(lines, "\n")
}

// TestDocText_IsItsLinesJoinedByLFWithoutTheBlanksThatEndThem pins the text of
// a doc comment by content: every line end is one LF in it, and no line of it
// ends in a space or a tab.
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
		{"a line of blanks shorter than the indentation", " First.\n  \n     Text. ", "First.\n\nText."},
		{"a line of blanks longer than the indentation", " First.\n       \n     Text. ", "First.\n\nText."},
		{"a line of one tab between a CR and an LF", "bb\t\r\t\n\n\ta ab", "bb\n\n\na ab"},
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
			if got := DocText(c.content); got != c.want {
				t.Errorf("DocText(%q) = %q, want %q", c.content, got, c.want)
			}
			if got := docTextBySentence(c.content); got != c.want {
				t.Errorf("the paragraph read by sentence gives %q for %q, want %q", got, c.content, c.want)
			}
		})
	}
}

// TestDocText_DoesNotDependOnLineEndsOrOnBlanksThatEndALine draws contents and
// holds the text to the paragraph read by sentence, to one answer under LF,
// CR LF and CR, and to the answer of the content with no blank ending a line.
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
		want := docTextBySentence(lf)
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
			if got := DocText(content); got != want {
				t.Fatalf("DocText(%q) = %q, want %q (the %s form of %q)", content, got, want, form, lf)
			}
		}
	}
}

// written returns the content a layout divides, with every line end an LF and
// no blank ending a line that a line end follows.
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

// withoutEndingBlanks writes every line end of content as an LF and drops the
// spaces and tabs before each.
func withoutEndingBlanks(content string) string {
	lines := strings.Split(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(content), "\n")
	for i := range len(lines) - 1 {
		lines[i] = strings.TrimRight(lines[i], " \t")
	}
	return strings.Join(lines, "\n")
}

// TestLayoutDoc_DividesAContent pins each part of the division by content.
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
		{"white space alone", "  \n \t\r\n   ", DocLayout{After: 2, Close: "   "}},
		{"blanks alone", "   ", DocLayout{Close: "   "}},
		{"nothing", "", DocLayout{}},
	} {
		got := LayoutDoc(c.content)
		if got.Before != c.want.Before || got.After != c.want.After || got.Open != c.want.Open || got.Close != c.want.Close ||
			got.First != c.want.First || got.Indent != c.want.Indent || strings.Join(got.Lines, "|") != strings.Join(c.want.Lines, "|") || len(got.Lines) != len(c.want.Lines) {
			t.Errorf("%s: LayoutDoc(%q) = %+v, want %+v", c.name, c.content, got, c.want)
		}
	}
}

// TestLayoutDoc_HoldsTheWholeContent draws contents and holds the division to
// two things: its parts written back are the content, less the blanks that end
// a line and with LF line ends, and its lines joined by LF are the text the
// Comments paragraph of docs/SPEC.md gives, read by sentence.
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
		l := LayoutDoc(content)
		if got, want := l.written(), withoutEndingBlanks(content); got != want {
			t.Fatalf("LayoutDoc(%q) = %+v, which writes %q, want %q", content, l, got, want)
		}
		if got, want := strings.Join(l.Lines, "\n"), docTextBySentence(content); got != want {
			t.Fatalf("LayoutDoc(%q) holds the lines %q, want the text %q", content, l.Lines, want)
		}
		if got := DocText(content); got != strings.Join(l.Lines, "\n") {
			t.Fatalf("DocText(%q) = %q, and the layout's lines give %q", content, got, strings.Join(l.Lines, "\n"))
		}
		if l.Before > 0 && (l.First != 0 || l.Open != "") || l.Before == 0 && len(l.Lines) > 0 && l.First != 1 {
			t.Fatalf("LayoutDoc(%q) = %+v: First is 0 exactly when a line end precedes the text, and Open is empty then", content, l)
		}
	}
}
