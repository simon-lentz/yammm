package path

import (
	"strings"
	"testing"
)

func TestRoot(t *testing.T) {
	if got, want := Root.String(), "$"; got != want {
		t.Errorf("got %v, want %v", got, want)
	}
}

// TestPath_KeepsItsTextAsWritten holds the verbatim rule: a path's String is
// its text, including text the methods would spell another way and the empty
// text, and a method appends to that text as it is.
func TestPath_KeepsItsTextAsWritten(t *testing.T) {
	for _, text := range []string{"", "$", "$.a", `$["a"]`, "$[ 0 ]", "not a path", "$\xff"} {
		if got, want := Path(text).String(), text; got != want {
			t.Errorf("got %v, want %v", got, want)
		}
	}
	if got, want := Path(`$["a"]`).Key("b").String(), `$["a"].b`; got != want {
		t.Errorf("got %v, want %v", got, want)
	}
	if got, want := Path("").Key("b").String(), ".b"; got != want {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestPath_Index(t *testing.T) {
	tests := []struct {
		name     string
		build    func() Path
		expected string
	}{
		{
			name:     "single index",
			build:    func() Path { return Root.Index(0) },
			expected: "$[0]",
		},
		{
			name:     "nested index",
			build:    func() Path { return Root.Index(0).Index(1) },
			expected: "$[0][1]",
		},
		{
			name:     "large index",
			build:    func() Path { return Root.Index(1000000) },
			expected: "$[1000000]",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := tt.build()
			if got, want := b.String(), tt.expected; got != want {
				t.Errorf("got %v, want %v", got, want)
			}
		})
	}
}

func TestPath_Key(t *testing.T) {
	tests := []struct {
		name     string
		key      string
		expected string
	}{
		{
			name:     "simple identifier",
			key:      "name",
			expected: "$.name",
		},
		{
			name:     "underscore prefix",
			key:      "_private",
			expected: "$._private",
		},
		{
			name:     "with digits",
			key:      "item1",
			expected: "$.item1",
		},
		{
			name:     "camelCase",
			key:      "firstName",
			expected: "$.firstName",
		},
		{
			name:     "with spaces",
			key:      "with spaces",
			expected: `$["with spaces"]`,
		},
		{
			name:     "starts with digit",
			key:      "1st",
			expected: `$["1st"]`,
		},
		{
			name:     "empty key",
			key:      "",
			expected: `$[""]`,
		},
		{
			name:     "special characters",
			key:      "a.b.c",
			expected: `$["a.b.c"]`,
		},
		{
			name:     "with quotes",
			key:      `say "hello"`,
			expected: `$["say \"hello\""]`,
		},
		{
			name:     "with backslash",
			key:      `path\to\file`,
			expected: `$["path\\to\\file"]`,
		},
		{
			name:     "with newline",
			key:      "line1\nline2",
			expected: `$["line1\nline2"]`,
		},
		{
			name:     "with tab",
			key:      "col1\tcol2",
			expected: `$["col1\tcol2"]`,
		},
		{
			name:     "unicode",
			key:      "日本語",
			expected: `$["日本語"]`,
		},
		{
			name:     "hyphen",
			key:      "my-key",
			expected: `$["my-key"]`,
		},
		{
			name:     "invalid UTF-8 is written as U+FFFD, as the grammar reads it",
			key:      "a\xffb",
			expected: "$[\"a\uFFFDb\"]",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := Root.Key(tt.key)
			if got, want := b.String(), tt.expected; got != want {
				t.Errorf("got %v, want %v", got, want)
			}
		})
	}
}

// refusesNegativeIndex names the refusal in Path.Index's panic message.
const refusesNegativeIndex = "Index: negative index"

