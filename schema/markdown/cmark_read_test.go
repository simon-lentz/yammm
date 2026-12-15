package markdown

import (
	"strings"
	"testing"
	"unicode"
)

func TestNormalizeLabel_MatchesLabelsAsCmarkGFMDoes(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		definition, use string
		match           bool
	}{
		{"Foo  Bar", "foo bar", true},
		{"a\tb", "A B", true},
		{"a\nb", "a b", true},
		{" a ", "a", true},
		{"a\vb", "a b", false},
		{"a\fb", "a b", false},
		{"ß", "SS", true},
		{"ẞ", "ss", true},
		{"ß", "ẞ", true},
		{"Σ", "ς", true},
		{"K", "k", true},
		{"ﬀ", "FF", true},
		{"İ", "i̇", true},
		{"ǅ", "ǆ", true},
		{"ᲀ", "в", true},
		{"Ꭰ", "ꭰ", true},
		{"ꭰ", "Ꭰ", true},
		{"Ჰ", "ა", false},
		{"ꟀX", "ꟁX", false},
	} {
		if got := normalizeLabel(tt.definition) == normalizeLabel(tt.use); got != tt.match {
			t.Errorf("labels %q and %q match = %v, want %v", tt.definition, tt.use, got, tt.match)
		}
	}
}

// cmark-gfm 0.29.0.gfm.14's case_fold_switch.inc changes 1,401 runes. An x/text on a newer Unicode that folds
// another rune changes the count.
func TestNormalizeLabel_FoldsTheRunesCmarkGFMFolds(t *testing.T) {
	t.Parallel()

	n := 0
	for r := range rune(unicode.MaxRune + 1) {
		if isCmarkSpaceRune(r) || r >= 0xd800 && r < 0xe000 {
			continue
		}
		if s := string(r); normalizeLabel(s) != s {
			n++
		}
	}
	if n != 1401 {
		t.Errorf("normalizeLabel changes %d runes, want the 1,401 cmark-gfm changes", n)
	}
}

func TestCleanURL(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct{ in, want string }{
		{"/a&amp;b", "/a&b"},
		{"/a&b", "/a&b"},
		{"/&AMP;", "/&"},
		{"/&semi;", "/;"},
		{"/&Aacute;", "/Á"},
		{"/&ThickSpace;", "/  "},
		{"/&nGt;", "/≫⃒"},
		{"/&nLt;", "/≪⃒"},
		{"/&notit;", "/&notit;"},
		{"/&aacute", "/&aacute"},
		{"/&amp", "/&amp"},
		{"/&" + strings.Repeat("x", 29) + ";", "/&" + strings.Repeat("x", 29) + ";"},
		{"/&#X41;", "/A"},
		{"/&#x00000041;", "/A"},
		{"/&#xFFFFFFFFF;", "/&#xFFFFFFFFF;"},
		{"/&#65", "/&#65"},
		{"/&#x;", "/&#x;"},
		{"/&#0;", "/�"},
		{"/&#xD800;", "/�"},
		{"/&#1114112;", "/�"},
		{"/&#12345678;", "/�"},
		{"/&#123456789;", "/&#123456789;"},
		{"/&#xFFFE;", "/\xfe"},
		{"/&#xffff;", "/\xff"},
		{"</&#x10FFFF;>", "/\U0010FFFF"},
		{"/\\*", "/*"},
		{"/\\&amp;", "/&"},
		{"<a b>", "a b"},
		{"<>", ""},
	} {
		if got := string(cleanURL([]byte(tt.in))); got != tt.want {
			t.Errorf("cleanURL(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestReferenceLength_CountsTheCleanedURLAndTitle(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		definition, label string
		size              int
	}{
		{"[x]: /a\n", "x", 2},
		{"[ Foo  Bar ]: /\n", "foo bar", 1},
		{"[x]: <a b> \"t\"\n", "x", 4},
		{"[x]: /a&amp;b 't&amp;'\n", "x", 6},
		{"[x]: /a\\*b (t\\))\n", "x", 6},
		{"[x]: /&nGt; \"&#0;\"\n", "x", 10},
		{"[x]: /a\n\"tt\" x\n", "x", 4},
	} {
		n, label, size := referenceLength([]byte(tt.definition))
		if n == 0 || label != tt.label || size != tt.size {
			t.Errorf("referenceLength(%q) = %d, %q, %d, want a definition of %q and size %d", tt.definition, n, label, size, tt.label, tt.size)
		}
	}
	if n, _, _ := referenceLength([]byte("[ ]: /a\n")); n != 0 {
		t.Errorf("a blank label reads as a definition of %d bytes", n)
	}
}

func TestReferences_LookupStopsAtTheLimit(t *testing.T) {
	t.Parallel()

	refs := references{size: map[string]int{"x": 3, "y": 1}, limit: 7}
	for _, tt := range []struct {
		raw   string
		found bool
	}{
		{"x", true},
		{"X", true},
		{"x", false},
		{"y", true},
		{"y", false},
		{"z", false},
		{"", false},
	} {
		if got := refs.lookup(tt.raw); got != tt.found {
			t.Errorf("lookup(%q) after %d bytes = %v, want %v", tt.raw, refs.used, got, tt.found)
		}
	}
	if refs.used != 7 {
		t.Errorf("used = %d, want 7", refs.used)
	}
	long := references{size: map[string]int{strings.Repeat("a", maxLabelLength+1): 1}, limit: 7}
	if long.lookup(strings.Repeat("a", maxLabelLength+1)) {
		t.Errorf("a label of %d bytes is found", maxLabelLength+1)
	}
}
