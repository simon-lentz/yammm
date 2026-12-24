package snapshot_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/graph/snapshot"
	"github.com/simon-lentz/yammm/internal/yammmtest"
)

// assertPlainRefusal holds err to the text want and to carrying no diagnostics.
func assertPlainRefusal(t *testing.T, err error, want, where string) {
	t.Helper()
	if assert.EqualError(t, err, want, where) {
		_, ok := errors.AsType[*diagnostic.ResultError](err)
		assert.False(t, ok, "%s: %#v carries diagnostics", where, err)
	}
}

func TestCalls_RefuseAnOptionTheyDoNotTake(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s := loadSchema(t, "test")
	data := makeSnapshotBytes(t)
	snap := buildSnapshot(t, s, mustValidInstance(t, s, "Person", []any{"p1"}, map[string]any{"name": "Alice"}))
	warnings := snapshot.WithWarnings(func(diagnostic.Issue) {})

	// A call that returns a value beside its error reports that instead, so the row's check fails.
	type call func(opts ...snapshot.Option) error
	marshal := func(opts ...snapshot.Option) error {
		out, err := snapshot.Marshal(ctx, snap, opts...)
		if out != nil && err != nil {
			return errors.New("Marshal returned bytes beside an error")
		}
		return err
	}
	unmarshal := func(opts ...snapshot.Option) error {
		got, err := snapshot.Unmarshal(ctx, data, s, opts...)
		if !got.IsZero() && err != nil {
			return errors.New("Unmarshal returned a snapshot beside an error")
		}
		return err
	}
	verify := func(opts ...snapshot.Option) error { return snapshot.Verify(ctx, data, s, opts...) }
	update := func(opts ...snapshot.Option) error {
		out, err := snapshot.UpdateMetadata(ctx, data, yammmtest.ReplaceMetadata(map[string]string{"k": "v"}), opts...)
		if out != nil && err != nil {
			return errors.New("UpdateMetadata returned bytes beside an error")
		}
		return err
	}

	refused := []struct {
		name string
		call call
		opts []snapshot.Option
		want string
	}{
		{"Marshal WithIssueLimit", marshal, []snapshot.Option{snapshot.WithIssueLimit(0)}, "snapshot.Marshal does not take the WithIssueLimit option"},
		{"Marshal WithRevalidation", marshal, []snapshot.Option{snapshot.WithRevalidation(diagnostic.Error)}, "snapshot.Marshal does not take the WithRevalidation option"},
		{"Marshal WithIntegrityCheck(true)", marshal, []snapshot.Option{snapshot.WithIntegrityCheck(true)}, "snapshot.Marshal does not take the WithIntegrityCheck option"},
		{"Marshal WithWarnings", marshal, []snapshot.Option{warnings}, "snapshot.Marshal does not take the WithWarnings option"},
		{"Unmarshal WithIndent", unmarshal, []snapshot.Option{snapshot.WithIndent("")}, "snapshot.Unmarshal does not take the WithIndent option"},
		{"Unmarshal WithCreatedAt", unmarshal, []snapshot.Option{snapshot.WithCreatedAt(time.Time{})}, "snapshot.Unmarshal does not take the WithCreatedAt option"},
		{"Unmarshal WithMetadata", unmarshal, []snapshot.Option{snapshot.WithMetadata(nil)}, "snapshot.Unmarshal does not take the WithMetadata option"},
		{"Verify WithIndent", verify, []snapshot.Option{snapshot.WithIndent("  ")}, "snapshot.Verify does not take the WithIndent option"},
		{"Verify WithMetadata", verify, []snapshot.Option{snapshot.WithMetadata(map[string]string{"k": "v"})}, "snapshot.Verify does not take the WithMetadata option"},
		{"Verify WithCreatedAt", verify, []snapshot.Option{snapshot.WithCreatedAt(time.Time{})}, "snapshot.Verify does not take the WithCreatedAt option"},
		{"UpdateMetadata WithMetadata", update, []snapshot.Option{snapshot.WithMetadata(nil)}, "snapshot.UpdateMetadata does not take the WithMetadata option"},
		{"UpdateMetadata WithCreatedAt", update, []snapshot.Option{snapshot.WithCreatedAt(time.Time{})}, "snapshot.UpdateMetadata does not take the WithCreatedAt option"},
		{"UpdateMetadata WithIssueLimit", update, []snapshot.Option{snapshot.WithIssueLimit(10)}, "snapshot.UpdateMetadata does not take the WithIssueLimit option"},
		{"UpdateMetadata WithWarnings", update, []snapshot.Option{warnings}, "snapshot.UpdateMetadata does not take the WithWarnings option"},
		{"UpdateMetadata WithRevalidation", update, []snapshot.Option{snapshot.WithRevalidation(diagnostic.Warning)}, "snapshot.UpdateMetadata does not take the WithRevalidation option"},
		{"UpdateMetadata WithIndent", update, []snapshot.Option{snapshot.WithIndent("")}, "snapshot.UpdateMetadata does not take the WithIndent option"},
		{
			"the first refused option is named", unmarshal,
			[]snapshot.Option{warnings, snapshot.WithCreatedAt(time.Now()), snapshot.WithIndent("")},
			"snapshot.Unmarshal does not take the WithCreatedAt option",
		},
	}
	for _, row := range refused {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			assertPlainRefusal(t, row.call(row.opts...), row.want, row.name)
		})
	}

	taken := []struct {
		name string
		call call
		opts []snapshot.Option
	}{
		{"Marshal", marshal, []snapshot.Option{snapshot.WithIndent("  "), snapshot.WithCreatedAt(time.Unix(0, 0)), snapshot.WithMetadata(map[string]string{"k": "v"})}},
		{"Unmarshal", unmarshal, []snapshot.Option{snapshot.WithIssueLimit(1), snapshot.WithRevalidation(diagnostic.Warning), snapshot.WithIntegrityCheck(true), warnings}},
		{"Verify", verify, []snapshot.Option{snapshot.WithIssueLimit(1), snapshot.WithRevalidation(diagnostic.Info), snapshot.WithIntegrityCheck(false), warnings}},
		{"UpdateMetadata", update, []snapshot.Option{snapshot.WithIntegrityCheck(true)}},
	}
	for _, row := range taken {
		t.Run("takes/"+row.name, func(t *testing.T) {
			t.Parallel()
			require.NoError(t, row.call(row.opts...))
		})
	}
}

