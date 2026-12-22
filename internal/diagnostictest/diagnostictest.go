// Package diagnostictest reads the issues a call of the module draws, as one [diagnostic.Result]. It imports
// diagnostic alone, so a package's own tests can use it without an import cycle.
package diagnostictest

import (
	"errors"
	"testing"

	"github.com/simon-lentz/yammm/diagnostic"
)

// Capture runs call, which must pass warn as its warnings callback, and returns the call's value and every
// issue it drew. An error holding no [diagnostic.ResultError], such as a refused option, fails tb.
func Capture[T any](tb testing.TB, call func(warn func(diagnostic.Issue)) (T, error)) (T, diagnostic.Result) {
	tb.Helper()
	issues := diagnostic.NewCollector(diagnostic.NoLimit)
	v, err := call(issues.Collect)
	merge(tb, issues, err)
	return v, issues.Result()
}

// CaptureErr is [Capture] for a call that returns an error alone.
func CaptureErr(tb testing.TB, call func(warn func(diagnostic.Issue)) error) diagnostic.Result {
	tb.Helper()
	issues := diagnostic.NewCollector(diagnostic.NoLimit)
	merge(tb, issues, call(issues.Collect))
	return issues.Result()
}

// Issues is [Capture] for a call that draws no issue below failure severity.
func Issues[T any](tb testing.TB, call func() (T, error)) (T, diagnostic.Result) {
	tb.Helper()
	v, err := call()
	return v, Failures(tb, err)
}

// Failures returns the failures err holds as one Result, empty for a nil err.
// An error holding no [diagnostic.ResultError] fails tb.
func Failures(tb testing.TB, err error) diagnostic.Result {
	tb.Helper()
	issues := diagnostic.NewCollector(diagnostic.NoLimit)
	merge(tb, issues, err)
	return issues.Result()
}

// Err returns nil when r saw no Fatal or Error issue, stored or dropped, and otherwise a
// [diagnostic.ResultError] of r's failures alone.
func Err(r diagnostic.Result) error {
	c := diagnostic.NewCollector(diagnostic.NoLimit)
	c.Merge(r)
	return c.Err()
}

func merge(tb testing.TB, issues *diagnostic.Collector, err error) {
	tb.Helper()
	if re, ok := errors.AsType[*diagnostic.ResultError](err); ok {
		issues.Merge(re.Result)
	} else if err != nil {
		tb.Errorf("diagnostictest: the call failed with no diagnostics: %v", err)
	}
}
