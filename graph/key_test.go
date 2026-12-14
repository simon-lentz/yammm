package graph_test

import (
	"testing"
	"time"

	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/internal/instancetest"
	"github.com/simon-lentz/yammm/schema"
)

func TestFormatKey(t *testing.T) {
	tests := []struct {
		name   string
		values []any
		want   string
	}{
		{
			name:   "single string",
			values: []any{"ABC123"},
			want:   `["ABC123"]`,
		},
		{
			name:   "single int",
			values: []any{42},
			want:   `[42]`,
		},
		{
			name:   "composite string and int",
			values: []any{"us", 12345},
			want:   `["us",12345]`,
		},
		{
			name:   "empty slice spread",
			values: []any{},
			want:   `[]`,
		},
		{
			// A variadic given nothing is a nil slice, which marshals to null.
			name:   "no arguments",
			values: nil,
			want:   `null`,
		},
		{
			name:   "string with quotes",
			values: []any{`He said "hello"`},
			want:   `["He said \"hello\""]`,
		},
		{
			name:   "string with backslash",
			values: []any{`path\to\file`},
			want:   `["path\\to\\file"]`,
		},
		{
			name:   "string with brackets",
			values: []any{"[abc]"},
			want:   `["[abc]"]`,
		},
		{
			name:   "float value",
			values: []any{3.14159},
			want:   `[3.14159]`,
		},
		{
			name:   "boolean value",
			values: []any{true},
			want:   `[true]`,
		},
		{
			name:   "nil value",
			values: []any{nil},
			want:   `[null]`,
		},
		{
			name:   "unicode string",
			values: []any{"日本語"},
			want:   `["日本語"]`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := graph.FormatKey(tt.values...)
			if got != tt.want {
				t.Errorf("graph.FormatKey() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestFormatKey_PanicOnUnmarshalable(t *testing.T) {
	defer func() {
		if r := recover(); r == nil {
			t.Error("graph.FormatKey should panic on unmarshalable value")
		}
	}()

	ch := make(chan int)
	graph.FormatKey(ch)
}

func timestampKeySchema(t *testing.T) schema.Schema {
	t.Helper()
	s, err := schema.LoadString(t.Context(), `schema "stamped"

type Event {
	observed_at Timestamp primary
}
`, "stamped.yammm")
	if err != nil {
		t.Fatalf("building the timestamp-key schema: %s", err)
	}
	return s
}

// A Timestamp key written as text and the same instant as a time.Time are one instance.
func TestGraph_TimestampKeyIdentityIsCanonical(t *testing.T) {
	tests := []struct {
		spelling      string
		wantDuplicate bool
	}{
		{"2020-01-02T03:04:05Z", true},
		{"2020-01-02T03:04:05+00:00", true},
		{"2020-01-02T03:04:05.500Z", true},
	}

	for _, tt := range tests {
		t.Run(tt.spelling, func(t *testing.T) {
			s := timestampKeySchema(t)
			parsed, err := time.Parse(time.RFC3339, tt.spelling)
			if err != nil {
				t.Fatalf("parse %q: %v", tt.spelling, err)
			}

			g := graph.New(s)
			first := instancetest.Valid(t, s, "Event", map[string]any{"observed_at": tt.spelling})
			if err := g.Add(t.Context(), first); err != nil {
				t.Fatalf("adding the string-keyed instance: %s", err)
			}

			second := instancetest.Valid(t, s, "Event", map[string]any{"observed_at": parsed})
			addErr := g.Add(t.Context(), second)

			if gotDuplicate := addErr != nil; gotDuplicate != tt.wantDuplicate {
				t.Errorf("adding the time.Time-keyed instance: duplicate=%v, want %v (%s)",
					gotDuplicate, tt.wantDuplicate, addErr)
			}
		})
	}
}