func TestCalls_RefuseAnOptionBeforeTheyReadTheContext(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	s := loadSchema(t, "test")
	data := makeSnapshotBytes(t)
	snap := buildSnapshot(t, s, mustValidInstance(t, s, "Person", []any{"p1"}, map[string]any{"name": "Alice"}))
	refused := snapshot.WithIssueLimit(1)
	indent := snapshot.WithIndent("")
	calls := []struct {
		name string
		err  error
		want string
	}{
		{"Marshal", func() error { _, err := snapshot.Marshal(ctx, snap, refused); return err }(), "snapshot.Marshal does not take the WithIssueLimit option"},
		{"Unmarshal", func() error { _, err := snapshot.Unmarshal(ctx, data, s, indent); return err }(), "snapshot.Unmarshal does not take the WithIndent option"},
		{"Verify", snapshot.Verify(ctx, data, s, indent), "snapshot.Verify does not take the WithIndent option"},
		{"UpdateMetadata", func() error {
			_, err := snapshot.UpdateMetadata(ctx, data, yammmtest.ReplaceMetadata(nil), refused)
			return err
		}(), "snapshot.UpdateMetadata does not take the WithIssueLimit option"},
	}
	for _, c := range calls {
		assert.EqualError(t, c.err, c.want, "%s under a cancelled context", c.name)
	}
}

