package doccomment

import (
	"go/doc/comment"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/yuin/goldmark/ast"

	"github.com/simon-lentz/yammm/internal/gfm"
)

func TestMarkdown_EscapesWhatThePrinterLeaves(t *testing.T) {
	t.Parallel()

	const text = "Pay $5 ~~now~~ &amp; mail a@b.c, www.x.org or http://x.y \uE000.\n\n> Not a quote.\n\n# Heading #1"
	for _, c := range []struct {
		name string
		e    Escapes
		want string
	}{
		{"HTML", HTML, "Pay <span>$</span>5 \\~\\~now\\~\\~ \\&amp; mail a<span></span>@b.c, www<span></span>.x.org or [http://x.y](<http://x.y>) \uE000.\n\n\\> Not a quote.\n\n### Heading \\#1\n"},
		{"Backslash", Backslash, "Pay \\$5 \\~\\~now\\~\\~ \\&amp; mail a\\@b.c, www\\.x.org or [http://x.y](<http://x.y>) \uE000.\n\n\\> Not a quote.\n\n### Heading \\#1\n"},
	} {
		var p comment.Parser
		got := Markdown(&comment.Printer{HeadingID: func(*comment.Heading) string { return "" }}, p.Parse(text), c.e)
		if got != c.want {
			t.Errorf("%s: Markdown = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestMarkdown_EscapesABangBeforeALink(t *testing.T) {
	t.Parallel()

	d := &comment.Doc{Content: []comment.Block{&comment.Paragraph{Text: []comment.Text{
		comment.Plain("See !"),
		&comment.Link{URL: "http://x.y", Text: []comment.Text{comment.Plain("it")}},
		comment.Plain(" and !"),
		&comment.DocLink{Name: "T", Text: []comment.Text{comment.Plain("T")}},
		comment.Plain("!"),
	}}}}
	p := &comment.Printer{DocLinkURL: func(*comment.DocLink) string { return "#t" }}
	if got, want := Markdown(p, d, Backslash), "See \\![it](<http://x.y>) and \\![T](#t)!\n"; got != want {
		t.Errorf("Markdown = %q, want %q", got, want)
	}
}

// Each link Go reads from a link definition reads back from the Markdown as one link to the same URL.
func TestMarkdown_ALinkReadsBackAsItsURL(t *testing.T) {
	t.Parallel()

	for _, url := range []string{
		"https://x.y/a b",
		"https://x.y/a\tb",
		"https://x.y/a\x01b",
		"https://x.y/a(b)c",
		"https://x.y/a)b",
		"https://x.y/(a",
		"https://x.y/a<b>c",
		"https://x.y/a&amp;b",
		`https://x.y/a\b`,
		`https://x.y/a\*b`,
		"https://x.y/a$b~c|d",
		"https://x.y/a\uE0001b",
		"https://x.y/a\uE000b",
	} {
		d := new(comment.Parser).Parse("See [Spec].\n\n[Spec]: " + url)
		for _, e := range []Escapes{HTML, Backslash} {
			md := Markdown(&comment.Printer{}, d, e)
			var got []string
			require.NoError(t, ast.Walk(gfm.Parse([]byte(md)).Root, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
				if l, ok := n.(*ast.Link); ok && entering {
					got = append(got, destination(t, l.Destination))
				}
				return ast.WalkContinue, nil
			}))
			assert.Equal(t, []string{url}, got, "%q in %q", url, md)
		}
	}
}

// destination returns a link destination as CommonMark reads it. It fails t on an ampersand, which could start a
// character reference, and on a "<", which CommonMark's angle-bracket form holds only escaped and goldmark does not
// check.
func destination(t *testing.T, dest []byte) string {
	t.Helper()
	var b strings.Builder
	for i := 0; i < len(dest); i++ {
		switch c := dest[i]; {
		case c == '\\' && i+1 < len(dest) && strings.IndexByte(asciiPunctuation, dest[i+1]) >= 0:
			i++
			b.WriteByte(dest[i])
		case c == '&' || c == '<':
			t.Errorf("the destination %q holds an unescaped %q", dest, c)
			b.WriteByte(c)
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

const asciiPunctuation = "!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~"

// A doc link the judge rejects, Go's package forms included, reads as its text in brackets.
func TestParse_KeepsADocLinkItsJudgeRejectsAsText(t *testing.T) {
	t.Parallel()

	const doc = "See [time], [io.Reader], [encoding/json], [a/b.C], [far], [far.T], [Far.T], [Foo], [*T], [T] and [T.M].\n\n  - [os.File] and [T]"
	p := &comment.Printer{DocLinkURL: func(*comment.DocLink) string { return "#t" }}
	for _, c := range []struct {
		name     string
		resolves func(*comment.DocLink) bool
		want     string
	}{
		{
			"a judge of T, far.T and Far.T",
			func(l *comment.DocLink) bool {
				return l.Name == "T" && (l.ImportPath == "" && l.Recv == "" || l.ImportPath == "far" || l.Recv == "Far")
			},
			"See \\[time], \\[io.Reader], \\[encoding/json], \\[a/b.C], \\[far], [far.T](#t), [Far.T](#t), \\[Foo], [\\*T](#t), [T](#t) and \\[T.M].\n\n  - \\[os.File] and [T](#t)\n",
		},
		{
			"no judge",
			nil,
			"See \\[time], \\[io.Reader], \\[encoding/json], \\[a/b.C], \\[far], \\[far.T], \\[Far.T], \\[Foo], \\[\\*T], \\[T] and \\[T.M].\n\n  - \\[os.File] and \\[T]\n",
		},
	} {
		assert.Equal(t, c.want, Markdown(p, Parse(doc, c.resolves), Backslash), c.name)
	}
}

// A rejected doc link joins the text around it, as Go writes text that holds no link.
func TestParse_ARejectedDocLinkJoinsItsText(t *testing.T) {
	t.Parallel()

	want := []comment.Block{&comment.Paragraph{Text: []comment.Text{comment.Plain("See [time] and [a/b.C].")}}}
	if diff := cmp.Diff(want, Parse("See [time] and [a/b.C].", nil).Content); diff != "" {
		t.Errorf("Parse (-want +got):\n%s", diff)
	}
}

func TestBreaksLinkAt(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		s    string
		i    int
		want bool
	}{
		{"a@b", 1, true},
		{"http://x", 4, true},
		{"a:b", 1, false},
		{"a:/", 1, false},
		{"WwW.x", 3, true},
		{"ww.x", 2, false},
		{"xwww", 3, false},
	} {
		if got := BreaksLinkAt(c.s, c.i); got != c.want {
			t.Errorf("BreaksLinkAt(%q, %d) = %v, want %v", c.s, c.i, got, c.want)
		}
	}
}
