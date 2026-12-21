package diagnostic_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/internal/issuecause"
	"github.com/simon-lentz/yammm/schema"
)

func syntaxError() *diagnostic.IssueBuilder {
	return diagnostic.NewIssue(diagnostic.Error, schema.E_SYNTAX, "m")
}

func TestNewIssue_Panics(t *testing.T) {
	t.Parallel()
	for _, row := range []struct {
		severity diagnostic.Severity
		code     diagnostic.Code
		message  string
		want     string
	}{
		{0, schema.E_SYNTAX, "m", "diagnostic.NewIssue: invalid severity 0 (must be 1-5)"},
		{diagnostic.Hint + 1, schema.E_SYNTAX, "m", "diagnostic.NewIssue: invalid severity 6 (must be 1-5)"},
		{255, schema.E_SYNTAX, "m", "diagnostic.NewIssue: invalid severity 255 (must be 1-5)"},
		{diagnostic.Error, diagnostic.Code{}, "m", "diagnostic.NewIssue: zero code (use package-defined codes like E_SYNTAX)"},
		{diagnostic.Error, schema.E_SYNTAX, "", "diagnostic.NewIssue: empty message"},
	} {
		assert.PanicsWithValue(t, row.want, func() { diagnostic.NewIssue(row.severity, row.code, row.message) })
	}
}

func TestIssueBuilder_BuildsWhatItIsGiven(t *testing.T) {
	t.Parallel()
	previous := diagnostic.RelatedInfo{Span: spanAt(5, 1), Message: "previous definition"}
	other := diagnostic.RelatedInfo{SourceName: "other.json", Path: "$.b", Message: "declared here too"}
	last := diagnostic.RelatedInfo{Message: "no place"}

	issue := diagnostic.NewIssue(diagnostic.Warning, schema.E_SYNTAX, "m").
		WithSpan(spanAt(10, 5)).
		WithPath("data.json", "$.items[0].name").
		WithHint("rename it").
		WithRelated(previous).
		WithRelated(other, last).
		WithDetail("type", "Person").
		WithDetails(details("property", "name", "got", "1")...).
		Build()

	assert.Equal(t, diagnostic.Warning, issue.Severity())
	assert.Equal(t, schema.E_SYNTAX, issue.Code())
	assert.Equal(t, "m", issue.Message())
	assert.True(t, issue.HasSpan())
	assert.Equal(t, spanAt(10, 5), issue.Span())
	assert.Equal(t, "data.json", issue.SourceName())
	assert.Equal(t, "$.items[0].name", issue.Path())
	assert.Equal(t, "rename it", issue.Hint())
	assert.Equal(t, []diagnostic.RelatedInfo{previous, other, last}, issue.Related())
	assert.Equal(t, details("type", "Person", "property", "name", "got", "1"), issue.Details())
}

func TestIssueBuilder_ADetailKeySetAgainTakesTheNewValueInItsPlace(t *testing.T) {
	t.Parallel()
	for name, b := range map[string]*diagnostic.IssueBuilder{
		"WithDetail":           syntaxError().WithDetail("a", "1").WithDetail("b", "2").WithDetail("a", "3"),
		"WithDetails":          syntaxError().WithDetail("a", "1").WithDetails(details("b", "2", "a", "3")...),
		"one WithDetails call": syntaxError().WithDetails(details("a", "1", "b", "2", "a", "3")...),
		"FromIssue":            diagnostic.FromIssue(syntaxError().WithDetails(details("a", "1", "b", "2")...).Build()).WithDetail("a", "3"),
	} {
		assert.Equal(t, details("a", "3", "b", "2"), b.Build().Details(), name)
	}
}

