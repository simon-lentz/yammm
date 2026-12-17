// Package anchor derives the anchor of a Markdown heading.
package anchor

import (
	"strconv"
	"strings"
	"unicode"
)

// Allocator hands out the anchors of one document's headings, in order, as GitHub does: the slug of the heading text, and on a repeat the slug
// suffixed -1, -2, and so on. It skips a suffixed form an earlier heading holds.
type Allocator struct {
	occurrences map[string]int
}

// Allocate returns the anchor of the next heading, whose text is heading.
func (a *Allocator) Allocate(heading string) string {
	if a.occurrences == nil {
		a.occurrences = map[string]int{}
	}
	base := slug(heading)
	result := base
	for {
		if _, taken := a.occurrences[result]; !taken {
			break
		}
		a.occurrences[base]++
		result = base + "-" + strconv.Itoa(a.occurrences[base])
	}
	a.occurrences[result] = 0
	return result
}

// slug derives a heading's anchor as GitHub does: lowercased, every character outside \p{Word}, the hyphen
// and the space removed, and each space made a hyphen. Lowercasing maps U+0130 to "i" and a combining dot, as
// GitHub's full case mapping does.
func slug(heading string) string {
	var b strings.Builder
	b.Grow(len(heading))
	for _, r := range strings.ToLower(strings.ReplaceAll(heading, "\u0130", "i\u0307")) {
		switch {
		case r == ' ':
			b.WriteByte('-')
		case r == '-' || isWordRune(r):
			b.WriteRune(r)
		}
	}
	return b.String()
}

// isWordRune reports whether r is in GitHub's \p{Word}, the two join controls included.
func isWordRune(r rune) bool {
	return r == '\u200c' || r == '\u200d' || unicode.In(r, unicode.L, unicode.M, unicode.Nd, unicode.Nl, unicode.Pc, unicode.Other_Alphabetic)
}
