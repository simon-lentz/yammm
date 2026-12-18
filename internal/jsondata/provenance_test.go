package jsondata

import (
	"testing"

	"github.com/simon-lentz/yammm/internal/clicode"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/yammmtest"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/location"
)

func parseForProvenance(t *testing.T, id location.SourceID, doc string) (map[string]Batch, diag.Result) {
	t.Helper()
	return Parse(t.Context(), id, []byte(doc))
}

func firstIssue(result diag.Result) (diag.Issue, bool) {
	for issue := range result.Issues() {
		return issue, true
	}
	return diag.Issue{}, false
}

func TestParse_RecordsProvenancePerInstance(t *testing.T) {
	id := yammmtest.Must(location.NewSourceID("test://data/people.json"))
	doc := "{\n  \"Person\": [\n    {\"name\": \"ada\"},\n    {\"name\": \"grace\"}\n  ],\n  \"Company\": [\n    {\"name\": \"acme\"}\n  ]\n}\n"

	parsed, result := parseForProvenance(t, id, doc)
	if diagtest.Err(result) != nil {
		t.Fatalf("parse: %s", result)
	}

	cases := []struct {
		typeName string
		index    int
		path     string
		line     int
		column   int
	}{
		{"Person", 0, "$.Person[0]", 3, 5},
		{"Person", 1, "$.Person[1]", 4, 5},
		{"Company", 0, "$.Company[0]", 7, 5},
	}
	for _, c := range cases {
		prov := parsed[c.typeName].Elements[c.index].Provenance
		if prov.IsZero() {
			t.Fatalf("%s[%d]: no provenance", c.typeName, c.index)
		}
		if got := prov.SourceName(); got != id.String() {
			t.Errorf("%s[%d]: source name %q, want %q", c.typeName, c.index, got, id.String())
		}
		if got := prov.Path().String(); got != c.path {
			t.Errorf("%s[%d]: path %q, want %q", c.typeName, c.index, got, c.path)
		}
		span := prov.Span()
		if span.Source != id {
			t.Errorf("%s[%d]: span source %v, want %v", c.typeName, c.index, span.Source, id)
		}
		if span.Start.Line != c.line || span.Start.Column != c.column {
			t.Errorf("%s[%d]: span at %d:%d, want %d:%d",
				c.typeName, c.index, span.Start.Line, span.Start.Column, c.line, c.column)
		}
		if span.Start != span.End {
			t.Errorf("%s[%d]: span is not a point: %+v", c.typeName, c.index, span)
		}
	}
}

// The decoder reports the offset of the comma, not of the element.
func TestParse_ProvenanceStartsPastTheSeparator(t *testing.T) {
	id := yammmtest.Must(location.NewSourceID("test://data/sep.json"))
	doc := `{"Person": [{"a": 1}, {"b": 2}]}`

	parsed, _ := parseForProvenance(t, id, doc)
	second := parsed["Person"].Elements[1].Provenance.Span().Start
	// Column 23 is the "{" of the second object.
	if second.Line != 1 || second.Column != 23 {
		t.Errorf("second element at %d:%d, want 1:23", second.Line, second.Column)
	}
}

// jsonc writes one space per comment byte, so a multibyte rune in a comment would shift every later column on
// its line. The element shares the comment's line, since on a later one the two measures agree.
func TestParse_ProvenanceCountsColumnsOverTheOriginalBytes(t *testing.T) {
	id := yammmtest.Must(location.NewSourceID("test://data/comment.json"))
	doc := `{"Person": [/* naïve */ {"a": 1}]}`

	parsed, result := parseForProvenance(t, id, doc)
	if diagtest.Err(result) != nil {
		t.Fatalf("parse: %s", result)
	}
	start := parsed["Person"].Elements[0].Provenance.Span().Start
	// The comment is 13 runes and 14 bytes, so a measure over jsonc's buffer gives column 26.
	if start.Line != 1 || start.Column != 25 {
		t.Errorf("element after a comment holding a multibyte rune: %d:%d, want 1:25", start.Line, start.Column)
	}
}

func TestParse_ProvenanceSkipsTheByteOrderMark(t *testing.T) {
	id := yammmtest.Must(location.NewSourceID("test://data/bom.json"))
	doc := string(rune(0xFEFF)) + `{"Person": [{"a": 1}]}`

	parsed, result := parseForProvenance(t, id, doc)
	if diagtest.Err(result) != nil {
		t.Fatalf("parse: %s", result)
	}
	start := parsed["Person"].Elements[0].Provenance.Span().Start
	// The mark is one rune, so the "{" of the element is the 14th.
	if start.Line != 1 || start.Column != 14 {
		t.Errorf("element after a byte order mark: %d:%d, want 1:14", start.Line, start.Column)
	}
}

