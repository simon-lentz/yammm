package parse

import (
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/raceskip"
)

func TestUnquote(t *testing.T) {
	t.Parallel()
	for literal, want := range map[string]string{
		`"a"`:            `a`,
		`'a'`:            `a`,
		`"\b\t\n\f\r\0"`: "\b\t\n\f\r\x00",
		`"\x41"`:         `A`,
		`"\u00e9"`:       "é",
		`"\""`:           `"`,
		`"\'"`:           `'`,
		`'\''`:           `'`,
		`'a"b'`:          `a"b`,
		`"a'b"`:          `a'b`,
		`'\012'`:         "\x0012",
		`"café"`:         "café",
		`"\xef\xbf\xbd"`: "\uFFFD",
		`"\x7f"`:         "\x7f",
	} {
		got, err := unquote(literal)
		require.NoError(t, err, literal)
		assert.Equal(t, want, got, literal)
	}
	// A literal with text the source rules refuse comes back as written, with no stand-in character.
	for literal, written := range map[string]string{
		"\"\xffb\"":      "\xffb",
		"\"a\xe2\x82b\"": "a\xe2\x82b",
		"\"\x00b\"":      "\x00b",
		"\"\uFEFFb\"":    "\uFEFFb",
		"\"\\xc3\xa9\"":  "é",
		"\"\xc3\\xa9\"":  "é",
	} {
		got, err := unquote(literal)
		require.ErrorIs(t, err, errRefusedText, "%q", literal)
		assert.Equal(t, written, got, "%q", literal)
	}
	for _, literal := range []string{`"\x"`, `"\x4"`, `"\xZZ"`, `"\u12"`, `"\uZZZZ"`, `"\uD800"`, `"\q"`, `"\"`} {
		_, err := unquote(literal)
		require.ErrorIs(t, err, errUnquoteSyntax, literal)
	}
	for _, literal := range []string{`"\xff"`, `"\x80"`, `"a\x80"`, `"\xc3"`, `"\xc3\x41"`} {
		_, err := unquote(literal)
		require.ErrorIs(t, err, errUnquoteUTF8, literal)
	}
}

// Every character of the literal prints, unquote reads it back as the value, and the lexer reads it as one
// STRING.
func TestQuote_UnquoteReadsTheValueBack(t *testing.T) {
	t.Parallel()
	// The characters are read on one goroutine, and the detector multiplies each read.
	raceskip.Skip(t)
	values := []string{"", "m", `say "hi"`, `a\b`, "a\r\nb", "nul\x00", "mark\uFEFF", "tab\t", "bs\b", "ff\f", "tag\U000E0001", "it's", "é😀"}
	for _, v := range values {
		toks := Lex(Quote(v))
		require.Len(t, toks, 1, "%q", v)
		assert.Equal(t, "STRING", toks[0].Kind, "%q", v)
	}
	for r := rune(0); r <= utf8.MaxRune; r++ {
		if utf8.ValidRune(r) {
			values = append(values, string(r))
		}
	}
	for _, v := range values {
		// A testify call per character would take the test's whole time.
		if got, err := unquote(Quote(v)); err != nil || got != v {
			t.Fatalf("unquote(Quote(%q)) = %q, %v", v, got, err)
		}
		if strings.ContainsFunc(Quote(v), func(r rune) bool { return !unicode.IsPrint(r) }) {
			t.Fatalf("Quote(%q) = %+q writes a character that does not print", v, Quote(v))
		}
	}
}
