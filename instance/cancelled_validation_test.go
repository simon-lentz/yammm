package instance_test

import (
	"context"
	"testing"

	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/yammmtest"
)

// A validation cancelled at any check it makes, on a valid row, a refused one
// and inside a composed batch, returns an error that reads as the context's.
func TestValidator_ACancelledValidationReadsAsTheContextsError(t *testing.T) {
	t.Parallel()
	s := loadSrc(t, `schema "p"

part type Line {
	n String primary
	qty Integer
}

type Doc {
	id String primary
	--> NEXT (many) Doc
	*-> LINES (many) Line
	! "some" LINES -> Len > 0
}
`)
	row := func(qty any) instance.RawInstance {
		return instance.RawInstance{Properties: map[string]any{
			"id":    "d",
			"next":  []any{map[string]any{"_target_id": "a"}, map[string]any{"_target_id": "b"}},
			"lines": []any{map[string]any{"n": "a", "qty": qty}, map[string]any{"n": "b"}},
		}}
	}
	v := instance.NewValidator(s, instance.WithIssueLimit(1))
	for name, call := range map[string]func(ctx context.Context) error{
		"ValidateOne on a valid row": func(ctx context.Context) error {
			_, err := v.ValidateOne(ctx, "Doc", row(1))
			return err
		},
		"ValidateOne on a refused row": func(ctx context.Context) error {
			_, err := v.ValidateOne(ctx, "Doc", row("x"))
			return err
		},
		"Validate": func(ctx context.Context) error {
			_, err := v.Validate(ctx, "Doc", []instance.RawInstance{row(1), row("x"), row(2)})
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			yammmtest.AssertCancelledCallsUnwrap(t, call)
		})
	}
}
