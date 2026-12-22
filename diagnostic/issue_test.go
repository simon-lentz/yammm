package diagnostic_test

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
)

func TestIssue_HoldsNothingItWasNotGiven(t *testing.T) {
	t.Parallel()
	for name, issue := range map[string]diagnostic.Issue{"the zero issue": {}, "a bare issue": syntaxError().Build()} {
		assert.False(t, issue.HasSpan(), name)
		assert.True(t, issue.Span().IsZero(), name)
		assert.Empty(t, issue.SourceName()+issue.Path()+issue.Hint(), name)
		assert.Nil(t, issue.Related(), name)
		assert.Nil(t, issue.Details(), name)
	}
	assert.True(t, diagnostic.Issue{}.IsZero())
	assert.Empty(t, diagnostic.Issue{}.String())
	for _, sev := range severities() {
		issue := build(sev, diagnostic.E_INTERNAL, "m")
		assert.False(t, issue.IsZero(), "%s", sev)
		assert.Equal(t, "E_INTERNAL: m", issue.String(), "%s", sev)
	}
}

func TestIssue_RelatedAndDetailsAreCopies(t *testing.T) {
	t.Parallel()
	issue := syntaxError().WithRelated(diagnostic.RelatedInfo{Message: "original"}).WithDetail("k", "original").Build()
	issue.Related()[0].Message = "changed"
	issue.Details()[0].Value = "changed"
	assert.Equal(t, "original", issue.Related()[0].Message)
	assert.Equal(t, "original", issue.Details()[0].Value)
}

type logCase struct {
	issue diagnostic.Issue
	want  slog.Value
}

func logCases() map[string]logCase {
	group := func(attrs ...slog.Attr) slog.Value {
		return slog.GroupValue(append([]slog.Attr{slog.String("severity", "error"), slog.String("message", "m"), slog.String("code", "E_SYNTAX")}, attrs...)...)
	}
	name, path := slog.String("source_name", "data.json"), slog.String("path", "$.a")
	place := slog.Group("location", slog.String("source", "test://schema.yammm"), slog.Int("line", 7), slog.Int("column", 3))
	return map[string]logCase{
		"a bare issue":             {syntaxError().Build(), group()},
		"a span":                   {syntaxError().WithSpan(spanAt(7, 3)).Build(), group(place)},
		"a path":                   {syntaxError().WithPath("", "$.a").Build(), group(path)},
		"a source name and a path": {syntaxError().WithPath("data.json", "$.a").Build(), group(name, path)},
		"everything": {
			syntaxError().WithSpan(spanAt(7, 3)).WithPath("data.json", "$.a").WithHint("h").
				WithDetails(details("type", "Widget", "property", "name")...).
				WithRelated(diagnostic.RelatedInfo{Message: "not logged"}).Build(),
			group(name, path, place, slog.String("hint", "h"), slog.Group("details", slog.String("type", "Widget"), slog.String("property", "name"))),
		},
	}
}

// assertSameValue compares two log values by kind and content. testify reads the pointers inside a group.
func assertSameValue(t *testing.T, want, got slog.Value, name string) {
	t.Helper()
	assert.True(t, want.Equal(got), "%s: got %v, want %v", name, got, want)
}

func TestIssue_LogValue(t *testing.T) {
	t.Parallel()
	for name, c := range logCases() {
		assertSameValue(t, c.want, c.issue.LogValue(), name)
	}
}

// logged returns value as a JSON log handler writes it.
func logged(t *testing.T, value any) any {
	t.Helper()
	var buf bytes.Buffer
	slog.New(slog.NewJSONHandler(&buf, nil)).Error("op failed", slog.Any("diagnostic", value))
	var line map[string]any
	require.NoError(t, json.Unmarshal(buf.Bytes(), &line), buf.String())
	return line["diagnostic"]
}
