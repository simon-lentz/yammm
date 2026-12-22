package diagnostic

import (
	"log/slog"

	"github.com/simon-lentz/yammm/internal/termtext"

	"github.com/simon-lentz/yammm/location"
)

// Issue is one diagnostic. It is immutable, and [NewIssue] and [FromIssue] are the ways to build one: a
// [Collector] panics on a zero Issue.
type Issue struct {
	span       location.Span
	sourceName string
	path       string
	severity   Severity
	code       Code
	message    string
	hint       string
	related    []RelatedInfo
	details    []Detail
	cause      error
}

func (i Issue) Severity() Severity {
	return i.severity
}

func (i Issue) Code() Code {
	return i.code
}

func (i Issue) Message() string {
	return i.message
}

// Span returns the issue's place in a schema source, which is zero when it has none ([Issue.HasSpan]).
func (i Issue) Span() location.Span {
	return i.span
}

// SourceName returns the label of the instance data source, such as "data.json", empty when there is none.
func (i Issue) SourceName() string {
	return i.sourceName
}

// Path returns the issue's place in instance data, such as "$.Car[0].regNbr", empty when there is none.
func (i Issue) Path() string {
	return i.path
}

func (i Issue) Hint() string {
	return i.hint
}

// Cause returns the Go error behind the issue, such as the context's error behind a cancellation or the
// host's behind a failed read, or nil when there is none. No rendered form of an issue holds it.
func (i Issue) Cause() error {
	return i.cause
}

func (i Issue) HasSpan() bool {
	return !i.span.IsZero()
}

// IsZero reports whether the issue has no code, message, span, source name and path.
func (i Issue) IsZero() bool {
	return i.code.IsZero() && i.message == "" && i.span.IsZero() &&
		i.sourceName == "" && i.path == ""
}

// String returns the issue's code and message on one line, as [Result.String] writes it, or "" for a zero
// issue.
func (i Issue) String() string {
	if i.IsZero() {
		return ""
	}
	return termtext.String(i.code.String()) + ": " + termtext.String(i.message)
}

// Related returns a copy of the related locations, or nil when there are none.
func (i Issue) Related() []RelatedInfo {
	if len(i.related) == 0 {
		return nil
	}
	cp := make([]RelatedInfo, len(i.related))
	copy(cp, i.related)
	return cp
}

// Details returns a copy of the details, or nil when there are none.
func (i Issue) Details() []Detail {
	if len(i.details) == 0 {
		return nil
	}
	cp := make([]Detail, len(i.details))
	copy(cp, i.details)
	return cp
}

// LogValue implements [slog.LogValuer]. The group always holds the strings "severity" and "message". It holds
// "code", "source_name", "path", "hint", "location" (a group of source, line and column) and "details" (a
// group of the [Detail] pairs) when the issue has them.
func (i Issue) LogValue() slog.Value {
	attrs := make([]slog.Attr, 0, 7)
	attrs = append(
		attrs,
		slog.String("severity", i.severity.String()),
		slog.String("message", i.message),
	)
	if !i.code.IsZero() {
		attrs = append(attrs, slog.String("code", i.code.String()))
	}
	if i.sourceName != "" {
		attrs = append(attrs, slog.String("source_name", i.sourceName))
	}
	if i.path != "" {
		attrs = append(attrs, slog.String("path", i.path))
	}
	if i.HasSpan() {
		attrs = append(attrs, slog.Group(
			"location",
			slog.String("source", i.span.Source.String()),
			slog.Int("line", i.span.Start.Line),
			slog.Int("column", i.span.Start.Column),
		))
	}
	if i.hint != "" {
		attrs = append(attrs, slog.String("hint", i.hint))
	}
	if len(i.details) > 0 {
		detailAttrs := make([]any, 0, len(i.details))
		for _, d := range i.details {
			detailAttrs = append(detailAttrs, slog.String(d.Key, d.Value))
		}
		attrs = append(attrs, slog.Group("details", detailAttrs...))
	}
	return slog.GroupValue(attrs...)
}

// issueLogMap returns [Issue.LogValue]'s shape as a map. A slog handler does not resolve a [slog.LogValuer]
// inside a slice, and [slog.JSONHandler] writes a slog.Value there as an empty object.
func issueLogMap(i Issue) map[string]any {
	m := map[string]any{
		"severity": i.severity.String(),
		"message":  i.message,
		"code":     i.code.String(),
	}
	if i.sourceName != "" {
		m["source_name"] = i.sourceName
	}
	if i.path != "" {
		m["path"] = i.path
	}
	if i.HasSpan() {
		m["location"] = map[string]any{
			"source": i.span.Source.String(),
			"line":   i.span.Start.Line,
			"column": i.span.Start.Column,
		}
	}
	if i.hint != "" {
		m["hint"] = i.hint
	}
	if len(i.details) > 0 {
		details := make(map[string]any, len(i.details))
		for _, d := range i.details {
			details[d.Key] = d.Value
		}
		m["details"] = details
	}
	return m
}
