package snapshot_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/value"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/snapshot"
)

// fixtureEdge is one edge of fixture.json.
type fixtureEdge struct {
	Label      string         `json:"label"`
	TargetKey  string         `json:"target_key"`
	Properties map[string]any `json:"properties"`
}

type fixtureFile struct {
	Edges []fixtureEdge `json:"edges"`
}

// loadFixture reads the committed fixture, which is hand-curated input and has no regeneration path.
func loadFixture(t *testing.T) fixtureFile {
	t.Helper()
	path := filepath.Join("testdata", "unresolved_edge_props", "fixture.json")
	data, err := os.ReadFile(path)
	require.NoError(t, err, "read fixture")

	// UseNumber hands normalizeFixtureProps each number as its text, as the .ys reader reads it.
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var ff fixtureFile
	require.NoError(t, dec.Decode(&ff), "decode fixture")
	return ff
}

// One edge marshals to the same property bytes resolved and unresolved. The fixture holds two classes of
// encoder drift: several scalar keys, and HTML escapes beside UTF-8.
func TestMarshalLoad_UnresolvedEdgePropertiesGoldenBytes(t *testing.T) {
	s := testSchemaWithEdgeProps(t)
	ctx := context.Background()
	fixture := loadFixture(t)

	for _, edge := range fixture.Edges {
		t.Run(edge.Label, func(t *testing.T) {
			// Without this step a json.Number would be written where production holds an int64 or a float64.
			propsForTarget := immutable.WrapProperties(normalizeFixtureProps(edge.Properties)).Clone()

			// Snapshot A: the target is present.
			targetCompany := mustValidInstance(t, s, "Company",
				[]any{edge.TargetKey}, map[string]any{"id": edge.TargetKey, "title": "t"})
			personA := buildPersonWithEdgeProps(t, s, "pA", edge.TargetKey, propsForTarget)
			//nolint:contextcheck // buildSnapshot uses context.Background() internally; shared helper across the snapshot test suite
			snapResolved := buildSnapshot(t, s, targetCompany, personA)
			require.Len(t, slices.Collect(snapResolved.Edges()), 1, "expected resolved edge")
			require.Empty(t, slices.Collect(snapResolved.Unresolved()), "snapshot A: no unresolved edge expected")

			// Snapshot B: the target is absent.
			personB := buildPersonWithEdgeProps(t, s, "pB", edge.TargetKey, propsForTarget)
			//nolint:contextcheck // buildSnapshot uses context.Background() internally; shared helper across the snapshot test suite
			snapUnresolved := buildSnapshot(t, s, personB)
			require.Empty(t, slices.Collect(snapUnresolved.Edges()), "snapshot B: no resolved edge expected")
			require.Len(t, slices.Collect(snapUnresolved.Unresolved()), 1, "expected unresolved edge")

			dataR, err := snapshot.Marshal(ctx, snapResolved)
			require.NoError(t, err)
			dataU, readErr := snapshot.Marshal(ctx, snapUnresolved)
			require.NoError(t, readErr)

			resolvedProps := extractResolvedEdgeProperties(t, dataR, "EMPLOYER")
			unresolvedProps := extractUnresolvedEdgeProperties(t, dataU)

			require.Equal(t, string(resolvedProps), string(unresolvedProps),
				"resolved and unresolved property payloads must be byte-identical")
		})
	}
}

func buildPersonWithEdgeProps(t *testing.T, s schema.Schema, personID, targetKey string, props map[string]any) instance.ValidInstance {
	t.Helper()
	return mustValidInstanceWithEdgeProps(t, s, "Person",
		[]any{personID}, map[string]any{"id": personID, "name": personID},
		"EMPLOYER", []any{targetKey}, props)
}

// normalizeFixtureProps reads each json.Number by the value rule, as the .ys reader does.
func normalizeFixtureProps(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = value.Read(v)
	}
	return out
}

func extractResolvedEdgeProperties(t *testing.T, data []byte, relation string) []byte {
	t.Helper()
	var doc struct {
		Instances []struct {
			Items []struct {
				Edges map[string][]struct {
					Properties json.RawMessage `json:"properties"`
				} `json:"edges"`
			} `json:"items"`
		} `json:"instances"`
	}
	require.NoError(t, json.Unmarshal(data, &doc))

	for _, group := range doc.Instances {
		for _, inst := range group.Items {
			edges := inst.Edges[relation]
			if len(edges) > 0 {
				return []byte(edges[0].Properties)
			}
		}
	}
	t.Fatalf("no resolved edge for relation %q in marshaled data", relation)
	return nil
}

func extractUnresolvedEdgeProperties(t *testing.T, data []byte) []byte {
	t.Helper()
	var doc struct {
		Diagnostics struct {
			Unresolved []struct {
				Properties json.RawMessage `json:"properties"`
			} `json:"unresolved"`
		} `json:"diagnostics"`
	}
	require.NoError(t, json.Unmarshal(data, &doc))
	require.NotEmpty(t, doc.Diagnostics.Unresolved, "no unresolved entry in marshaled data")
	return []byte(doc.Diagnostics.Unresolved[0].Properties)
}
