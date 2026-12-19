package diag

import (
	"fmt"
	"slices"
	"strconv"
	"unicode/utf8"

	"github.com/simon-lentz/yammm/internal/issuecause"
	"github.com/simon-lentz/yammm/location"
)

// IssueBuilder builds an [Issue]:
//
//	issue := diag.NewIssue(diag.Error, schema.E_DUPLICATE_TYPE, `type "Person" already defined`).
//	    WithSpan(span).
//	    WithHint("rename one of the types").
//	    Build()
type IssueBuilder struct {
	issue Issue
}

func init() {
	issuecause.Set = func(builder any, cause error) { builder.(*IssueBuilder).issue.cause = cause } //nolint:errcheck // the hook's contract names the type
	issuecause.Of = func(issue any) error { return issue.(Issue).cause }                            //nolint:errcheck // the hook's contract names the type
}

// NewIssue starts an issue. It panics on a severity outside [Fatal] to [Hint], a zero code or an empty
// message.
func NewIssue(severity Severity, code Code, message string) *IssueBuilder {
	if severity < Fatal || severity > Hint {
		panic(fmt.Sprintf("diag.NewIssue: invalid severity %d (must be %d-%d)", severity, Fatal, Hint))
	}
	if code.IsZero() {
		panic("diag.NewIssue: zero code (use package-defined codes like E_SYNTAX)")
	}
	if message == "" {
		panic("diag.NewIssue: empty message")
	}
	return &IssueBuilder{
		issue: Issue{
			severity: severity,
			code:     code,
			message:  message,
		},
	}
}

// FromIssue starts a builder from a copy of issue. It panics on a zero or invalid issue.
func FromIssue(issue Issue) *IssueBuilder {
	if issue.IsZero() {
		panic("diag.FromIssue: zero-value Issue")
	}
	if !issue.IsValid() {
		panic(fmt.Sprintf("diag.FromIssue: invalid Issue (code=%s)", issue.Code()))
	}
	b := &IssueBuilder{
		issue: Issue{
			severity:   issue.severity,
			code:       issue.code,
			message:    issue.message,
			hint:       issue.hint,
			sourceName: issue.sourceName,
			path:       issue.path,
			span:       issue.span,
			cause:      issue.cause,
		},
	}
	if len(issue.related) > 0 {
		b.issue.related = make([]RelatedInfo, len(issue.related))
		copy(b.issue.related, issue.related)
	}
	if len(issue.details) > 0 {
		b.issue.details = make([]Detail, len(issue.details))
		copy(b.issue.details, issue.details)
	}
	return b
}

func (b *IssueBuilder) WithSpan(span location.Span) *IssueBuilder {
	b.issue.span = span
	return b
}

// WithPath places the issue in instance data: the source's label, such as "data.json", and a path, such as
// "$.Car[0].regNbr".
func (b *IssueBuilder) WithPath(sourceName, path string) *IssueBuilder {
	b.issue.sourceName = sourceName
	b.issue.path = path
	return b
}

func (b *IssueBuilder) WithHint(hint string) *IssueBuilder {
	b.issue.hint = hint
	return b
}

// WithRelated appends related locations, such as a previous definition.
func (b *IssueBuilder) WithRelated(related ...RelatedInfo) *IssueBuilder {
	b.issue.related = append(b.issue.related, related...)
	return b
}

// WithDetail sets one detail, as [IssueBuilder.WithDetails] does.
func (b *IssueBuilder) WithDetail(key, value string) *IssueBuilder {
	return b.WithDetails(Detail{Key: key, Value: value})
}

// WithDetails sets details. A key the issue already holds takes the new value in its place. A value that is
// not valid UTF-8 is held as [strconv.Quote] spells it.
func (b *IssueBuilder) WithDetails(details ...Detail) *IssueBuilder {
	for _, d := range details {
		d.Value = detailText(d.Value)
		if i := slices.IndexFunc(b.issue.details, func(held Detail) bool { return held.Key == d.Key }); i >= 0 {
			b.issue.details[i] = d
			continue
		}
		b.issue.details = append(b.issue.details, d)
	}
	return b
}

// detailText returns value as a detail holds it. A detail can carry text the data writes, which no schema
// rule has judged.
func detailText(value string) string {
	if utf8.ValidString(value) {
		return value
	}
	return strconv.Quote(value)
}

// Build returns the issue, which shares nothing with b, so b can build another. It panics on a builder
// [NewIssue] and [FromIssue] did not make.
func (b *IssueBuilder) Build() Issue {
	if !b.issue.IsValid() {
		panic("diag.IssueBuilder.Build: builder not made by NewIssue or FromIssue")
	}
	result := b.issue

	if len(b.issue.related) > 0 {
		result.related = make([]RelatedInfo, len(b.issue.related))
		copy(result.related, b.issue.related)
	}
	if len(b.issue.details) > 0 {
		result.details = make([]Detail, len(b.issue.details))
		copy(result.details, b.issue.details)
	}

	return result
}
