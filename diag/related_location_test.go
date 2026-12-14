package diag

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/internal/yammmtest/sourcetest"
	"github.com/simon-lentz/yammm/location"
)

// A related entry is placed as an issue is, so each place it can have is the
// place an issue at the same span, source name and path has: rendered with the
// same text and marshalled under the same members.
func TestRelatedInfo_IsPlacedAsAnIssueIs(t *testing.T) {
	t.Parallel()
	at := location.Position{Line: 5, Column: 2, Offset: 40}
	span := location.Span{Source: sourcetest.ID("test://people.json"), Start: at, End: at}
	for _, c := range []struct {
		name             string
		span             location.Span
		sourceName, path string
		text             string
	}{
		{"no place", location.Span{}, "", "", ""},
		{"a span", span, "", "", "test://people.json:5:2"},
		{"a span and a path", span, "people.json", "$.people[0]", "test://people.json:5:2 $.people[0]"},
		{"a source name and a path", location.Span{}, "people.json", "$.people[0]", "people.json $.people[0]"},
		{"a path", location.Span{}, "", "$.people[0]", "$.people[0]"},
		{"a source name that forges a line", location.Span{}, "a\nb.json", "$", "a\u240ab.json $"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			issue := NewIssue(Error, E_SYNTAX, "m").WithSpan(c.span).WithPath(c.sourceName, c.path).
				WithRelated(RelatedInfo{Span: c.span, SourceName: c.sourceName, Path: c.path, Message: "first declared here"}).
				Build()

			want := "error[E_SYNTAX]: m\n  note: first declared here"
			if c.text != "" {
				want = c.text + ": " + want + "\n    --> " + c.text
			}
			if got := strings.TrimSpace(formatIssue(NewRenderer(), issue)); got != want {
				t.Errorf("text = %q, want %q", got, want)
			}

			var doc map[string]any
			if err := json.Unmarshal(marshalIssueWire(issue), &doc); err != nil {
				t.Fatal(err)
			}
			related := doc["related"].([]any)[0].(map[string]any)
			for _, member := range []string{"span", "sourceName", "path"} {
				got, held := related[member]
				wanted, want := doc[member]
				if held != want || !reflect.DeepEqual(got, wanted) {
					t.Errorf("related %s = %v, %v; the issue's is %v, %v", member, got, held, wanted, want)
				}
			}
		})
	}
}

// Two issues that differ in one field of a related entry never compare equal,
// and the fields rank span, source name, path, then message.
func TestCompareIssues_RanksEveryFieldOfARelatedEntry(t *testing.T) {
	t.Parallel()
	at := func(line int) location.Span {
		pos := location.Position{Line: line, Column: 1}
		return location.Span{Source: sourcetest.ID("test://people.json"), Start: pos, End: pos}
	}
	issue := func(rel RelatedInfo) Issue { return NewIssue(Error, E_SYNTAX, "m").WithRelated(rel).Build() }
	// Each entry ranks before the next by one field, and after it by every
	// field that ranks lower.
	ordered := []RelatedInfo{
		{Span: at(1), SourceName: "b", Path: "$.b", Message: "b"},
		{Span: at(2), SourceName: "a", Path: "$.b", Message: "b"},
		{Span: at(2), SourceName: "b", Path: "$.a", Message: "b"},
		{Span: at(2), SourceName: "b", Path: "$.b", Message: "a"},
		{Span: at(2), SourceName: "b", Path: "$.b", Message: "b"},
	}
	for i, a := range ordered {
		for j, b := range ordered {
			got := compareIssues(issue(a), issue(b))
			if (got < 0) != (i < j) || (got > 0) != (i > j) {
				t.Errorf("compareIssues(%+v, %+v) = %d; want the sign of %d", a, b, got, i-j)
			}
		}
	}
}
