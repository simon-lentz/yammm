package graph_test

import (
	"context"
	"errors"
	"math/rand"
	"slices"
	"sync"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/instancetest"
	"github.com/simon-lentz/yammm/schema"
)

func FuzzGraph_ConcurrentOperations(f *testing.F) {
	f.Add(int64(0), 10, 5)
	f.Add(int64(42), 20, 10)
	f.Add(int64(12345), 50, 20)
	f.Add(int64(-1), 100, 50)

	f.Fuzz(func(t *testing.T, seed int64, numWorkers, opsPerWorker int) {
		if numWorkers < 1 {
			numWorkers = 1
		}
		if numWorkers > 100 {
			numWorkers = 100
		}
		if opsPerWorker < 1 {
			opsPerWorker = 1
		}
		if opsPerWorker > 50 {
			opsPerWorker = 50
		}

		s := buildFuzzSchema(t)
		g := graph.New(s)
		ctx := t.Context()

		var wg sync.WaitGroup
		for w := range numWorkers {
			wg.Go(func() {
				r := rand.New(rand.NewSource(seed + int64(w))) //nolint:gosec // fuzz test
				runFuzzOperations(t, g, s, ctx, r, w, opsPerWorker)
			})
		}
		wg.Wait()

		verifyGraphConsistency(t, g)
	})
}

func buildFuzzSchema(t *testing.T) schema.Schema {
	t.Helper()

	s, err := schema.LoadString(t.Context(), `schema "fuzz"

type Person {
	id String primary
	name String required
	--> FRIEND (_:one) Person
}
`, "fuzz.yammm")
	if err != nil {
		t.Fatalf("Failed to build fuzz schema: %s", err)
	}
	return s
}

func runFuzzOperations(t *testing.T, g *graph.Graph, s schema.Schema, ctx context.Context, r *rand.Rand, workerID, numOps int) {
	t.Helper()

	validator := instance.NewValidator(s)

	for range numOps {
		op := r.Intn(4)

		switch op {
		case 0: // Add
			id := r.Intn(100)
			data := map[string]any{"id": formatID(workerID, id), "name": formatName(workerID, id)}
			// Half the instances carry a friend reference, so edges and unresolved records both form.
			if r.Intn(2) == 0 {
				data["friend"] = map[string]any{"_target_id": formatID(workerID, r.Intn(100))}
			}
			inst, err := validator.ValidateOne(ctx, "Person", instance.RawInstance{Properties: data})
			if err != nil {
				t.Errorf("validate Person: %s", err)
				return
			}
			if err := g.Add(ctx, inst); err != nil && !errors.Is(err, diag.E_DUPLICATE_PK) {
				t.Errorf("Add: %v", err)
			}

		case 1: // Snapshot
			snap := g.Snapshot()
			_ = snap.Types()
			_ = slices.Collect(snap.Edges())
			_ = slices.Collect(snap.Unresolved())

		case 2: // Check
			_ = g.Check(ctx)

		case 3: // InstanceByKey
			id := r.Intn(100)
			snap := g.Snapshot()
			_, _ = snap.InstanceByKey(mustTypeID(t, s, "Person"), graph.FormatKey(formatID(workerID, id)))
		}
	}
}

func formatID(workerID, id int) string {
	return "p" + string(rune('A'+workerID%26)) + string(rune('0'+id%10))
}

func formatName(workerID, id int) string {
	return "Person-" + formatID(workerID, id)
}

func verifyGraphConsistency(t *testing.T, g *graph.Graph) {
	t.Helper()

	snap := g.Snapshot()

	types := snap.Types()
	for _, typeName := range types {
		instances := slices.Collect(snap.InstancesOf(typeName))
		for _, inst := range instances {
			_, ok := snap.InstanceByKey(typeName, inst.PrimaryKey().String())
			if !ok {
				t.Errorf("Instance %s/%s not retrievable by key", typeName, inst.PrimaryKey())
			}
		}
	}

	for edge := range snap.Edges() {
		for _, endpoint := range []graph.Instance{edge.Source(), edge.Target()} {
			if _, ok := snap.InstanceByKey(endpoint.TypeID(), endpoint.PrimaryKey().String()); !ok {
				t.Errorf("Edge endpoint %s/%s not in graph", endpoint.TypeID(), endpoint.PrimaryKey())
			}
		}
	}
	for unres := range snap.Unresolved() {
		if _, ok := snap.InstanceByKey(unres.Source().TypeID(), unres.Source().PrimaryKey().String()); !ok {
			t.Errorf("Unresolved source %s/%s not in graph", unres.Source().TypeID(), unres.Source().PrimaryKey())
		}
	}
}

func FuzzGraph_AddSequence(f *testing.F) {
	f.Add(int64(0))
	f.Add(int64(42))
	f.Add(int64(1234567890))

	f.Fuzz(func(t *testing.T, seed int64) {
		s := buildFuzzSchema(t)
		g := graph.New(s)
		ctx := t.Context()

		r := rand.New(rand.NewSource(seed)) //nolint:gosec // fuzz test

		ids := make([]int, 20)
		for i := range ids {
			ids[i] = r.Intn(10)
		}

		for _, id := range ids {
			pk := []any{"p" + string(rune('0'+id))}
			inst := instancetest.Valid(t, s, "Person", map[string]any{"id": pk[0], "name": "Person-" + string(rune('0'+id))})
			if err := g.Add(ctx, inst); err != nil && !errors.Is(err, diag.E_DUPLICATE_PK) {
				t.Errorf("Add: %v", err)
			}
		}

		uniqueIDs := make(map[int]bool)
		for _, id := range ids {
			uniqueIDs[id] = true
		}

		snap := g.Snapshot()
		instanceCount := len(slices.Collect(snap.InstancesOf(mustTypeID(t, s, "Person"))))
		if instanceCount != len(uniqueIDs) {
			t.Errorf("Expected %d instances, got %d", len(uniqueIDs), instanceCount)
		}
	})
}
