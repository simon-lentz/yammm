// Package issuecause carries the Go error behind a cancellation issue, which
// diag.ResultError unwraps to. The diag package sets both functions when it is
// initialized. The types are any because diag imports this package. No consumer
// attaches a cause, so neither is public API.
package issuecause

// Set makes cause the error behind the issue builder builds, a
// *diag.IssueBuilder.
var Set func(builder any, cause error)

// Of returns the error behind issue, a diag.Issue, or nil.
var Of func(issue any) error
