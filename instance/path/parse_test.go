package path

import (
	"strings"
	"testing"
)

func TestParse_ValidPaths(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{
			name:     "root only",
			input:    "$",
			expected: "$",
		},
		{
			name:     "single key",
			input:    "$.name",
			expected: "$.name",
		},
		{
			name:     "nested keys",
			input:    "$.a.b.c",
			expected: "$.a.b.c",
		},
		{
			name:     "array index",
			input:    "$[0]",
			expected: "$[0]",
		},
		{
			name:     "key then index",
			input:    "$.items[0]",
			expected: "$.items[0]",
		},
		{
			name:     "index then key",
			input:    "$[0].name",
			expected: "$[0].name",
		},
		{
			name:     "bracket notation key",
			input:    `$["with spaces"]`,
			expected: `$["with spaces"]`,
		},
		{
			name:     "bracket notation key with dot",
			input:    `$["a.b.c"]`,
			expected: `$["a.b.c"]`,
		},
		{
			name:     "escaped quote in key",
			input:    `$["say \"hello\""]`,
			expected: `$["say \"hello\""]`,
		},
		{
			name:     "escaped backslash in key",
			input:    `$["path\\to\\file"]`,
			expected: `$["path\\to\\file"]`,
		},
		{
			name:     "newline escape",
			input:    `$["line1\nline2"]`,
			expected: `$["line1\nline2"]`,
		},
		{
			name:     "tab escape",
			input:    `$["col1\tcol2"]`,
			expected: `$["col1\tcol2"]`,
		},
		{
			name:     "carriage return escape",
			input:    `$["a\rb"]`,
			expected: `$["a\rb"]`,
		},
		{
			name:     "backspace escape",
			input:    `$["a\bb"]`,
			expected: `$["a\bb"]`,
		},
		{
			name:     "form feed escape",
			input:    `$["a\fb"]`,
			expected: `$["a\fb"]`,
		},
		{
			name:     "unicode escape",
			input:    `$["\u0041"]`,
			expected: `$.A`, // \u0041 = 'A', which is identifier-safe
		},
		{
			name:     "underscore key",
			input:    "$._private",
			expected: "$._private",
		},
		{
			name:     "key with digits",
			input:    "$.item123",
			expected: "$.item123",
		},
		{
			name:     "multiple indices",
			input:    "$[0][1][2]",
			expected: "$[0][1][2]",
		},
		{
			name:     "max int64 array index",
			input:    "$[9223372036854775807]",
			expected: "$[9223372036854775807]",
		},
		// Structural depth and mixed-segment shapes.
		{
			name:     "deeply nested keys",
			input:    "$.a.b.c.d.e.f.g.h.i.j",
			expected: "$.a.b.c.d.e.f.g.h.i.j",
		},
		{
			name:     "many indices",
			input:    "$[0][1][2][3][4][5][6][7][8][9]",
			expected: "$[0][1][2][3][4][5][6][7][8][9]",
		},
		{
			name:     "mixed nesting",
			input:    "$.data[0].items[1].value[2].name",
			expected: "$.data[0].items[1].value[2].name",
		},
		// Unicode in quoted keys.
		{
			name:     "CJK characters",
			input:    `$["日本語"]`,
			expected: `$["日本語"]`,
		},
		{
			name:     "emoji",
			input:    `$["🎉"]`,
			expected: `$["🎉"]`,
		},
		{
			name:     "arabic",
			input:    `$["مرحبا"]`,
			expected: `$["مرحبا"]`,
		},
		{
			name:     "mixed unicode and ascii",
			input:    `$["hello世界"]`,
			expected: `$["hello世界"]`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, err := parse(tt.input)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got, want := b.String(), tt.expected; got != want {
				t.Errorf("got %v, want %v", got, want)
			}
		})
	}
}