func TestIssueBuilder_QuotesADetailValueThatIsNotValidUTF8(t *testing.T) {
	t.Parallel()
	for _, row := range []struct{ value, want string }{
		{"amount", "amount"},
		{"", ""},
		{"naïve ✓", "naïve ✓"},
		{"a\uFFFDb", "a\uFFFDb"},
		{`a"b\c`, `a"b\c`},
		{"ok\x00nul", "ok\x00nul"},
		{"te\xffxt", `"te\xffxt"`},
		{"abcde\xff", `"abcde\xff"`},
		{"é\xffé", `"é\xffé"`},
		{"\xc3", `"\xc3"`},
		{"\xe2\x82", `"\xe2\x82"`},
		{"\xc0\xaf", `"\xc0\xaf"`},
		{"\xed\xa0\x80", `"\xed\xa0\x80"`},
		{"\xf5\x80\x80\x80", `"\xf5\x80\x80\x80"`},
	} {
		for name, b := range map[string]*diagnostic.IssueBuilder{
			"WithDetail":        syntaxError().WithDetail("k", row.value),
			"WithDetails":       syntaxError().WithDetails(details("k", row.value)...),
			"a replacing value": syntaxError().WithDetail("k", "\xff").WithDetail("k", row.value),
		} {
			assert.Equal(t, details("k", row.want), b.Build().Details(), "%s(%q)", name, row.value)
		}
	}
}

// The builder goes on after Build, and the issue it built keeps its related locations and details.
func TestIssueBuilder_ABuiltIssueSharesNothingWithItsBuilder(t *testing.T) {
	t.Parallel()
	first, second := diagnostic.RelatedInfo{Message: "first"}, diagnostic.RelatedInfo{Message: "second"}
	b := syntaxError().WithRelated(first).WithDetails(details("a", "1", "b", "2")...)
	before := b.Build()
	after := b.WithRelated(second).WithDetails(details("a", "3", "c", "4")...).Build()

	assert.Equal(t, []diagnostic.RelatedInfo{first}, before.Related())
	assert.Equal(t, details("a", "1", "b", "2"), before.Details())
	assert.Equal(t, []diagnostic.RelatedInfo{first, second}, after.Related())
	assert.Equal(t, details("a", "3", "b", "2", "c", "4"), after.Details())
}

func TestIssueBuilder_LeavesTheSlicesItIsGiven(t *testing.T) {
	t.Parallel()
	related, set := []diagnostic.RelatedInfo{{Message: "first"}}, details("a", "\xff")
	b := syntaxError().WithRelated(related...).WithDetails(set...)
	assert.Equal(t, details("a", "\xff"), set)

	related[0].Message, set[0].Key = "changed", "changed"
	issue := b.Build()
	assert.Equal(t, []diagnostic.RelatedInfo{{Message: "first"}}, issue.Related())
	assert.Equal(t, details("a", `"\xff"`), issue.Details())
}

func TestIssueBuilder_BuildPanicsOnABuilderNoConstructorMade(t *testing.T) {
	t.Parallel()
	assert.PanicsWithValue(t, "diagnostic.IssueBuilder.Build: builder not made by NewIssue or FromIssue", func() {
		new(diagnostic.IssueBuilder).Build()
	})
}

func TestFromIssue(t *testing.T) {
	t.Parallel()
	first := diagnostic.RelatedInfo{Message: "first"}
	b := syntaxError().
		WithSpan(spanAt(10, 5)).
		WithPath("data.json", "$.a").
		WithHint("h").
		WithRelated(first).
		WithDetail("a", "1")
	issuecause.Set(b, context.Canceled)
	issue := b.Build()
	assert.Equal(t, issue, diagnostic.FromIssue(issue).Build())
	assert.Equal(t, context.Canceled, issuecause.Of(diagnostic.FromIssue(issue).Build()))

	changed := diagnostic.FromIssue(issue).WithRelated(diagnostic.RelatedInfo{Message: "second"}).WithDetail("a", "2").Build()
	assert.Len(t, changed.Related(), 2)
	assert.Equal(t, details("a", "2"), changed.Details())
	assert.Equal(t, []diagnostic.RelatedInfo{first}, issue.Related())
	assert.Equal(t, details("a", "1"), issue.Details())

	assert.PanicsWithValue(t, "diagnostic.FromIssue: zero-value Issue", func() { diagnostic.FromIssue(diagnostic.Issue{}) })
}
