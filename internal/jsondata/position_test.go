package jsondata_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/source"
	"github.com/simon-lentz/yammm/location"
)

// Every position must be one of the bytes passed in, and an element's must be its opening brace. A comment, a
// line break and a malformed byte each shift a naive count.
func TestParse_PlacesEachPositionInTheBytesPassedIn(t *testing.T) {
	t.Parallel()
	// The runes straddle the marks of [source.Text].
	long := strings.Repeat("é", 300)
	for name, doc := range map[string]string{
		"an empty document":                "",
		"one line":                         `{"Person": [{"name": "ada", "name": 1}]}`,
		"a byte order mark":                "\uFEFF" + `{"Person": [{"name": "ada", "name": 1}]}`,
		"line feeds":                       "{\n  \"Person\": [\n    {\"name\": \"ada\", \"name\": 1},\n    5\n  ]\n}\n",
		"carriage returns and line feeds":  "{\r\n  \"Person\": [\r\n    {\"name\": \"ada\", \"name\": 1},\r\n    5\r\n  ]\r\n}\r\n",
		"bare carriage returns":            "{\r  \"Person\": [{}, 5],\r  \"x\": []\r}\r",
		"multibyte runes":                  "{\n  \"Kafé\": [],\n  \"T\": [\n    {\"naïve\": \"élan\", \"naïve\": 1}\n  ]\n}\n",
		"multibyte runes in a value":       "{\"T\": [{\"a\": \"日本語のテキスト\", \"a\": 1}]}",
		"astral runes":                     "{\"T\": [{\"e\": \"\U0001F600\U0001F600x\", \"e\": 1}]}",
		"blank lines":                      "{\n\n\n  \"A\": [5]\n\n}\n",
		"a final line feed":                "{\"T\": [\n",
		"a final carriage return":          "{\"T\": [{}],\r",
		"a final break of two bytes":       "{\"T\": [{}],\r\n",
		"a truncated rune":                 "\xe2\x82",
		"a stray continuation byte":        "a\x80b",
		"an encoded surrogate":             "\xed\xa0\x80",
		"a malformed byte at a line start": "{\"T\": [{}],\n\x80b}",
		"malformed bytes in a document":    "{\"A\": [\x80\x80]}",
		"a long line":                      `{"T": [{"s": "` + long + `", "a": 1, "a": 2, "b": "` + long + `", "b": 3}]}`,
		"a long line before another":       `{"T": [{"s": "` + long + `", "a": 1, "a": 2}],` + "\n" + `"U": 5}`,
		"comments":                         "// é\n{/* k */\"T\": /* note */ [/* first */{\"a\": 1}, {\"a\": 1, \"a\": 2}]} // end",
		"block comments over lines":        "/* a\nb */{\"T\": [/* a\r\nb */{}, /* a\rb */{}, 5]}",
		"trailing commas":                  `{"T": [{"a": [1, 2,], "b": {"c": 3,},}, 5,],}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			parsed, result := parseDoc(t, doc)
			text := source.NewText([]byte(doc))
			var points []location.Position
			for issue := range result.Issues() {
				if issue.HasSpan() {
					points = append(points, issue.Span().Start)
				}
			}
			for _, batch := range parsed {
				for _, e := range batch.Elements {
					start := e.Provenance.Span().Start
					points = append(points, start)
					assert.Equal(t, byte('{'), doc[start.Offset], "an element at %v", start)
				}
			}
			require.NotEmpty(t, points)
			for _, p := range points {
				assert.Equal(t, text.Position(p.Offset), p)
			}
		})
	}
}
