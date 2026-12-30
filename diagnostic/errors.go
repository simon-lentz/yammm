package diagnostic

import (
	"log/slog"
	"slices"
)

var (
	// E_INTERNAL indicates a broken invariant, which marks a library or CLI defect.
	E_INTERNAL = NewCode("E_INTERNAL")

	// E_CONTEXT_CANCELLED indicates the operation was cancelled via context.
	E_CONTEXT_CANCELLED = NewCode("E_CONTEXT_CANCELLED")
)

// ResultError is a failure: the Fatal and Error issues a call drew, as one error value. [Collector.Err]
// builds it.
type ResultError struct {
	// Result holds the failures alone in an error [Collector.Err] builds.
	Result Result
}

// Error returns [Result.String].
func (e *ResultError) Error() string {
	return e.Result.String()
}

// Is reports whether target is the [Code] of a Fatal or Error issue the failure saw, stored or dropped.
func (e *ResultError) Is(target error) bool {
	code, ok := target.(Code)
	if !ok || code.IsZero() {
		return false
	}
	for sev, byCode := range e.Result.codeCounts {
		if sev.isFailure() && byCode[code] > 0 {
			return true
		}
	}
	return false
}

// Unwrap returns the [Issue.Cause] of each Fatal and Error issue the Result saw, stored or dropped.
func (e *ResultError) Unwrap() []error {
	var causes []error
	for issue := range e.Result.Errors() {
		if issue.cause != nil {
			causes = append(causes, issue.cause)
		}
	}
	for _, dropped := range e.Result.droppedCauses {
		if dropped.severity.isFailure() {
			causes = append(causes, dropped.err)
		}
	}
	return causes
}

// LogValue implements [slog.LogValuer]. The group holds "code", the first failure's code when it has one,
// "counts", a group of "errors" (Fatal and Error) and "warnings", and "issues", one map per issue in
// [Issue.LogValue]'s shape. "limit_reached" and "dropped" join them when the Result was truncated. A nil
// receiver returns an empty group.
func (e *ResultError) LogValue() slog.Value {
	if e == nil {
		return slog.GroupValue()
	}
	return slog.GroupValue(resultLogAttrs(e.Result)...)
}

// resultLogAttrs returns the attributes of [ResultError.LogValue]. The issues are maps because of
// [issueLogMap]'s reason.
func resultLogAttrs(r Result) []slog.Attr {
	attrs := make([]slog.Attr, 0, 5)
	if i := slices.IndexFunc(r.issues, func(issue Issue) bool { return issue.severity.isFailure() }); i >= 0 {
		attrs = append(attrs, slog.String("code", r.issues[i].code.String()))
	}

	counts := r.SeverityCounts()
	attrs = append(attrs, slog.Group(
		"counts",
		slog.Int("errors", counts.Fatal+counts.Errors),
		slog.Int("warnings", counts.Warnings),
	))

	attrs = append(attrs, truncationAttrs(r)...)

	issues := slices.Collect(r.Issues())
	issueMaps := make([]map[string]any, len(issues))
	for i, iss := range issues {
		issueMaps[i] = issueLogMap(iss)
	}
	return append(attrs, slog.Any("issues", issueMaps))
}
