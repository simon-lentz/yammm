package diagnostic_test

import (
	"path/filepath"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

func resultJSON(res diagnostic.Result, opts ...diagnostic.Option) string {
	return string(diagnostic.NewRenderer(opts...).FormatResultJSON(res))
}

func TestFormatResultJSON_WritesEachFieldAnIssueHas(t *testing.T) {
	t.Parallel()
	span := location.Span{
		Source: spanAt(1, 1).Source,
		Start:  location.Position{Line: 10, Column: 5, Offset: 150},
		End:    location.Position{Line: 10, Column: 15, Offset: 160},
	}
	const spanJSON = `{"source": "test://schema.yammm", "start": {"line": 10, "column": 5, "offset": 150}, "end": {"line": 10, "column": 15, "offset": 160}}`
	for _, row := range []struct {
		name  string
		issue diagnostic.Issue
		want  string
	}{
		{"a bare issue", syntaxError().Build(), `{"severity": "error", "code": "E_SYNTAX", "message": "m"}`},
		{"everything", syntaxError().
			WithSpan(span).
			WithPath("data.json", "$.a").
			WithHint("h").
			WithRelated(
				diagnostic.RelatedInfo{Span: span, Message: "in the schema"},
				diagnostic.RelatedInfo{SourceName: "other.json", Path: "$.b", Message: "in the data"},
				diagnostic.RelatedInfo{Span: span, SourceName: "other.json", Path: "$.b", Message: "in both"},
				diagnostic.RelatedInfo{Message: "nowhere"},
			).
			WithDetails(details("expected", "String", "got", "Int")...).
			Build(), `{
			"severity": "error", "code": "E_SYNTAX", "message": "m", "hint": "h", "sourceName": "data.json", "path": "$.a",
			"span": ` + spanJSON + `,
			"related": [
				{"message": "in the schema", "span": ` + spanJSON + `},
				{"message": "in the data", "sourceName": "other.json", "path": "$.b"},
				{"message": "in both", "sourceName": "other.json", "path": "$.b", "span": ` + spanJSON + `},
				{"message": "nowhere"}
			],
			"details": [{"key": "expected", "value": "String"}, {"key": "got", "value": "Int"}]
		}`},
		{
			"a message with control characters",
			build(diagnostic.Error, schema.E_SYNTAX, "a\nb\x1b[31m"),
			`{"severity": "error", "code": "E_SYNTAX", "message": "a\nb\u001b[31m"}`,
		},
	} {
		assert.JSONEq(t, `{"issues": [`+row.want+`]}`, resultJSON(collected(diagnostic.NoLimit, row.issue)), row.name)
	}
}

func TestFormatResultJSON_WritesTheIssuesInTheirOrder(t *testing.T) {
	t.Parallel()
	assert.JSONEq(t, `{"issues": [
		{"severity": "error", "code": "E_INTERNAL", "message": "e1"},
		{"severity": "error", "code": "E_INTERNAL", "message": "e2"},
		{"severity": "warning", "code": "E_INTERNAL", "message": "w1"}
	]}`, resultJSON(collected(diagnostic.NoLimit, named("w1 e2 e1")...)))
}

func TestFormatResultJSON_WritesEachSeverityByItsName(t *testing.T) {
	t.Parallel()
	for _, sev := range severities() {
		assert.JSONEq(t, `{"issues": [{"severity": "`+sev.String()+`", "code": "E_SYNTAX", "message": "m"}]}`,
			resultJSON(collected(diagnostic.NoLimit, build(sev, schema.E_SYNTAX, "m"))))
	}
}

// A position has an offset when its line is known, and 0 is one.
func TestFormatResultJSON_WritesTheOffsetOfAValidPosition(t *testing.T) {
	t.Parallel()
	for _, row := range []struct {
		pos  location.Position
		want string
	}{
		{location.Position{Line: 1, Column: 1, Offset: 0}, `{"line": 1, "column": 1, "offset": 0}`},
		{location.Position{Line: 3, Column: 5, Offset: 100}, `{"line": 3, "column": 5, "offset": 100}`},
		{location.Position{Line: 2, Offset: 5}, `{"line": 2, "column": 0, "offset": 5}`},
		{location.Position{}, `{"line": 0, "column": 0}`},
		{location.Position{Offset: 7}, `{"line": 0, "column": 0}`},
	} {
		span := location.Span{Source: spanAt(1, 1).Source, Start: row.pos, End: row.pos}
		assert.JSONEq(t, `{"issues": [{"severity": "error", "code": "E_SYNTAX", "message": "m",
			"span": {"source": "test://schema.yammm", "start": `+row.want+`, "end": `+row.want+`}}]}`,
			resultJSON(collected(diagnostic.NoLimit, syntaxError().WithSpan(span).Build())))
	}
}

func TestFormatResultJSON_WritesTheDropsOfATruncatedResult(t *testing.T) {
	t.Parallel()
	assert.JSONEq(t, `{"issues": []}`, resultJSON(diagnostic.Result{}))

	kept, dropped := build(diagnostic.Error, schema.E_SYNTAX, "kept"), build(diagnostic.Error, schema.E_SYNTAX, "dropped")
	assert.JSONEq(t, `{"issues": [{"severity": "error", "code": "E_SYNTAX", "message": "kept"}], "limitReached": true, "droppedCount": 2}`,
		resultJSON(collected(1, kept, dropped, dropped)))
}

func TestFormatResultJSON_KeepsEachSourceWholeUnderAModuleRoot(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	id, err := location.SourceIDFromPath(filepath.Join(root, "a.yammm"))
	require.NoError(t, err)
	span := location.Span{Source: id, Start: location.Position{Line: 1, Column: 1}, End: location.Position{Line: 1, Column: 1}}
	res := collected(diagnostic.NoLimit, syntaxError().
		WithSpan(span).
		WithPath(id.String(), "$").
		WithRelated(diagnostic.RelatedInfo{Span: span, SourceName: id.String(), Message: "here"}).
		Build())
	assert.Contains(t, resultJSON(res), strconv.Quote(id.String()))
	assert.Equal(t, resultJSON(res), resultJSON(res, diagnostic.WithModuleRoot(root)))
}
