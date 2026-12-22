package test

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/graph/snapshot"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/diagnostictest"
	"github.com/simon-lentz/yammm/schema"
)

const (
	declaredSchemaName = "fleet_vehicles_with_a_name_past_the_cut"
	declaredTypeName   = "VehicleWithANameThatRunsPastTheCut"
	declaredPartName   = "SpareWheelWithANameThatRunsPastTheCut"
	declaredRoot       = "embedded://fleet/Users/someone/projects/fleet-data/schemas"
)

const declaredSchema = `schema "` + declaredSchemaName + `"

type ` + declaredTypeName + ` {
	vin String primary
	year Integer
	--> SERVICED_BY (many) Garage
	*-> SPARE (many) Wheel
}

type Garage {
	gid String primary
}

part type Wheel {
	position String primary
}

part type ` + declaredPartName + ` {
	position String primary
}
`

// A cut identity can read as the type it is compared with, so only what the data or the caller writes is cut.
// An identity no schema resolves is cut by its parts, so its type name survives.
func TestMessages_NameADeclaredIdentityWhole(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, err := schema.LoadSourcesWithEntry(ctx, map[string][]byte{"vehicles.yammm": []byte(declaredSchema)},
		"vehicles.yammm", schema.WithSourcesOnly(true), schema.WithSyntheticRoot(declaredRoot))
	require.NoError(t, err)
	messages := func(r diagnostic.Result) string {
		var b strings.Builder
		for issue := range r.Issues() {
			b.WriteString(issue.Message() + "\n")
		}
		return b.String()
	}
	wantWhole := func(where string, r diagnostic.Result, want string) {
		t.Helper()
		assert.Contains(t, messages(r), want, where)
	}

	marshal := func(raws ...map[string]any) []byte {
		t.Helper()
		held := graph.New(s)
		v := instance.NewValidator(s)
		for _, props := range raws {
			typeName := declaredTypeName
			if _, ok := props["gid"]; ok {
				typeName = "Garage"
			}
			inst, err := v.ValidateOne(ctx, typeName, instance.RawInstance{Properties: props})
			require.False(t, inst.IsZero(), err)
			if err := held.Add(ctx, inst); err != nil {
				assert.ErrorIs(t, err, graph.E_DUPLICATE_PK)
			}
		}
		data, err := snapshot.Marshal(ctx, held.Snapshot())
		require.NotNil(t, data, err)
		return data
	}
	edit := func(data []byte, old, replacement string) []byte {
		t.Helper()
		require.True(t, bytes.Contains(data, []byte(old)), "the document holds no %s: %s", old, data)
		return bytes.ReplaceAll(data, []byte(old), []byte(replacement))
	}
	data := marshal(
		map[string]any{"gid": "g1"},
		map[string]any{"vin": "v1", "year": 2020, "serviced_by": []any{map[string]any{"_target_gid": "g1"}}},
		map[string]any{"vin": "v2"},
	)
	ref := declaredSchemaName + "#" + declaredTypeName
	for _, c := range []struct {
		old, replacement, want string
		opts                   []snapshot.Option
	}{
		{old: `"SERVICED_BY"`, replacement: `"SERVICED_AT"`, want: "of " + ref + "["},
		{old: `"v2"`, replacement: `"v1"`, want: `"` + ref + `"`},
		{old: `"name":"Garage"`, replacement: `"name":"` + declaredTypeName + `"`, want: "carry one identity " + ref},
		{old: `"target_type":0`, replacement: `"target_type":1`, want: "targets " + ref},
		{old: `"year":2020`, replacement: `"year":"x"`, want: "revalidation of " + ref + "[", opts: []snapshot.Option{snapshot.WithRevalidation(diagnostic.Error)}},
		{old: `"name":"Garage"`, replacement: `"name":"MissingTypeWithANameRunningPastTheCut"`, want: "names " + declaredSchemaName + "#MissingType"},
	} {
		_, r := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (graph.Snapshot, error) {
			return snapshot.Unmarshal(ctx, edit(data, c.old, c.replacement), s, append([]snapshot.Option{snapshot.WithWarnings(warn)}, c.opts...)...)
		})
		wantWhole("snapshot.Load", r, c.want)
	}
	duplicated := marshal(map[string]any{"vin": "v1"}, map[string]any{"vin": "v1", "year": 2020})
	_, r := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (graph.Snapshot, error) {
		return snapshot.Unmarshal(ctx, edit(duplicated, `,"conflict":{"type":0,"key":["v1"]}`, ""), s, snapshot.WithWarnings(warn))
	})
	wantWhole("snapshot.Load", r, "("+ref+"[")
	_, r = diagnostictest.Issues(t, func() (*snapshot.Info, error) {
		return snapshot.Stat(ctx, edit(data, `"v2"`, `"v1"`))
	})
	wantWhole("snapshot.Info", r, `#"`+declaredTypeName[:32]+`"…`)
}
