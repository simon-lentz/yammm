// The Windows clock behind process times ticks too coarsely for these runs.

//go:build unix

package graph_test

import (
	"strconv"
	"testing"
	"time"

	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/raceskip"
	"github.com/simon-lentz/yammm/internal/schematest"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/schema"
)

// maxLinearRatio separates eight times the listings at linear cost, 8 to 21 on a loaded host, from quadratic
// cost, 41 to 93.
const maxLinearRatio = 32

const listingSchema = "schema \"m\"\ntype T {\n id String primary\n}\ntype X {\n id String primary\n --> M (_:many) T\n}\n"

// listings validates n listings of X x, the i-th naming target "t<i>".
func listings(t *testing.T, s schema.Schema, n int) []instance.ValidInstance {
	t.Helper()
	out := make([]instance.ValidInstance, n)
	for i := range out {
		out[i] = schematest.Valid(t, s, "X", map[string]any{
			"id": "x", "m": []any{map[string]any{"_target_id": "t" + strconv.Itoa(i)}},
		})
	}
	return out
}

func targets(t *testing.T, s schema.Schema, n int) []instance.ValidInstance {
	t.Helper()
	out := make([]instance.ValidInstance, n)
	for i := range out {
		out[i] = schematest.Valid(t, s, "T", map[string]any{"id": "t" + strconv.Itoa(i)})
	}
	return out
}

func TestAddOrMerge_ListingsOfOneKeyCostLinearTime(t *testing.T) {
	raceskip.Skip(t)
	ctx := t.Context()
	s := loadEntry(t, listingSchema)
	for name, targetsFirst := range map[string]bool{"to held targets": true, "to missing targets": false} {
		ratio := yammmtest.CostRatio(t, 500, func(n int) time.Duration {
			g := graph.New(s)
			if targetsFirst {
				for _, target := range targets(t, s, n) {
					if err := g.Add(ctx, target); err != nil {
						t.Fatal(err)
					}
				}
			}
			merges := listings(t, s, n)
			start := yammmtest.CPUTime(t)
			for _, listing := range merges {
				if _, err := g.AddOrMerge(ctx, listing); err != nil {
					t.Fatal(err)
				}
			}
			return yammmtest.CPUTime(t) - start
		})
		if ratio >= maxLinearRatio {
			t.Errorf("%s: eight times the merges cost %.0f times the time, want under %d", name, ratio, maxLinearRatio)
		}
	}
}

func TestAdd_ResolvingAMergedSourcesForwardReferencesCostsLinearTime(t *testing.T) {
	raceskip.Skip(t)
	ctx := t.Context()
	s := loadEntry(t, listingSchema)
	// Below 2000 listings the resolution's own cost hides a quadratic index.
	ratio := yammmtest.CostRatio(t, 2000, func(n int) time.Duration {
		g := graph.New(s)
		for _, listing := range listings(t, s, n) {
			if _, err := g.AddOrMerge(ctx, listing); err != nil {
				t.Fatal(err)
			}
		}
		adds := targets(t, s, n)
		start := yammmtest.CPUTime(t)
		for _, target := range adds {
			if err := g.Add(ctx, target); err != nil {
				t.Fatal(err)
			}
		}
		return yammmtest.CPUTime(t) - start
	})
	if ratio >= maxLinearRatio {
		t.Errorf("eight times the forward references cost %.0f times the time to resolve, want under %d", ratio, maxLinearRatio)
	}
}
