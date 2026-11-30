package mapping

import "testing"

// QuoteIdentifier wraps a name in backticks and doubles each backtick inside
// it, so no name can close the quoting early.
func TestQuoteIdentifier(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ name, want string }{
		{"book_catalog__Publisher", "`book_catalog__Publisher`"},
		{"ORDER", "`ORDER`"},
		{"", "``"},
		{"a b", "`a b`"},
		{"a`b", "`a``b`"},
		{"``", "``````"},
		{"x`) DETACH DELETE n //", "`x``) DETACH DELETE n //`"},
		{`a\b`, "`a\\u005Cb`"},
		{`Q\u0041`, "`Q\\u005Cu0041`"},
		{`x\u0060) DETACH DELETE n //`, "`x\\u005Cu0060) DETACH DELETE n //`"},
		{`a\\u0041`, "`a\\u005C\\u005Cu0041`"},
	} {
		if got := QuoteIdentifier(tt.name); got != tt.want {
			t.Errorf("QuoteIdentifier(%q) = %q, want %q", tt.name, got, tt.want)
		}
	}
}
