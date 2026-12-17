package path

import (
	"math"
	"testing"
)

// FuzzParse holds that the reader does not panic, and that a path it accepts writes a form it reads back to
// itself.
func FuzzParse(f *testing.F) {
	f.Add("$")
	f.Add("$.foo")
	f.Add("$.foo.bar")
	f.Add("$[0]")
	f.Add("$[42]")
	f.Add("$.items[0]")
	f.Add("$.items[0].name")
	f.Add(`$["complex key"]`)
	f.Add(`$["with spaces"]`)
	f.Add(`$["say \"hello\""]`)
	f.Add(`$["a.b.c"]`)

	f.Add("")
	f.Add("$.")
	f.Add("$[")
	f.Add("$[]")
	f.Add("$[]]")
	f.Add("$[[")
	f.Add(`$["`)
	f.Add(`$["\"]`)
	f.Add("$[-1]")
	f.Add("$[999999999999999999999]")
	f.Add("$\\")
	f.Add("$\x00")
	f.Add("$\xff")

	f.Add("$.日本語")
	f.Add(`$["emoji🎉"]`)
	f.Add("$.αβγ")

	f.Fuzz(func(t *testing.T, input string) {
		b, err := parse(input)
		if err != nil {
			return
		}
		s := b.String()
		again, err := parse(s)
		if err != nil {
			t.Fatalf("parse(%q) succeeded, but its String %q does not parse: %v", input, s, err)
		}
		if again.String() != s {
			t.Fatalf("parse(%q).String() = %q, which reparses as %q", input, s, again.String())
		}
	})
}

// FuzzPathRoundTrip holds that a path the methods build is one the grammar reads back, and that a negative
// index panics.
func FuzzPathRoundTrip(f *testing.F) {
	f.Add("name", 0)
	f.Add("with \"quotes\" and \\", 3)
	f.Add("\xffkey", math.MaxInt32)
	f.Add("\x01\u2028", math.MaxInt)
	f.Add("k", -1)

	f.Fuzz(func(t *testing.T, key string, idx int) {
		build := func() Path { return Root.Key(key).Index(idx).Key(key) }
		if idx < 0 {
			wantPanic(t, refusesNegativeIndex, func() { _ = build() })
			return
		}
		s := build().String()
		parsed, err := parse(s)
		if err != nil {
			t.Fatalf("parse(%q): %v", s, err)
		}
		if got := parsed.String(); got != s {
			t.Fatalf("round trip changed %q to %q", s, got)
		}
	})
}

func FuzzParseQuotedString(f *testing.F) {
	f.Add(`"hello"`)
	f.Add(`"with \"escape\""`)
	f.Add(`"\n\r\t"`)
	f.Add(`"\u0041"`)
	f.Add(`"`)
	f.Add(`"unterminated`)
	f.Add(`"\`)
	f.Add(`"\x"`)
	f.Add(`"\u"`)
	f.Add(`"\u00"`)
	f.Add(`"\uZZZZ"`)
	f.Add(`""`)

	f.Fuzz(func(t *testing.T, input string) {
		_, _, _ = parseQuotedString(input, 0)
	})
}
