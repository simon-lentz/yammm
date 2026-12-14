package snapshot_test

import (
	"context"
	"errors"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/snapshot"
)

// A value outside its domain is a plain error, before the context or the document
// is read, and the last value of a repeated option is the one judged.
func TestReads_RefuseAnOptionValueOutsideItsDomain(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	s := testSchema(t)
	doc := makeSnapshotBytes(t.Context(), t)

	for _, row := range []struct {
		name string
		opts []snapshot.Option
		want string
	}{
		{"a negative limit", []snapshot.Option{snapshot.WithIssueLimit(-1)}, ": WithIssueLimit(-1): want 0 or more"},
		{"a severity past Hint", []snapshot.Option{snapshot.WithRevalidation(9)}, ": WithRevalidation(9): want a severity of diag.Fatal to diag.Hint"},
		{"the severity after Hint", []snapshot.Option{snapshot.WithRevalidation(diag.Hint + 1)}, ": WithRevalidation(6): want a severity of diag.Fatal to diag.Hint"},
		{"the zero severity", []snapshot.Option{snapshot.WithRevalidation(diag.Severity(0))}, ": WithRevalidation(0): want a severity of diag.Fatal to diag.Hint"},
		{"the first bad value", []snapshot.Option{snapshot.WithRevalidation(9), snapshot.WithIssueLimit(-1)}, ": WithRevalidation(9): want a severity of diag.Fatal to diag.Hint"},
		{"the last limit", []snapshot.Option{snapshot.WithIssueLimit(1), snapshot.WithIssueLimit(-2)}, ": WithIssueLimit(-2): want 0 or more"},
		{"an untaken option", []snapshot.Option{snapshot.WithIssueLimit(-1), snapshot.WithIndent("")}, " does not take the WithIndent option"},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			_, unmarshalErr := snapshot.Unmarshal(ctx, doc, s, row.opts...)
			for call, err := range map[string]error{
				"snapshot.Unmarshal": unmarshalErr,
				"snapshot.Verify":    snapshot.Verify(ctx, doc, s, row.opts...),
			} {
				if err == nil || err.Error() != call+row.want {
					t.Errorf("%s = %v; want %q", call, err, call+row.want)
				}
				if _, ok := errors.AsType[*diag.ResultError](err); ok {
					t.Errorf("%s = %#v; want an error with no diagnostics", call, err)
				}
			}
		})
	}
}

// Marshal refuses a value outside its option's domain before it reads the
// context, and an option it does not take before any value.
func TestMarshal_RefusesAnOptionValueOutsideItsDomain(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	snap := buildSnapshot(t, testSchema(t))
	badIndent, badMetadata := snapshot.WithIndent("x"), snapshot.WithMetadata(map[string]string{"k": "\xff"})
	for _, row := range []struct {
		name string
		opts []snapshot.Option
		want string
	}{
		{"an indent", []snapshot.Option{badIndent}, `: WithIndent("x"): want JSON white space: spaces, tabs, line feeds and carriage returns`},
		{"the first bad value", []snapshot.Option{badMetadata, badIndent}, `: WithMetadata: metadata value of "k" is not valid UTF-8`},
		{"an untaken option", []snapshot.Option{badIndent, snapshot.WithIntegrityCheck(false)}, " does not take the WithIntegrityCheck option"},
		{"a later good value", []snapshot.Option{badIndent, snapshot.WithIndent(" ")}, ""},
	} {
		_, err := snapshot.Marshal(ctx, snap, row.opts...)
		if row.want == "" {
			if !errors.Is(err, context.Canceled) {
				t.Errorf("%s: %v; want the cancellation", row.name, err)
			}
			continue
		}
		if err == nil || err.Error() != "snapshot.Marshal"+row.want {
			t.Errorf("%s: %v; want %q", row.name, err, "snapshot.Marshal"+row.want)
		}
	}
}

// Every severity is taken, and a later value in range stands in for an earlier
// one that is not.
func TestReads_TakeEverySeverityAndTheLastValue(t *testing.T) {
	t.Parallel()
	s := revalLoadSchema(t)
	doc := revalCleanDocument(t, s)
	for sev := diag.Fatal; sev <= diag.Hint; sev++ {
		if err := snapshot.Verify(t.Context(), doc, s, snapshot.WithRevalidation(sev)); err != nil {
			t.Errorf("WithRevalidation(%v): %v", sev, err)
		}
	}
	if err := snapshot.Verify(t.Context(), doc, s, snapshot.WithIssueLimit(-1), snapshot.WithIssueLimit(0)); err != nil {
		t.Errorf("a later limit of 0: %v", err)
	}
}

// WithMetadata copies its map when the option is built.
func TestWithMetadata_CopiesItsMapAtConstruction(t *testing.T) {
	t.Parallel()
	s := testSchema(t)
	snap := buildSnapshot(t, s, mustValidInstance(t, s, "Person", []any{"p1"}, map[string]any{"name": "Alice"}))
	m := map[string]string{"k": "before"}
	opt := snapshot.WithMetadata(m)
	m["k"], m["late"] = "after", "x"
	data, err := snapshot.Marshal(t.Context(), snap, opt)
	if err != nil {
		t.Fatal(err)
	}
	info, err := snapshot.Stat(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Metadata; len(got) != 1 || got["k"] != "before" {
		t.Errorf("metadata = %v; want the map as it stood when the option was built", got)
	}
}