// The refusal comes before the context or the document is read.
func TestReads_RefuseAnOptionValueOutsideItsDomain(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	s := loadSchema(t, "test")
	doc := makeSnapshotBytes(t)

	for _, row := range []struct {
		name string
		opts []snapshot.Option
		want string
	}{
		{"a negative limit", []snapshot.Option{snapshot.WithIssueLimit(-1)}, ": WithIssueLimit(-1): want 0 or more"},
		{"a severity past Hint", []snapshot.Option{snapshot.WithRevalidation(9)}, ": WithRevalidation(9): want a severity of diagnostic.Fatal to diagnostic.Hint"},
		{"the severity after Hint", []snapshot.Option{snapshot.WithRevalidation(diagnostic.Hint + 1)}, ": WithRevalidation(6): want a severity of diagnostic.Fatal to diagnostic.Hint"},
		{"the zero severity", []snapshot.Option{snapshot.WithRevalidation(diagnostic.Severity(0))}, ": WithRevalidation(0): want a severity of diagnostic.Fatal to diagnostic.Hint"},
		{"the first bad value", []snapshot.Option{snapshot.WithRevalidation(9), snapshot.WithIssueLimit(-1)}, ": WithRevalidation(9): want a severity of diagnostic.Fatal to diagnostic.Hint"},
		{"the last limit", []snapshot.Option{snapshot.WithIssueLimit(1), snapshot.WithIssueLimit(-2)}, ": WithIssueLimit(-2): want 0 or more"},
		{"an untaken option", []snapshot.Option{snapshot.WithIssueLimit(-1), snapshot.WithIndent("")}, " does not take the WithIndent option"},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			_, unmarshalErr := snapshot.Unmarshal(ctx, doc, s, row.opts...)
			assertPlainRefusal(t, unmarshalErr, "snapshot.Unmarshal"+row.want, "Unmarshal")
			assertPlainRefusal(t, snapshot.Verify(ctx, doc, s, row.opts...), "snapshot.Verify"+row.want, "Verify")
		})
	}
}

// The refusal comes before the context is read, and an option Marshal does not take is refused before any
// value.
func TestMarshal_RefusesAnOptionValueOutsideItsDomain(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	snap := buildSnapshot(t, loadSchema(t, "test"))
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
		out, err := snapshot.Marshal(ctx, snap, row.opts...)
		assert.Nil(t, out, row.name)
		if row.want == "" {
			require.ErrorIs(t, err, context.Canceled, row.name)
			continue
		}
		assertPlainRefusal(t, err, "snapshot.Marshal"+row.want, row.name)
	}
}

// The indent is written between JSON tokens, so a non-whitespace one produces a document that is not JSON. A
// vertical tab, a form feed and a no-break space are whitespace to Go and not to JSON.
func TestMarshal_TakesAnIndentOfJSONWhiteSpaceAlone(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "test")
	snap := buildSnapshot(t, s, mustValidInstanceWithEdge(t, s, "Person", []any{"p1"}, map[string]any{"name": "A"}, "EMPLOYER", [][]any{{"c9"}}))
	for _, bad := range []string{"xx", "\v", "\f", "\u00a0", " x", "\tx\t"} {
		out, err := snapshot.Marshal(t.Context(), snap, snapshot.WithIndent(bad))
		assert.Nil(t, out, "%q", bad)
		assertPlainRefusal(t, err, fmt.Sprintf("snapshot.Marshal: WithIndent(%q): want JSON white space: spaces, tabs, line feeds and carriage returns", bad), fmt.Sprintf("%q", bad))
	}
	for _, ok := range []string{"", "  ", "\t", "\n", "\r\n"} {
		got := mustMarshal(t, snap, snapshot.WithIndent(ok))
		assert.True(t, json.Valid(got), "indent %q produced invalid JSON", ok)
	}
}

func TestReads_TakeEverySeverityAndTheLastValue(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "reval")
	doc := revalCleanDocument(t, s)
	for sev := diagnostic.Fatal; sev <= diagnostic.Hint; sev++ {
		require.NoError(t, snapshot.Verify(t.Context(), doc, s, snapshot.WithRevalidation(sev)), "WithRevalidation(%v)", sev)
	}
	assert.NoError(t, snapshot.Verify(t.Context(), doc, s, snapshot.WithIssueLimit(-1), snapshot.WithIssueLimit(0)), "a later limit of 0")
}

func TestWithMetadata_CopiesItsMapAtConstruction(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "test")
	snap := buildSnapshot(t, s, mustValidInstance(t, s, "Person", []any{"p1"}, map[string]any{"name": "Alice"}))
	m := map[string]string{"k": "before"}
	opt := snapshot.WithMetadata(m)
	m["k"], m["late"] = "after", "x"
	data := mustMarshal(t, snap, opt)
	info, err := snapshot.Stat(t.Context(), data)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"k": "before"}, info.Metadata)
}
