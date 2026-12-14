package graph_test

import (
	"context"
	"testing"

	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/internal/instancetest"
	"github.com/simon-lentz/yammm/internal/yammmtest"
)

// Each graph call that takes a context, cancelled at any check it makes,
// returns an error that reads as the context's: Check while it judges a root a
// merge grew, too.
func TestGraph_ACancelledCallReadsAsTheContextsError(t *testing.T) {
	t.Parallel()
	s := loadGrown(t)
	vendor := instancetest.Valid(t, s, "Vendor", map[string]any{"id": vendor1})
	grown := grownGraph(t, s,
		map[string]any{"vendors": vendors(vendor1, vendor2)},
		map[string]any{"vendors": vendors(vendor3, vendor4)},
	)
	for name, call := range map[string]func(ctx context.Context) error{
		"Add": func(ctx context.Context) error { return graph.New(s).Add(ctx, vendor) },
		"AddOrMerge": func(ctx context.Context) error {
			_, err := graph.New(s).AddOrMerge(ctx, vendor)
			return err
		},
		"Check": grown.Check,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			yammmtest.AssertCancelledCallsUnwrap(t, call)
		})
	}
}