// wantPanic runs call and asserts it panicked with a string message naming what.
func wantPanic(t *testing.T, what string, call func()) {
	t.Helper()
	defer func() {
		r := recover()
		if r == nil {
			t.Errorf("no panic; want a refusal naming %q", what)
			return
		}
		msg, ok := r.(string)
		if !ok {
			t.Errorf("panic value is %T; want a string", r)
			return
		}
		if !strings.Contains(msg, what) {
			t.Errorf("panic message %q does not name %q", msg, what)
		}
	}()
	call()
}

// TestPath_IndexRefusesANegativeIndex holds Index to the grammar its own
// output must satisfy, which spells no negative index.
func TestPath_IndexRefusesANegativeIndex(t *testing.T) {
	wantPanic(t, refusesNegativeIndex, func() { _ = Root.Index(-1) })
}

func TestPath_Chaining(t *testing.T) {
	tests := []struct {
		name     string
		build    func() Path
		expected string
	}{
		{
			name: "key then index",
			build: func() Path {
				return Root.Key("items").Index(0)
			},
			expected: "$.items[0]",
		},
		{
			name: "index then key",
			build: func() Path {
				return Root.Index(0).Key("name")
			},
			expected: "$[0].name",
		},
		{
			name: "complex path",
			build: func() Path {
				return Root.Key("data").Key("users").Index(0).Key("profile").Key("address")
			},
			expected: "$.data.users[0].profile.address",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := tt.build()
			if got, want := b.String(), tt.expected; got != want {
				t.Errorf("got %v, want %v", got, want)
			}
		})
	}
}

func TestPath_Immutability(t *testing.T) {
	// Verify that each method returns a new path without modifying the original
	root := Root
	child1 := root.Key("a")
	child2 := root.Key("b")

	if got, want := root.String(), "$"; got != want {
		t.Errorf("got %v, want %v", got, want)
	}
	if got, want := child1.String(), "$.a"; got != want {
		t.Errorf("got %v, want %v", got, want)
	}
	if got, want := child2.String(), "$.b"; got != want {
		t.Errorf("got %v, want %v", got, want)
	}

	// Further verify with Index
	grandchild := child1.Index(0)
	if got, want := child1.String(), "$.a"; got != want {
		t.Errorf("got %v, want %v", got, want)
	}
	if got, want := grandchild.String(), "$.a[0]"; got != want {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestPath_EdgeCases(t *testing.T) {
	t.Run("control characters", func(t *testing.T) {
		// Test control character escaping
		b := Root.Key("\x00\x01\x1f")
		s := b.String()
		if !strings.Contains(s, `\u0000`) {
			t.Errorf("%q does not contain %q", s, `\u0000`)
		}
		if !strings.Contains(s, `\u0001`) {
			t.Errorf("%q does not contain %q", s, `\u0001`)
		}
		if !strings.Contains(s, `\u001f`) {
			t.Errorf("%q does not contain %q", s, `\u001f`)
		}
	})

	t.Run("a lone control character", func(t *testing.T) {
		if got, want := Root.Key("\x1f").String(), `$["\u001f"]`; got != want {
			t.Errorf("got %v, want %v", got, want)
		}
	})

	t.Run("carriage return", func(t *testing.T) {
		b := Root.Key("a\rb")
		if got, want := b.String(), `$["a\rb"]`; got != want {
			t.Errorf("got %v, want %v", got, want)
		}
	})

	t.Run("backspace escape", func(t *testing.T) {
		b := Root.Key("a\bb")
		if got, want := b.String(), `$["a\bb"]`; got != want {
			t.Errorf("got %v, want %v", got, want)
		}
	})

	t.Run("form feed escape", func(t *testing.T) {
		b := Root.Key("a\fb")
		if got, want := b.String(), `$["a\fb"]`; got != want {
			t.Errorf("got %v, want %v", got, want)
		}
	})

	t.Run("very long key", func(t *testing.T) {
		longKey := make([]byte, 10000)
		for i := range longKey {
			longKey[i] = 'a'
		}
		b := Root.Key(string(longKey))
		if got := len(b.String()); got != 10002 {
			t.Errorf("len = %d, want %d", got, 10002)
		}
	})
}
