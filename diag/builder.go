package diag

import (
	"fmt"
	"slices"
	"strconv"
	"unicode/utf8"

	"github.com/simon-lentz/yammm/internal/issuecause"
	"github.com/simon-lentz/yammm/location"
)

// IssueBuilder provides fluent construction of [Issue] values.
//
// IssueBuilder is the only valid construction path for Issue values in
// production code. Direct struct literal construction bypasses validity
// checks and will cause panics when the issue is collected.
//
// Example:
//
//	issue := diag.NewIssue(diag.Error, diag.E_DUPLICATE_TYPE, `type "Person" already defined`).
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

// NewIssue starts building an issue with required fields.
//
// The severity, code, and message are required for a valid issue. Additional
// fields can be set using the With* methods before calling [IssueBuilder.Build].
//
// NewIssue panics if any required field is invalid:
//   - severity must be a valid Severity value (Fatal through Hint)
//   - code must not be zero (use package-defined codes like E_SYNTAX)
//   - message must not be empty
//
// These panics catch programmer errors at construction time rather than
// deferring failure to [Collector.Collect]. This fulfills the builder's
// guarantee that issues constructed via IssueBuilder are always valid.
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

// FromIssue creates an IssueBuilder that starts from issue, which it leaves
// unchanged. It panics on a zero issue.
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
	// Deep copy slices to preserve original issue immutability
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

// WithSpan sets the source span.
//
// Use this for issues with source location information (e.g., schema errors).
// No separate HasSpan flag is needed; presence is determined by span.IsZero().
func (b *IssueBuilder) WithSpan(span location.Span) *IssueBuilder {
	b.issue.span = span
	return b
}

// WithPath sets instance provenance.
//
// sourceName is the label for the instance data source (e.g., "data.json").
// path is the instance path (e.g., "$.Car[0].regNbr").
func (b *IssueBuilder) WithPath(sourceName, path string) *IssueBuilder {
	b.issue.sourceName = sourceName
	b.issue.path = path
	return b
}

// WithHint sets the resolution suggestion.
//
// Hints provide actionable guidance for fixing the issue.
func (b *IssueBuilder) WithHint(hint string) *IssueBuilder {
	b.issue.hint = hint
	return b
}

// WithRelated appends related locations, such as a previous definition or the
// steps of an import cycle in chain order.
func (b *IssueBuilder) WithRelated(related ...RelatedInfo) *IssueBuilder {
	b.issue.related = append(b.issue.related, related...)
	return b
}

// WithDetail sets one detail, as [IssueBuilder.WithDetails] does.
func (b *IssueBuilder) WithDetail(key, value string) *IssueBuilder {
	return b.WithDetails(Detail{Key: key, Value: value})
}

// WithDetails sets details. A key the issue already holds takes the new value
// in its place. A value that is not valid UTF-8 is held as [strconv.Quote]
// spells it.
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

// detailText returns value as a detail holds it. A detail can carry text the
// data writes, which no schema rule has judged.
func detailText(value string) string {
	if utf8.ValidString(value) {
		return value
	}
	return strconv.Quote(value)
}

// Build returns the constructed issue.
//
// Build deep-copies the related and details slices into fresh, tight-capacity
// slices. This ensures builder reuse cannot mutate previously-built issues
// (immutability guarantee).
//
// It panics on a builder [NewIssue] and [FromIssue] did not make, which would
// otherwise yield a zero Issue that [Collector.Collect] panics on one call
// later. The returned issue is always valid ([Issue.IsValid]).
func (b *IssueBuilder) Build() Issue {
	if !b.issue.IsValid() {
		panic("diag.IssueBuilder.Build: builder not made by NewIssue or FromIssue")
	}
	result := b.issue

	// Deep copy slices to ensure immutability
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
