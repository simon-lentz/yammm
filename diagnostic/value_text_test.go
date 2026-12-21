package diagnostic_test

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/diagnostic"
)

func TestQuoteValue_CutsLongTextToWholeCharacters(t *testing.T) {
	t.Parallel()
	a31, a32 := strings.Repeat("a", 31), strings.Repeat("a", 32)
	badBytes := `"` + strings.Repeat(`\xff`, 32) + `"… (40 bytes)`
	for _, row := range []struct{ in, quoted, plain string }{
		{"", `""`, ""},
		{"abc", `"abc"`, "abc"},
		{a32, `"` + a32 + `"`, a32},
		{a32 + "b", `"` + a32 + `"… (33 bytes)`, a32 + "… (33 bytes)"},
		{a31 + "é", `"` + a31 + `"… (33 bytes)`, a31 + "… (33 bytes)"},
		{"a\xffb", `"a\xffb"`, `"a\xffb"`},
		{strings.Repeat("\xff", 40), badBytes, badBytes},
		{strings.Repeat("z", 100000), `"` + strings.Repeat("z", 32) + `"… (100000 bytes)`, strings.Repeat("z", 32) + "… (100000 bytes)"},
	} {
		quoted, plain := diagnostic.QuoteValue(row.in), diagnostic.CutValue(row.in)
		assert.Equal(t, row.quoted, quoted, "QuoteValue(%.40q)", row.in)
		assert.Equal(t, row.plain, plain, "CutValue(%.40q)", row.in)
		assert.True(t, utf8.ValidString(quoted) && utf8.ValidString(plain), "%.40q renders as valid UTF-8", row.in)
	}
}
