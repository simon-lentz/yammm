package graph

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/internal/value"
)

// FormatKey renders primary key components as the JSON array text of a graph address: FormatKey("us", 12345)
// is `["us",12345]`. It renders each value as [encoding/json] does and canonicalizes nothing, so a Date key
// takes its stored text, not a [time.Time]. FormatKey() is `null`, which [ParseKey] refuses. FormatKey panics
// on a value encoding/json cannot write, such as a channel or a time.Time outside years 0 to 9999.
func FormatKey(values ...any) string {
	data, err := json.Marshal(values)
	if err != nil {
		panic(fmt.Sprintf("graph.FormatKey: failed to marshal key values: %v", err))
	}
	return string(data)
}

// ParseKey reads a [FormatKey] string back into its components: string, int64, float64, bool and nil. A
// number with '.', 'e' or 'E' is a float64 and any other an int64, so FormatKey's text for the float64 5
// reads back as the int64 5. It refuses a string that is not exactly one JSON array, a component that is an
// array or object, and a number that no int64 or finite float64 holds.
func ParseKey(s string) ([]any, error) {
	raw, err := decodeKeyArray(s)
	if err != nil {
		return nil, err
	}
	out := make([]any, len(raw))
	for i, v := range raw {
		read := value.Read(v)
		switch n := read.(type) {
		case []any, map[string]any:
			return nil, fmt.Errorf("graph.ParseKey: component %d is not a scalar: %T", i, read)
		case json.Number:
			if value.IsIntegerLiteral(n) {
				return nil, fmt.Errorf("graph.ParseKey: component %d is an integer literal no int64 holds: %v", i, diagnostic.CutValue(string(n)))
			}
			return nil, fmt.Errorf("graph.ParseKey: component %d is a number literal no finite float64 holds: %v", i, diagnostic.CutValue(string(n)))
		}
		out[i] = read
	}
	return out, nil
}

// decodeKeyArray decodes s as exactly one JSON array. It leaves each number as a json.Number, since a float64
// would round an integer past 2^53.
func decodeKeyArray(s string) ([]any, error) {
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	var out []any
	if err := dec.Decode(&out); err != nil {
		return nil, fmt.Errorf("graph: parsing key %s: %w", diagnostic.QuoteValue(s), err)
	}
	if out == nil {
		return nil, fmt.Errorf("graph: parsing key %s: want a JSON array", diagnostic.QuoteValue(s))
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("graph: parsing key %s: trailing content after the array", diagnostic.QuoteValue(s))
	}
	return out, nil
}
