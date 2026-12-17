package snapshot_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/snapparts"
	"github.com/simon-lentz/yammm/internal/snappartstest"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/snapshot"
)

const vSchema = `schema "v"

part type Card {
	last4 String primary
}

abstract type Base {
	id String primary
}

type Holder {
	id String primary
	*-> CARDS (many) Card
}
`

func vLoad(t *testing.T) schema.Schema {
	t.Helper()
	s, err := schema.LoadString(t.Context(), vSchema, "v.yammm")
	if err != nil {
		t.Fatalf("schema: %s", err)
	}
	return s
}

func vID(t *testing.T, s schema.Schema, n string) schema.TypeID {
	t.Helper()
	ty, ok := s.Type(n)
	if !ok {
		t.Fatalf("%s missing", n)
	}
	return ty.ID()
}

// holderWithCard is Holder h1 holding the part Card 4242.
func holderWithCard(holder, card schema.TypeID) snapparts.Instance {
	return snapparts.Instance{
		TypeID:     holder,
		PrimaryKey: immutable.WrapKey([]any{"h1"}),
		Properties: immutable.WrapProperties(map[string]any{"id": "h1"}),
		Composed: map[string][]snapparts.Instance{"CARDS": {{
			TypeID:     card,
			PrimaryKey: immutable.WrapKey([]any{"4242"}),
			Properties: immutable.WrapProperties(map[string]any{"last4": "4242"}),
		}}},
	}
}

// A composed part stands in the types table and in no group.
func TestRootGroup_AnEmptyPartGroupIsRefused(t *testing.T) {
	ctx := context.Background()
	s := vLoad(t)
	holder, card := vID(t, s, "Holder"), vID(t, s, "Card")

	built := snappartstest.Loaded(t, s, snapparts.Parts{
		Types:     []schema.TypeID{holder},
		Instances: []snapparts.Instance{holderWithCard(holder, card)},
	})
	data, err := snapshot.Marshal(ctx, built)
	if err != nil {
		t.Fatalf("marshal: %s", err)
	}
	if _, err := snapshot.Unmarshal(ctx, data, s); err != nil {
		t.Fatalf("a composed part under a real root must load: %s", err)
	}
	const holderGroup = `"instances":[{"type":1,`
	doc := strings.Replace(string(data), holderGroup, `"instances":[{"type":0,"items":[]},{"type":1,`, 1)
	if doc == string(data) {
		t.Fatalf("fixture shape changed; %s not found in %s", holderGroup, data)
	}
	_, lres := diagtest.Capture(t, func(warn func(diag.Issue)) (graph.Snapshot, error) {
		return snapshot.Unmarshal(ctx, []byte(doc), s, snapshot.WithIntegrityCheck(false), snapshot.WithWarnings(warn))
	})
	if !lres.HasCode(diag.E_SNAPSHOT_INVALID_ROOT) || !strings.Contains(lres.String(), "instances entry 0 denotes") {
		t.Errorf("Load accepted an empty part-type group: %s", lres)
	}
}

// This library writes no such document, but a foreign writer can.
func TestRootGroup_LoadRefusesIneligibleTypes(t *testing.T) {
	ctx := context.Background()
	s := vLoad(t)
	holder, card := vID(t, s, "Holder"), vID(t, s, "Card")
	built := snappartstest.Loaded(t, s, snapparts.Parts{
		Types:     []schema.TypeID{holder},
		Instances: []snapparts.Instance{holderWithCard(holder, card)},
	})
	data, err := snapshot.Marshal(ctx, built)
	if err != nil {
		t.Fatalf("marshal: %s", err)
	}
	const holderGroup = `"instances":[{"type":1,`
	doc := strings.Replace(string(data), holderGroup, `"instances":[{"type":0,`, 1)
	if doc == string(data) {
		t.Fatalf("fixture shape changed; %s not found in %s", holderGroup, data)
	}
	_, readErr := snapshot.Unmarshal(ctx, []byte(doc), s, snapshot.WithIntegrityCheck(false))
	if !errors.Is(readErr, diag.E_SNAPSHOT_INVALID_ROOT) {
		t.Errorf("Load accepted a part type as a root group: %s", readErr)
	}

	for _, id := range []schema.TypeID{card, vID(t, s, "Base")} {
		for shape, parts := range map[string]snapparts.Parts{
			"denoted": {Types: []schema.TypeID{id}},
			"populated": {Instances: []snapparts.Instance{{
				TypeID: id, PrimaryKey: immutable.WrapKey([]any{"x"}),
				Properties: immutable.WrapProperties(map[string]any{"id": "x"}),
			}}},
		} {
			if _, err := snapshot.Unmarshal(ctx, snappartstest.Document(t, s, parts), s); !errors.Is(err, diag.E_SNAPSHOT_INVALID_ROOT) {
				t.Errorf("%s, %s: Load drew %s, want %s", id, shape, err, diag.E_SNAPSHOT_INVALID_ROOT)
			}
		}
	}
}
