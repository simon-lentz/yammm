package snapshot_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/snapparts"
	"github.com/simon-lentz/yammm/internal/snappartstest"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/snapshot"
)

const typeMismatchSchema = `schema "tmis"

type Station {
	id String primary
}

part type Card {
	last4 String primary
}

part type Tag {
	label String primary
}

type Sensor {
	id String primary
	--> FEED (_) Station
	*-> CARDS (many) Card
	*-> TAGS (many) Tag
}
`

func typeMismatchLoad(t *testing.T) schema.Schema {
	t.Helper()
	s, err := schema.LoadString(t.Context(), typeMismatchSchema, "tmis.yammm")
	if err != nil {
		t.Fatalf("schema: %s", err)
	}
	return s
}

func typeMismatchTypeID(t *testing.T, s schema.Schema, n string) schema.TypeID {
	t.Helper()
	ty, ok := s.Type(n)
	if !ok {
		t.Fatalf("%s missing", n)
	}
	return ty.ID()
}

// The target is present, so the dangling-reference check cannot fire instead.
func TestLoad_RefusesEdgeTargetTypeMismatch(t *testing.T) {
	ctx := context.Background()
	s := typeMismatchLoad(t)
	v := instance.NewValidator(s)

	station, validateErr := v.ValidateOne(ctx, "Station", instance.RawInstance{Properties: map[string]any{"id": "a"}})
	if validateErr != nil {
		t.Fatalf("station: %s", validateErr)
	}
	sensor, validateErr := v.ValidateOne(ctx, "Sensor", instance.RawInstance{
		Properties: map[string]any{"id": "s1", "feed": map[string]any{"_target_id": "a"}},
	})
	if validateErr != nil {
		t.Fatalf("sensor: %s", validateErr)
	}
	// The decoy shares the target's key, so the edited edge still finds a root.
	decoy, validateErr := v.ValidateOne(ctx, "Sensor", instance.RawInstance{Properties: map[string]any{"id": "a"}})
	if validateErr != nil {
		t.Fatalf("decoy: %s", validateErr)
	}

	g := graph.New(s)
	if err := g.Add(ctx, station); err != nil {
		t.Errorf("Add: %v", err)
	}
	if err := g.Add(ctx, sensor); err != nil {
		t.Errorf("Add: %v", err)
	}
	if err := g.Add(ctx, decoy); err != nil {
		t.Errorf("Add: %v", err)
	}
	data, err := snapshot.Marshal(ctx, g.Snapshot())
	if err != nil {
		t.Fatalf("marshal: %s", err)
	}

	doc := string(data)
	if !strings.Contains(doc, `{"schema":"tmis","name":"Sensor"}`) ||
		!strings.Contains(doc, `{"schema":"tmis","name":"Station"}`) {
		t.Fatalf("rows not found in %s", doc)
	}
	// Sensor sorts before Station, so the target row moves from 1 to 0.
	edited := strings.Replace(doc, `"target_type":1`, `"target_type":0`, 1)
	if edited == doc {
		t.Fatalf("no target_type edit possible in %s", doc)
	}

	_, readErr := snapshot.Unmarshal(ctx, []byte(edited), s, snapshot.WithIntegrityCheck(false))
	if !errors.Is(readErr, diag.E_SNAPSHOT_TYPE_MISMATCH) {
		t.Errorf("Load did not refuse an edge target contradicting the association: %s", readErr)
	}
}

func TestLoad_RefusesComposedChildTypeMismatch(t *testing.T) {
	ctx := context.Background()
	s := typeMismatchLoad(t)
	sensor, card, tag := typeMismatchTypeID(t, s, "Sensor"), typeMismatchTypeID(t, s, "Card"), typeMismatchTypeID(t, s, "Tag")

	built := snappartstest.Loaded(t, s, snapparts.Parts{
		Types: []schema.TypeID{sensor},
		Instances: []snapparts.Instance{
			{
				TypeID:     sensor,
				PrimaryKey: immutable.WrapKey([]any{"s1"}),
				Properties: immutable.WrapProperties(map[string]any{"id": "s1"}),
				Composed: map[string][]snapparts.Instance{"CARDS": {{
					TypeID:     card,
					PrimaryKey: immutable.WrapKey([]any{"4242"}),
					Properties: immutable.WrapProperties(map[string]any{"last4": "4242"}),
				}}},
			},
			// Puts Tag in the types table, where the edit can name it.
			{
				TypeID:     sensor,
				PrimaryKey: immutable.WrapKey([]any{"s2"}),
				Properties: immutable.WrapProperties(map[string]any{"id": "s2"}),
				Composed: map[string][]snapparts.Instance{"TAGS": {{
					TypeID:     tag,
					PrimaryKey: immutable.WrapKey([]any{"t1"}),
					Properties: immutable.WrapProperties(map[string]any{"label": "t1"}),
				}}},
			},
		},
	})
	data, err := snapshot.Marshal(ctx, built)
	if err != nil {
		t.Fatalf("marshal: %s", err)
	}

	doc := string(data)
	// The rows are Card (0), Sensor (1) and Tag (2).
	edited := strings.Replace(doc, `"composed":{"CARDS":[{"key":["4242"],"type":0`,
		`"composed":{"CARDS":[{"key":["4242"],"type":2`, 1)
	if edited == doc {
		t.Fatalf("no composed type edit possible in %s", doc)
	}

	_, readErr := snapshot.Unmarshal(ctx, []byte(edited), s, snapshot.WithIntegrityCheck(false))
	if !errors.Is(readErr, diag.E_SNAPSHOT_TYPE_MISMATCH) {
		t.Errorf("Load did not refuse a composed child contradicting the composition: %s", readErr)
	}
}
