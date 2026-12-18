package gfm_test

import (
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/simon-lentz/yammm/internal/gfm"
)

func TestFencedBlocks(t *testing.T) {
	t.Parallel()
	type line = gfm.Line
	for _, tt := range []struct {
		name, doc string
		want      []gfm.FencedBlock
	}{
		{
			"an info string's later words", "```yammm title=x\ntype A {}\n```\n",
			[]gfm.FencedBlock{{Info: "yammm title=x", Open: 0, Close: 2, Lines: []line{{Text: "type A {}"}}}},
		},
		{
			"a fence indented two spaces strips two from its lines", "  ```yammm\n  a\n   b\n  ```\n",
			[]gfm.FencedBlock{{Info: "yammm", Open: 0, Close: 3, Lines: []line{{Text: "a", Column: 2}, {Text: " b", Column: 2}}}},
		},
		{
			"in a blockquote", "> ```yammm\n> a\n> ```\n",
			[]gfm.FencedBlock{{Info: "yammm", Open: 0, Close: 2, Lines: []line{{Text: "a", Column: 2}}}},
		},
		{
			"in a list item, a blank line kept", "- x\n\n  ```yammm\n  a\n\n  b\n  ```\n",
			[]gfm.FencedBlock{{Info: "yammm", Open: 2, Close: 6, Lines: []line{{Text: "a", Column: 2}, {}, {Text: "b", Column: 2}}}},
		},
		{
			"a fence inside a longer one is its text", "````markdown\n```yammm\nx\n```\n````\n",
			[]gfm.FencedBlock{{Info: "markdown", Open: 0, Close: 4, Lines: []line{{Text: "```yammm"}, {Text: "x"}, {Text: "```"}}}},
		},
		{
			"an unclosed fence ends with the document", "~~~yammm\na\nb\n",
			[]gfm.FencedBlock{{Info: "yammm", Open: 0, Close: 3, Lines: []line{{Text: "a"}, {Text: "b"}}}},
		},
		{
			"a tab the list item takes part of", "- ```yammm\n\tx\n  ```\n",
			[]gfm.FencedBlock{{Info: "yammm", Open: 0, Close: 2, Lines: []line{{Text: "  x", Column: 1, Pad: 2}}}},
		},
		{
			"CR LF and CR end lines", "a\r\n```yammm\rx\r\n```\r\n",
			[]gfm.FencedBlock{{Info: "yammm", Open: 1, Close: 3, Lines: []line{{Text: "x"}}}},
		},
		{"an empty block with no info string is left out", "```\n```\n", nil},
		{"an indented code block is no fence", "    ```yammm\n    a\n", nil},
		{
			"in a footnote", "x[^1]\n\n[^1]: note\n\n    ```yammm\n    a\n    ```\n",
			[]gfm.FencedBlock{{Info: "yammm", Open: 4, Close: 6, Lines: []line{{Text: "a", Column: 4}}}},
		},
		{
			"blocks in footnotes in document order", "a[^2] b[^1]\n\n[^1]: x\n\n    ```one\n    ```\n\n[^2]: y\n\n    ```two\n    ```\n\n```three\n```\n",
			[]gfm.FencedBlock{{Info: "one", Open: 4, Close: 5}, {Info: "two", Open: 9, Close: 10}, {Info: "three", Open: 12, Close: 13}},
		},
		{
			"an info string's escapes and references", "```yammm&#32;\\*x&amp;amp;\n```\n",
			[]gfm.FencedBlock{{Info: "yammm *x&amp;", Open: 0, Close: 1}},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(tt.want, gfm.Parse([]byte(tt.doc)).FencedBlocks()); diff != "" {
				t.Errorf("FencedBlocks(%q) (-want +got):\n%s", tt.doc, diff)
			}
		})
	}
}

func TestFencedBlock_LanguageAndText(t *testing.T) {
	t.Parallel()
	b := gfm.FencedBlock{Info: "yammm-schema\ttitle", Lines: []gfm.Line{{Text: "a"}, {Text: ""}}}
	if got := b.Language(); got != "yammm-schema" {
		t.Errorf("Language() = %q, want yammm-schema", got)
	}
	if got := b.Text(); got != "a\n\n" {
		t.Errorf("Text() = %q, want each line ended", got)
	}
}

func TestDocument_Line(t *testing.T) {
	t.Parallel()
	d := gfm.Parse([]byte("ab\r\ncd\n\ne"))
	for offset, want := range map[int]int{0: 0, 2: 0, 3: 1, 5: 1, 6: 2, 7: 3} {
		if got := d.Line(offset); got != want {
			t.Errorf("Line(%d) = %d, want %d", offset, got, want)
		}
	}
}

func TestDocument_Text(t *testing.T) {
	t.Parallel()
	d := gfm.Parse([]byte("# a `b\\*&amp;` **c** [d](e) \\* &amp; <f@g.h> <i>j</i>\n\nk\nl\n"))
	if got, want := d.Text(d.Root.FirstChild()), "a b\\*&amp; c d * & f@g.h j"; got != want {
		t.Errorf("Text(heading) = %q, want %q", got, want)
	}
	if got, want := d.Text(d.Root.LastChild()), "k l"; got != want {
		t.Errorf("Text(paragraph) = %q, want %q", got, want)
	}
}
