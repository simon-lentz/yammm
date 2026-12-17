package instance

import (
	"context"
	"errors"
	"testing"

	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/yammmtest"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/schema"
)

// cancellationSchema lets one row carry an unknown field beside a property error or an absent composition.
func cancellationSchema(t *testing.T) schema.Schema {
	t.Helper()
	const src = `schema "cancellation"

type Target {
	id String primary
}

part type Part {
	id String primary
}

type Row {
	id String primary
	count Integer
	--> LINK (_) Target
	*-> PARTS (one:many) Part
}
`
	s, err := schema.LoadString(t.Context(), src, "cancellation.yammm")
	if err != nil {
		t.Fatalf("load: %s", err)
	}
	return s
}

// An unknown field stops no pass, so one row reports every defect it holds.
func TestValidate_EachGateReadsItsOwnPassesErrors(t *testing.T) {
	t.Parallel()
	v := NewValidator(cancellationSchema(t))

	t.Run("a property error beside an unknown field reports both", func(t *testing.T) {
		t.Parallel()
		_, err := v.ValidateOne(t.Context(), "Row", RawInstance{
			Properties: map[string]any{
				"id": "r1", "count": "not a number",
				"extra": "x",
				"parts": []any{map[string]any{"id": "p1"}},
			},
		})
		if !errors.Is(err, diag.E_TYPE_MISMATCH) {
			t.Errorf("the property error is missing: %s", err)
		}
		if !errors.Is(err, diag.E_UNKNOWN_FIELD) {
			t.Errorf("the unknown field is missing: %s", err)
		}
	})

	t.Run("an unknown field beside an absent required composition reports both", func(t *testing.T) {
		t.Parallel()
		_, err := v.ValidateOne(t.Context(), "Row", RawInstance{
			Properties: map[string]any{
				"id":    "r1",
				"extra": "x",
			},
		})
		if !errors.Is(err, diag.E_UNKNOWN_FIELD) {
			t.Errorf("the unknown field is missing: %s", err)
		}
		if !errors.Is(err, diag.E_UNRESOLVED_REQUIRED_COMPOSITION) {
			t.Errorf("the absent required composition is missing: %s", err)
		}
	})
}

// A caller must not read a timeout's partial findings as findings about the data.
func TestValidateOne_CancelledMidRowReturnsTheCancellationAlone(t *testing.T) {
	t.Parallel()
	v := NewValidator(cancellationSchema(t))
	rows := map[string]RawInstance{
		"a refused row": {Properties: map[string]any{"id": "r1", "count": "not a number"}},
		"a valid row":   {Properties: map[string]any{"id": "r1", "count": int64(3), "parts": []any{map[string]any{"id": "p1"}}}},
	}
	if _, err := v.ValidateOne(t.Context(), "Row", rows["a valid row"]); err != nil {
		t.Fatalf("the valid row is refused: %v", err)
	}
	for name, raw := range rows {
		total := yammmtest.CountChecks(t.Context(), func(ctx context.Context) { _, _ = v.ValidateOne(ctx, "Row", raw) })
		for n := range total {
			ctx := yammmtest.NewCheckContext(t.Context(), n+1)
			inst, res := diagtest.Issues(t, func() (ValidInstance, error) {
				return v.ValidateOne(ctx, "Row", raw)
			})
			if !inst.IsZero() {
				t.Errorf("%s, check %d: a cancelled row yielded an instance", name, n+1)
			}
			if !res.HasCode(diag.E_CONTEXT_CANCELLED) {
				t.Fatalf("%s, check %d: the cancellation is missing: %s", name, n+1, res)
			}
			for is := range res.Issues() {
				if is.Code() != diag.E_CONTEXT_CANCELLED {
					t.Errorf("%s, check %d: a cancelled row kept a partial diagnostic: %s %s", name, n+1, is.Code(), is.Message())
				}
			}
		}
	}
}