func TestParse_DiagnosticsCarryASpan(t *testing.T) {
	id := yammmtest.Must(location.NewSourceID("test://data/bad.json"))
	cases := []struct {
		name string
		doc  string
		line int
	}{
		{"syntax error inside an element", "{\n  \"Person\": [\n    {oops}\n  ]\n}\n", 3},
		{"element is not an object", "{\n  \"Person\": [\n    42\n  ]\n}\n", 3},
		{"value is not an array", "{\n  \"Person\": 42\n}\n", 2},
		{"invalid type tag", "{\n  \"9bad\": []\n}\n", 2},
		{"root is not an object", "[\n]\n", 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, result := parseForProvenance(t, id, c.doc)
			first, ok := firstIssue(result)
			if !ok {
				t.Fatalf("no diagnostic")
			}
			if !first.HasSpan() {
				t.Fatalf("diagnostic %q carries no span", first.Message())
			}
			if first.Span().Source != id {
				t.Errorf("span source %v, want %v", first.Span().Source, id)
			}
			if got := first.Span().Start.Line; got != c.line {
				t.Errorf("span on line %d, want %d (%s)", got, c.line, first.Message())
			}
		})
	}
}

func TestParse_DiagnosticCodesAreStable(t *testing.T) {
	id := yammmtest.Must(location.NewSourceID("test://data/codes.json"))
	cases := []struct {
		name string
		doc  string
		code diag.Code
	}{
		{"malformed document", "not json", clicode.DataParse},
		{"root is an array", "[]", clicode.DataParse},
		{"lower case type name", `{"type": []}`, clicode.InvalidTypeTag},
		{"type name with a space", `{"a b": []}`, clicode.InvalidTypeTag},
		{"reserved datatype name", `{"List": []}`, clicode.InvalidTypeTag},
		{"reserved alias", `{"type.Person": []}`, clicode.InvalidTypeTag},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, result := parseForProvenance(t, id, c.doc)
			first, ok := firstIssue(result)
			if !ok {
				t.Fatalf("no diagnostic")
			}
			if got := first.Code(); got != c.code {
				t.Errorf("code %v, want %v (%s)", got, c.code, first.Message())
			}
		})
	}
}

func TestParse_PathIndexesTheDocumentNotTheResult(t *testing.T) {
	id := yammmtest.Must(location.NewSourceID("test://data/gap.json"))
	// The decoder refuses a number without a syntax error, so the parse reads on.
	doc := `{"Person": [{"a": 1}, 42, {"b": 2}]}`

	parsed, result := parseForProvenance(t, id, doc)
	if _, ok := firstIssue(result); !ok {
		t.Fatalf("the middle element drew no diagnostic")
	}

	rows := parsed["Person"]
	if len(rows.Elements) != 2 {
		t.Fatalf("got %d instances, want 2", len(rows.Elements))
	}
	for i, want := range []string{"$.Person[0]", "$.Person[2]"} {
		if got := rows.Elements[i].Provenance.Path().String(); got != want {
			t.Errorf("instance %d: path %q, want %q", i, got, want)
		}
	}
}

// Each document puts the right answer and a plausible wrong one in different places.
func TestParse_DiagnosticSpansPinTheColumn(t *testing.T) {
	id := yammmtest.Must(location.NewSourceID("test://data/columns.json"))
	cases := []struct {
		name   string
		doc    string
		line   int
		column int
	}{
		// The value, not the colon on the line above.
		{"value is not an array", "{\n  \"Person\":\n    42\n}\n", 3, 5},
		// The element's start, not the end of the token the decoder rejected.
		{"element of the wrong type", "{\n  \"Person\": [\n    42\n  ]\n}\n", 3, 5},
		// The first byte no continuation repairs, not the element's start.
		{"syntax error inside an element", "{\"A\": [{oops}]}", 1, 9},
		// The line break, not the string's start.
		{"syntax error at a line end", "{\"A\": \"abc\nx\"}", 1, 11},
		// The trailing token's start, not its end.
		{"trailing content", "{}\n12345\n", 2, 1},
		// The root value, past white space.
		{"root is not an object", "  [\n]\n", 1, 3},
		// The element, not its array.
		{"element is null", "{\n  \"Person\": [\n    null\n  ]\n}\n", 3, 5},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, result := parseForProvenance(t, id, c.doc)
			first, ok := firstIssue(result)
			if !ok {
				t.Fatalf("no diagnostic")
			}
			got := first.Span().Start
			if got.Line != c.line || got.Column != c.column {
				t.Errorf("span at %d:%d, want %d:%d (%s)", got.Line, got.Column, c.line, c.column, first.Message())
			}
		})
	}
}