func TestParse_InvalidPaths(t *testing.T) {
	tests := []struct {
		name   string
		input  string
		errMsg string
	}{
		{
			name:   "empty string",
			input:  "",
			errMsg: "empty path",
		},
		{
			name:   "missing dollar",
			input:  "name",
			errMsg: "path must start with '$'",
		},
		{
			name:   "dot without key",
			input:  "$.",
			errMsg: "unexpected end",
		},
		{
			name:   "empty bracket",
			input:  "$[]",
			errMsg: "unexpected character",
		},
		{
			name:   "negative array index",
			input:  "$[-1]",
			errMsg: "negative array index",
		},
		{
			name:   "negative array index large",
			input:  "$[-100]",
			errMsg: "negative array index",
		},
		{
			name:   "unclosed bracket",
			input:  "$[0",
			errMsg: "expected ']'",
		},
		{
			name:   "unclosed string",
			input:  `$["hello`,
			errMsg: "unterminated string",
		},
		{
			name:   "invalid escape",
			input:  `$["\x"]`,
			errMsg: "unknown escape",
		},
		{
			name:   "incomplete unicode escape",
			input:  `$["\u00`,
			errMsg: "incomplete unicode escape",
		},
		{
			name:   "a non-ASCII character names its rune",
			input:  "$\u00e9",
			errMsg: "'\u00e9'",
		},
		{
			name:   "an invalid byte at the top level is quoted as one byte",
			input:  "$\xff",
			errMsg: `unexpected character "\xff" at position 1`,
		},
		{
			name:   "a real U+FFFD names its rune, not its first byte",
			input:  "$\ufffd",
			errMsg: "unexpected character '\ufffd' at position 1",
		},
		{
			name:   "a non-ASCII character in a bracket names its rune",
			input:  "$[\u00e9]",
			errMsg: "unexpected character '\u00e9' in bracket",
		},
		{
			name:   "an invalid byte in a bracket is quoted as one byte",
			input:  "$[\xff]",
			errMsg: `unexpected character "\xff" in bracket`,
		},
		{
			name:   "an unknown escape of a non-ASCII character names its rune",
			input:  "$[\"\\\u00e9\"]",
			errMsg: "unknown escape sequence: a backslash then '\u00e9'",
		},
		{
			name:   "an unknown escape of an invalid byte is quoted as one byte",
			input:  "$[\"\\\xff\"]",
			errMsg: `unknown escape sequence: a backslash then "\xff"`,
		},
		{
			name:   "a non-ASCII character starting a key names its rune",
			input:  "$.\u00e9",
			errMsg: "identifier must start with letter or underscore, got '\u00e9'",
		},
		{
			name:   "an invalid byte starting a key is quoted as one byte",
			input:  "$.\xff",
			errMsg: `identifier must start with letter or underscore, got "\xff"`,
		},
		{
			name:   "a real U+FFFD starting a key names its rune",
			input:  "$.\ufffd",
			errMsg: "identifier must start with letter or underscore, got '\ufffd'",
		},
		{
			name:   "a control character starting a key is escaped, not written raw",
			input:  "$.\n",
			errMsg: `identifier must start with letter or underscore, got '\n'`,
		},
		{
			name:   "a high surrogate then a backslash at the end of the path",
			input:  `$["\ud83d\`,
			errMsg: `unpaired surrogate \ud83d`,
		},
		{
			name:   "invalid unicode escape",
			input:  `$["\uGGGG"]`,
			errMsg: "invalid unicode",
		},
		{
			name:   "unexpected character",
			input:  "$ .name",
			errMsg: "unexpected character",
		},
		{
			name:   "double dot",
			input:  "$..name",
			errMsg: "identifier must start",
		},
		{
			name:   "unexpected character after dollar",
			input:  "$a",
			errMsg: "unexpected character",
		},
		{
			name:   "quoted key missing close bracket",
			input:  `$["key"`,
			errMsg: "expected ']' after string key",
		},
		{
			name:   "bracket with unexpected character",
			input:  "$[@]",
			errMsg: "unexpected character",
		},
		{
			name:   "int64-min array index",
			input:  "$[-9223372036854775808]",
			errMsg: "negative array index",
		},
		{
			name:   "array index overflows int",
			input:  "$[92233720368547758070]",
			errMsg: "invalid integer",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := parse(tt.input)
			if err == nil {
				t.Fatal("want an error, got none")
			}
			if !strings.Contains(err.Error(), tt.errMsg) {
				t.Errorf("%q does not contain %q", err.Error(), tt.errMsg)
			}
		})
	}
}

func TestParse_RoundTrip(t *testing.T) {
	// Test that parsing the output of String() produces the same result
	paths := []Path{
		Root,
		Root.Key("name"),
		Root.Key("a").Key("b").Key("c"),
		Root.Index(0),
		Root.Index(0).Index(1),
		Root.Key("items").Index(0),
		Root.Key("data").Key("users").Index(0).Key("profile"),
		Root.Key("a\xffb"),
	}

	for _, original := range paths {
		t.Run(original.String(), func(t *testing.T) {
			str := original.String()
			parsed, err := parse(str)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got, want := parsed.String(), str; got != want {
				t.Errorf("got %v, want %v", got, want)
			}
		})
	}
}

func TestParseIdentifier(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		pos      int
		expected string
		newPos   int
		wantErr  bool
	}{
		{
			name:     "simple",
			input:    "name.other",
			pos:      0,
			expected: "name",
			newPos:   4,
		},
		{
			name:     "with underscore",
			input:    "_private",
			pos:      0,
			expected: "_private",
			newPos:   8,
		},
		{
			name:     "with digits",
			input:    "item123",
			pos:      0,
			expected: "item123",
			newPos:   7,
		},
		{
			name:    "starts with digit",
			input:   "123abc",
			pos:     0,
			wantErr: true,
		},
		{
			name:    "empty",
			input:   "",
			pos:     0,
			wantErr: true,
		},
		{
			name:     "from middle",
			input:    "$.name",
			pos:      2,
			expected: "name",
			newPos:   6,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			id, newPos, err := parseIdentifier(tt.input, tt.pos)
			if tt.wantErr {
				if err == nil {
					t.Fatal("want an error, got none")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got, want := id, tt.expected; got != want {
				t.Errorf("got %v, want %v", got, want)
			}
			if got, want := newPos, tt.newPos; got != want {
				t.Errorf("got %v, want %v", got, want)
			}
		})
	}
}

func TestParseQuotedString(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		pos      int
		expected string
		newPos   int
		wantErr  bool
	}{
		{
			name:     "simple",
			input:    `"hello"`,
			pos:      0,
			expected: "hello",
			newPos:   7,
		},
		{
			name:     "with escaped quote",
			input:    `"say \"hi\""`,
			pos:      0,
			expected: `say "hi"`,
			newPos:   12,
		},
		{
			name:     "with escaped backslash",
			input:    `"path\\file"`,
			pos:      0,
			expected: `path\file`,
			newPos:   12,
		},
		{
			name:     "with newline",
			input:    `"line1\nline2"`,
			pos:      0,
			expected: "line1\nline2",
			newPos:   14,
		},
		{
			name:     "with unicode",
			input:    `"\u0041\u0042"`,
			pos:      0,
			expected: "AB",
			newPos:   14,
		},
		{
			name:    "unterminated",
			input:   `"hello`,
			pos:     0,
			wantErr: true,
		},
		{
			name:    "invalid escape",
			input:   `"\x"`,
			pos:     0,
			wantErr: true,
		},
		{
			name:     "an escaped solidus",
			input:    `"a\/b"`,
			pos:      0,
			expected: "a/b",
			newPos:   6,
		},
		{
			name:     "a surrogate pair",
			input:    `"\ud83d\ude00"`,
			pos:      0,
			expected: "\U0001F600",
			newPos:   14,
		},
		{name: "a lone high surrogate", input: `"\ud83d"`, pos: 0, wantErr: true},
		{name: "a lone low surrogate", input: `"\ude00"`, pos: 0, wantErr: true},
		{name: "a high surrogate before a non-surrogate", input: `"\ud83dA"`, pos: 0, wantErr: true},
		{name: "a raw control character", input: "\"a\x01b\"", pos: 0, wantErr: true},
		{name: "a raw newline", input: "\"a\nb\"", pos: 0, wantErr: true},
		{name: "a lone low surrogate before an escape", input: `"\ude00\u0041"`, pos: 0, wantErr: true},
		{name: "a high surrogate before an escaped non-surrogate", input: `"\ud83d\u0041"`, pos: 0, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			str, newPos, err := parseQuotedString(tt.input, tt.pos)
			if tt.wantErr {
				if err == nil {
					t.Fatal("want an error, got none")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got, want := str, tt.expected; got != want {
				t.Errorf("got %v, want %v", got, want)
			}
			if got, want := newPos, tt.newPos; got != want {
				t.Errorf("got %v, want %v", got, want)
			}
		})
	}
}