// A row that errs and is cancelled in one pass records both, so a caller can tell a failed row from an
// abandoned one.
func TestValidateProperties_CancellationRecordedAtEveryExit(t *testing.T) {
	t.Parallel()
	v := NewValidator(cancellationSchema(t))
	raws := []RawInstance{{Properties: map[string]any{"id": "r1", "count": "not a number"}}}
	total := yammmtest.CountChecks(t.Context(), func(ctx context.Context) { _, _ = v.Validate(ctx, "Row", raws) })

	for n := range total {
		_, err := v.Validate(yammmtest.NewCheckContext(t.Context(), n+1), "Row", raws)
		if !errors.Is(err, diag.E_CONTEXT_CANCELLED) {
			t.Errorf("check %d: a row cancelled while it was erroring did not record the cancellation: %s", n+1, err)
		}
	}
}

// The parent unwinds through its own exits, which must add no second one.
func TestValidate_NestedBatchCancellationIsReportedOnce(t *testing.T) {
	t.Parallel()
	v := NewValidator(cancellationSchema(t))
	raws := []RawInstance{{
		Properties: map[string]any{
			"id":    "r1",
			"parts": []any{map[string]any{"id": "p1", "Id": "p2"}},
		},
	}}
	total := yammmtest.CountChecks(t.Context(), func(ctx context.Context) { _, _ = v.Validate(ctx, "Row", raws) })

	for at := range total {
		_, res := diagtest.Issues(t, func() ([]ValidInstance, error) {
			return v.Validate(yammmtest.NewCheckContext(t.Context(), at+1), "Row", raws)
		})
		n := 0
		for is := range res.Issues() {
			if is.Code() == diag.E_CONTEXT_CANCELLED {
				n++
			}
		}
		if n != 1 {
			t.Errorf("check %d: the cancellation was reported %d times, want once: %s", at+1, n, res)
		}
	}
}

// panicsAtCheck panics at its at-th Err call and reports [context.Canceled] from then on.
type panicsAtCheck struct {
	context.Context //nolint:containedctx // a decorator holds the context it wraps
	at, seen        int64
}

func (c *panicsAtCheck) Err() error {
	c.seen++
	if c.seen == c.at {
		panic("a check panics")
	}
	if c.seen > c.at {
		return context.Canceled
	}
	return nil
}

// validateOneRecovering is ValidateOne on ctx, and reports false when a panic left it.
func validateOneRecovering(ctx context.Context, v *Validator, typeName string, raw RawInstance) (returned bool, err error) {
	defer func() {
		if recover() != nil {
			returned = false
		}
	}()
	_, err = v.ValidateOne(ctx, typeName, raw)
	return true, err
}

// A panic in an invariant is a library defect, which a deadline must not hide.
func TestValidate_ARowsInternalErrorOutlivesTheCancellation(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadString(t.Context(), `schema "defect"

type Row {
	id String primary
	! "named" id != "bad"
}
`, "defect.yammm")
	if err != nil {
		t.Fatalf("load: %s", err)
	}
	v := NewValidator(s)
	raws := []RawInstance{{Properties: map[string]any{"id": "a"}}}
	total := yammmtest.CountChecks(t.Context(), func(ctx context.Context) { _, _ = v.Validate(ctx, "Row", raws) })

	defects := 0
	for at := range total {
		func() {
			defer func() { _ = recover() }()
			valid, err := v.Validate(&panicsAtCheck{Context: t.Context(), at: at + 1}, "Row", raws)
			if !errors.Is(err, diag.E_INTERNAL) {
				return
			}
			defects++
			if valid != nil {
				t.Errorf("check %d: a cancelled batch returned instances: %v", at+1, valid)
			}
			if !errors.Is(err, diag.E_CONTEXT_CANCELLED) {
				t.Errorf("check %d: the cancellation is missing beside the defect: %s", at+1, err)
			}
		}()
	}
	if defects == 0 {
		t.Error("no check drew an E_INTERNAL")
	}
}

