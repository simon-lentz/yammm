package cli

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"testing"

	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/snapshot"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

func TestAtSourceRoot_PlacesAnIssueAtTheRootOfItsSource(t *testing.T) {
	t.Parallel()
	source := yammmtest.Must(location.NewSourceID("d.json"))
	elsewhere := location.Span{Source: yammmtest.Must(location.NewSourceID("e.json")), Start: location.Position{Line: 3, Column: 1}, End: location.Position{Line: 3, Column: 4}}
	issue := diag.NewIssue(diag.Error, instance.E_INSTANCE_TYPE_NOT_FOUND, "no type Nope").
		WithSpan(elsewhere).
		WithPath("e.json", "$.Nope[0]").
		WithDetail(diag.DetailKeyType, "Nope").
		Build()
	want := diag.NewIssue(diag.Error, instance.E_INSTANCE_TYPE_NOT_FOUND, "no type Nope").
		WithPath(source.String(), "$").
		WithDetail(diag.DetailKeyType, "Nope").
		Build()
	if got := atSourceRoot(source)(issue); !reflect.DeepEqual(got, want) {
		t.Errorf("placed %#v\nwant %#v", got, want)
	}
}

func TestFailureIssues(t *testing.T) {
	t.Parallel()

	t.Run("a nil error is the empty result", func(t *testing.T) {
		t.Parallel()
		got := FailureIssues(nil)
		if got.Len() != 0 || got.LimitReached() || got.DroppedCount() != 0 {
			t.Errorf("FailureIssues(nil) = %v, want the empty result", got)
		}
	})

	t.Run("a ResultError is the result it holds", func(t *testing.T) {
		t.Parallel()
		c := diag.NewCollector(diag.NoLimit)
		c.Collect(diag.NewIssue(diag.Error, instance.E_CONSTRAINT_FAIL, "first").Build())
		c.Collect(diag.NewIssue(diag.Fatal, snapshot.E_SNAPSHOT_MALFORMED, "second").Build())
		err := c.Err()
		re, ok := errors.AsType[*diag.ResultError](err)
		if !ok {
			t.Fatalf("Collector.Err() = %T, want *diag.ResultError", err)
		}
		want := slices.Collect(re.Result.Issues())
		if len(want) != 2 {
			t.Fatalf("the collector's failure holds %d issues, want 2", len(want))
		}
		for name, err := range map[string]error{"bare": err, "wrapped": fmt.Errorf("call: %w", err)} {
			got := slices.Collect(FailureIssues(err).Issues())
			if !slices.EqualFunc(got, want, sameIssue) {
				t.Errorf("%s: FailureIssues = %v, want %v", name, got, want)
			}
		}
	})

	t.Run("any other error is one Fatal E_INTERNAL", func(t *testing.T) {
		t.Parallel()
		got := slices.Collect(FailureIssues(errors.New("x")).Issues())
		if len(got) != 1 {
			t.Fatalf("FailureIssues drew %d issues, want 1: %v", len(got), got)
		}
		iss := got[0]
		if iss.Severity() != diag.Fatal || iss.Code() != diag.E_INTERNAL || iss.Message() != "x" {
			t.Errorf("FailureIssues issue = %s %s %q, want %s %s %q",
				iss.Severity(), iss.Code(), iss.Message(), diag.Fatal, diag.E_INTERNAL, "x")
		}
	})
}

func sameIssue(a, b diag.Issue) bool {
	return a.Severity() == b.Severity() && a.Code() == b.Code() && a.Message() == b.Message()
}

// cancellationCounts runs fn cancelled at each context check a run that is never cancelled makes, and returns
// the E_CONTEXT_CANCELLED count of each run.
func cancellationCounts(t *testing.T, fn func(context.Context) diag.Result) []int {
	t.Helper()
	var clean diag.Result
	checks := yammmtest.CountChecks(t.Context(), func(ctx context.Context) { clean = fn(ctx) })
	if checks == 0 || codeCount(clean, diag.E_CONTEXT_CANCELLED) != 0 {
		t.Fatalf("a run never cancelled made %d context checks and drew:\n%s", checks, clean)
	}
	counts := make([]int, 0, checks)
	for at := int64(1); at <= checks; at++ {
		counts = append(counts, codeCount(fn(yammmtest.NewCheckContext(t.Context(), at)), diag.E_CONTEXT_CANCELLED))
	}
	return counts
}

func TestValidateInstances_ACancellationDrawsOneIssue(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadString(t.Context(), teamSchema, "t.yammm")
	if err != nil {
		t.Fatal(err)
	}
	raws := teamRaws([]map[string]any{{"id": "t1", "name": "A"}, {"id": "t2", "name": "B"}}, []map[string]any{{"id": "p1"}, {"id": "p2"}})
	counts := cancellationCounts(t, func(ctx context.Context) diag.Result {
		_, result := validateInstances(ctx, s, raws)
		return result
	})
	for i, got := range counts {
		if got != 1 {
			t.Errorf("cancelled at check %d of %d: %d E_CONTEXT_CANCELLED, want 1", i+1, len(counts), got)
		}
	}
}

// The context is cancelled after N valid instances are added, for every N.
func TestBuildGraph_ACancellationDrawsOneIssue(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadString(t.Context(), teamSchema, "t.yammm")
	if err != nil {
		t.Fatal(err)
	}
	validated, result := validateInstances(t.Context(), s, teamRaws([]map[string]any{{"id": "t1", "name": "A"}, {"id": "t2", "name": "B"}, {"id": "t3", "name": "C"}}, nil))
	if result.Len() != 0 {
		t.Fatalf("validation: %s", result)
	}
	counts := cancellationCounts(t, func(ctx context.Context) diag.Result {
		_, result := buildGraph(ctx, s, nil, validated, diag.Result{})
		return result
	})
	if len(counts) < 4 {
		t.Fatalf("the build made %d context checks, want one per instance and one more", len(counts))
	}
	for i, got := range counts {
		if got != 1 {
			t.Errorf("cancelled at check %d of %d: %d E_CONTEXT_CANCELLED, want 1", i+1, len(counts), got)
		}
	}
}
