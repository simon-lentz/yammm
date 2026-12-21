package cypher_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/schema/cypher"
)

func TestQuoteIdentifier(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ name, want string }{
		{"book_catalog__Publisher", "`book_catalog__Publisher`"},
		{"MATCH", "`MATCH`"},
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
		assert.Equal(t, tt.want, cypher.QuoteIdentifier(tt.name), "%q", tt.name)
	}
}