// Each child of the batch keeps its own.
func TestValidateOne_AComposedChildsInternalErrorOutlivesTheCancellation(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadString(t.Context(), `schema "defect"

part type Line {
	id String primary
	! "named" id != "bad"
}

type Order {
	id String primary
	*-> LINES (_:many) Line
}
`, "defect.yammm")
	if err != nil {
		t.Fatalf("load: %s", err)
	}
	v := NewValidator(s)
	raw := RawInstance{Properties: map[string]any{
		"id":    "o1",
		"lines": []any{map[string]any{"id": "a"}, map[string]any{"id": "b"}},
	}}
	total := yammmtest.CountChecks(t.Context(), func(ctx context.Context) { _, _ = v.ValidateOne(ctx, "Order", raw) })

	defects := make(map[string]bool)
	for at := range total {
		returned, err := validateOneRecovering(&panicsAtCheck{Context: t.Context(), at: at + 1}, v, "Order", raw)
		if !returned {
			continue
		}
		for is := range diagtest.Failures(t, err).Issues() {
			if is.Code() != diag.E_INTERNAL {
				continue
			}
			defects[is.Path()] = true
			if !errors.Is(err, diag.E_CONTEXT_CANCELLED) {
				t.Errorf("check %d: the cancellation is missing beside the defect: %v", at+1, err)
			}
		}
	}
	for _, path := range []string{"$.lines[0]", "$.lines[1]"} {
		if !defects[path] {
			t.Errorf("no check drew an E_INTERNAL at %s; drew %v", path, defects)
		}
	}
}

func TestKeepInternalErrors(t *testing.T) {
	t.Parallel()
	c := diag.NewCollector(diag.NoLimit)
	c.Collect(diag.NewIssue(diag.Error, diag.E_TYPE_MISMATCH, "a partial finding").Build())
	c.Collect(diag.NewIssue(diag.Fatal, diag.E_INTERNAL, "a library defect").Build())
	c.Collect(diag.NewIssue(diag.Error, diag.E_MISSING_REQUIRED, "another partial finding").Build())

	kept := keepInternalErrors(c.Result())

	n := 0
	for is := range kept.Issues() {
		n++
		if is.Code() != diag.E_INTERNAL {
			t.Errorf("a partial finding survived: %s %s", is.Code(), is.Message())
		}
	}
	if n != 1 {
		t.Errorf("kept %d issues, want the one E_INTERNAL", n)
	}

	two := diag.NewCollector(diag.NoLimit)
	two.Collect(diag.NewIssue(diag.Fatal, diag.E_INTERNAL, "a library defect").Build())
	two.Collect(diag.NewIssue(diag.Fatal, diag.E_INTERNAL, "a second library defect").Build())
	if kept := keepInternalErrors(two.Result()); kept.Len() != 2 || kept.LimitReached() {
		t.Errorf("two stored defects kept %d, limit reached %v; want both, no limit", kept.Len(), kept.LimitReached())
	}

	empty := diag.NewCollector(diag.NoLimit)
	empty.Collect(diag.NewIssue(diag.Error, diag.E_TYPE_MISMATCH, "a partial finding").Build())
	if kept := keepInternalErrors(empty.Result()); diagtest.Err(kept) != nil {
		t.Errorf("a row with no internal error kept something: %s", kept)
	}
}

// The count includes an E_INTERNAL the row's own capped collector could not store.
func TestKeepInternalErrors_CountsTheInternalErrorsItsInputDropped(t *testing.T) {
	t.Parallel()
	c := diag.NewCollector(1)
	c.Collect(diag.NewIssue(diag.Fatal, diag.E_INTERNAL, "a library defect").Build())
	c.Collect(diag.NewIssue(diag.Fatal, diag.E_INTERNAL, "a second library defect").Build())

	kept := keepInternalErrors(c.Result())

	if got := kept.SeverityCounts().Fatal; got != 2 {
		t.Errorf("SeverityCounts().Fatal = %d, want 2", got)
	}
	if got := kept.CodeCounts(diag.Fatal)[diag.E_INTERNAL]; got != 2 {
		t.Errorf("CodeCounts(Fatal)[E_INTERNAL] = %d, want 2", got)
	}
	if got := kept.Len(); got != 1 {
		t.Errorf("Len() = %d, want the one stored E_INTERNAL", got)
	}
	if !kept.LimitReached() {
		t.Error("LimitReached() = false, want true")
	}
	if got := kept.DroppedCount(); got != 1 {
		t.Errorf("DroppedCount() = %d, want 1", got)
	}
}
