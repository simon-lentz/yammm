// Package issuecause carries the Go error behind a cancellation issue, which diagnostic.ResultError unwraps
// to. The diagnostic package sets both functions when it is initialized, and the types are any because
// diagnostic imports this package.
package issuecause

// Set makes cause the error behind the issue builder builds, a
// *diagnostic.IssueBuilder.
var Set func(builder any, cause error)

// Of returns the error behind issue, a diagnostic.Issue, or nil.
var Of func(issue any) error
