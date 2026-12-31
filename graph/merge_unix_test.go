// The Windows clock behind process times ticks too coarsely for these runs.

//go:build unix

package graph_test

import (
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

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

// clientListings validates n listings of one Person, the i-th naming Company i.
func clientListings(t *testing.T, s schema.Schema, n int) []instance.ValidInstance {
	t.Helper()
	out := make([]instance.ValidInstance, n)
	for i := range out {
		out[i] = schematest.Valid(t, s, "Person", object{"id": "p", "clients": toAll(strconv.Itoa(i))})
	}
	return out
}

func companies(t *testing.T, s schema.Schema, n int) []instance.ValidInstance {
	t.Helper()
	out := make([]instance.ValidInstance, n)
	for i := range out {
		out[i] = schematest.Valid(t, s, "Company", object{"id": strconv.Itoa(i)})
	}
	return out
}

// cpuTimeOfAdding returns the CPU time g takes to add or merge insts.
func cpuTimeOfAdding(t *testing.T, g *graph.Graph, insts []instance.ValidInstance) time.Duration {
	t.Helper()
	start := yammmtest.CPUTime(t)
	for _, inst := range insts {
		if _, err := g.AddOrMerge(t.Context(), inst); err != nil {
			t.Fatal(err)
		}
	}
	return yammmtest.CPUTime(t) - start
}

func TestAddOrMerge_ListingsOfOneKeyCostLinearTime(t *testing.T) {
	raceskip.Skip(t)
	s := loadSchema(t, "people")
	for name, targetsFirst := range map[string]bool{"to held targets": true, "to missing targets": false} {
		ratio := yammmtest.CostRatio(t, maxLinearRatio, 500, func(n int) time.Duration {
			g := graph.New(s)
			if targetsFirst {
				mustAdd(t, g, companies(t, s, n)...)
			}
			return cpuTimeOfAdding(t, g, clientListings(t, s, n))
		})
		assert.Less(t, ratio, float64(maxLinearRatio), "%s: the time of eight times the merges over the time of one", name)
	}
}

func TestAddOrMerge_ResolvingForwardReferencesCostsLinearTime(t *testing.T) {
	raceskip.Skip(t)
	s := loadSchema(t, "people")
	// Below 2000 listings the resolution's own cost hides a quadratic index.
	ratio := yammmtest.CostRatio(t, maxLinearRatio, 2000, func(n int) time.Duration {
		g := graph.New(s)
		cpuTimeOfAdding(t, g, clientListings(t, s, n))
		return cpuTimeOfAdding(t, g, companies(t, s, n))
	})
	assert.Less(t, ratio, float64(maxLinearRatio), "the time to resolve eight times the forward references over the time of one")
}
