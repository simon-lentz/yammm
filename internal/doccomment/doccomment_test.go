package doccomment

import (
	"go/doc/comment"
	"testing"
)

func TestMarkdown_EscapesWhatThePrinterLeaves(t *testing.T) {
	t.Parallel()

	const text = "Pay $5 ~~now~~ &amp; mail a@b.c, www.x.org or http://x.y \uE000.\n\n> Not a quote.\n\n# Heading #1"
	for _, c := range []struct {
		name string
		e    Escapes
		want string
	}{
		{"HTML", HTML, "Pay <span>$</span>5 \\~\\~now\\~\\~ \\&amp; mail a<span></span>@b.c, www<span></span>.x.org or [http://x.y](http://x.y) \uE000.\n\n\\> Not a quote.\n\n### Heading \\#1\n"},
		{"Backslash", Backslash, "Pay \\$5 \\~\\~now\\~\\~ \\&amp; mail a\\@b.c, www\\.x.org or [http://x.y](http://x.y) \uE000.\n\n\\> Not a quote.\n\n### Heading \\#1\n"},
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
	if got, want := Markdown(p, d, Backslash), "See \\![it](http://x.y) and \\![T](#t)!\n"; got != want {
		t.Errorf("Markdown = %q, want %q", got, want)
	}
}

func TestMarkdown_EscapesALinkDestination(t *testing.T) {
	t.Parallel()

	d := &comment.Doc{Content: []comment.Block{&comment.Paragraph{Text: []comment.Text{
		&comment.Link{URL: `https://x.y/a(b)&c\d`, Text: []comment.Text{comment.Plain("a@b")}},
	}}}}
	got := Markdown(&comment.Printer{}, d, Backslash)
	if want := "[a@b](https://x.y/a\\(b\\)\\&c\\\\d)\n"; got != want {
		t.Errorf("Markdown = %q, want %q", got, want)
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
