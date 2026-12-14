package diag

import (
	"strings"
	"testing"
)

// wantPanic runs call and asserts it panicked with a message naming what.
func wantPanic(t *testing.T, what string, call func()) {
	t.Helper()
	defer func() {
		r := recover()
		if r == nil {
			t.Errorf("no panic; %s is a programmer error and fails far from its cause otherwise", what)
			return
		}
		msg, ok := r.(string)
		if !ok {
			t.Errorf("panic value is %T; want a string", r)
			return
		}
		if !strings.Contains(msg, what) {
			t.Errorf("panic message %q does not name %q", msg, what)
		}
	}()
	call()
}

func TestBuild_PanicsOnABuilderNoConstructorMade(t *testing.T) {
	t.Parallel()

	wantPanic(t, "Build", func() {
		var b IssueBuilder
		_ = b.Build()
	})
}

func TestNewCode_PanicsOnAnEmptyValue(t *testing.T) {
	t.Parallel()

	wantPanic(t, "empty", func() {
		_ = NewCode("")
	})
}

func TestNewIssue_PanicsOnTheZeroSeverity(t *testing.T) {
	t.Parallel()

	wantPanic(t, "invalid severity 0 (must be 1-5)", func() {
		_ = NewIssue(Severity(0), E_SYNTAX, "m")
	})
}
