package test

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/graph/snapshot"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/diagnostictest"
	"github.com/simon-lentz/yammm/internal/schematest"
	"github.com/simon-lentz/yammm/neo4j"
	"github.com/simon-lentz/yammm/schema"
)

const nameSchema = `schema "names"

type T {
	id String primary
	--> LINKS (many) U {
		w Integer
	}
	--> NEEDS (one) U
	*-> PARTS (many) P
}

type U {
	id String primary
}

part type P {
	pid String primary
}
`

func TestMessages_RepeatANameCutToItsHead(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, loadErr := schema.LoadString(ctx, nameSchema, "names.yammm")
	require.NoError(t, loadErr)
	c := &echoChecker{t: t, judged: map[string]int{}}

	v := instance.NewValidator(s)
	for _, props := range []map[string]any{
		{"id": "a", longText: "x"},
		{"id": "a", "links": []any{map[string]any{"_target_id": "u", longText: 1}}},
	} {
		_, r := diagnostictest.Issues(t, func() (instance.ValidInstance, error) {
			return v.ValidateOne(ctx, "T", instance.RawInstance{Properties: props})
		})
		require.Error(t, diagnostictest.Err(r), "%v", props)
		c.result("validator", r)
	}
	_, r := diagnostictest.Issues(t, func() (instance.ValidInstance, error) {
		return v.ValidateOne(ctx, longText, instance.RawInstance{Properties: map[string]any{"id": "a"}})
	})
	c.result("validator", r)

	held := graph.New(s)
	require.NoError(t, held.Add(ctx, schematest.Valid(t, s, "U", map[string]any{"id": "u"})))
	inst, validateErr := v.ValidateOne(ctx, "T", instance.RawInstance{Properties: map[string]any{
		"id": "a", "links": []any{map[string]any{"_target_id": "u", "w": 1}},
	}})
	require.False(t, inst.IsZero(), validateErr)
	require.NoError(t, held.Add(ctx, inst))
	data, mr := diagnostictest.Issues(t, func() ([]byte, error) {
		return snapshot.Marshal(ctx, held.Snapshot())
	})
	require.NotNil(t, data, mr)
	long := []byte(`"` + longText + `"`)
	for _, doc := range [][]byte{
		bytes.Replace(data, []byte(`"LINKS"`), long, 1),
		bytes.Replace(data, []byte(`"absent"`), long, 1),
		bytes.Replace(data, []byte(`"types"`), long, 1),
		append(bytes.TrimSuffix(bytes.TrimSpace(data), []byte("}")), []byte(`, `+string(long)+`: 1}`)...),
	} {
		_, r := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (graph.Snapshot, error) {
			return snapshot.Unmarshal(ctx, doc, s, snapshot.WithWarnings(warn))
		})
		require.Error(t, diagnostictest.Err(r), "%.200s", doc)
		c.result("snapshot.Load", r)
	}

	z := strings.Repeat("z", 40)
	fs, loadErr := schema.LoadString(ctx, "schema \"folds\"\n\ntype F {\n\tid String primary\n\t"+z+" Integer\n\t--> "+strings.ToUpper(z)+
		"_R (many) G {\n\t\t"+z+" Integer\n\t}\n}\n\ntype G {\n\t"+z+" String primary\n}\n", "folds.yammm")
	require.NoError(t, loadErr)
	upper, mixed := strings.ToUpper(z), strings.ToUpper(z[1:])+"z"
	fv := instance.NewValidator(fs)
	for _, props := range []map[string]any{
		{"id": "a", upper: 1, mixed: 2},
		{"id": "a", upper + "_R": []any{}, mixed + "_r": []any{}},
		{"id": "a", z + "_r": []any{map[string]any{"_target_" + upper: "g", "_target_" + mixed: "g"}}},
		{"id": "a", z + "_r": []any{map[string]any{"_target_" + z: "g", upper: 1, mixed: 2}}},
	} {
		_, r := diagnostictest.Issues(t, func() (instance.ValidInstance, error) {
			return fv.ValidateOne(ctx, "F", instance.RawInstance{Properties: props})
		})
		require.Error(t, diagnostictest.Err(r), "%v", props)
		c.result("validator", r)
	}
	_, err := instance.BuilderFor(s, longText)
	c.err("instance.SchemaBuilder", err)
	b, err := instance.BuilderFor(s, "T")
	require.NoError(t, err)
	_, err = b.Property("id", "a").Property(longText, 1).Build()
	c.err("instance.SchemaBuilder", err)
	b, _ = instance.BuilderFor(s, "T")
	_, err = b.Property("id", "a").EdgeTo(longText, "u").Build()
	c.err("instance.SchemaBuilder", err)

	_, err = neo4j.CoerceParams(map[string]any{longText: "x"}, neo4j.ParamTypes{longText: schematest.Constraint(t, "Float")})
	c.err("neo4j.CoerceParams", err)
	_, err = neo4j.CoerceParams(nil, neo4j.ParamTypes{longText: schema.ListConstraint{}})
	c.err("neo4j.CoerceParams", err)

	_, err = snapshot.Marshal(ctx, held.Snapshot(), snapshot.WithMetadata(map[string]string{longText + "\xff": "v"}))
	c.err("snapshot.Marshal", err)
	_, err = snapshot.Marshal(ctx, held.Snapshot(), snapshot.WithMetadata(map[string]string{longText: "\xff"}))
	c.err("snapshot.Marshal", err)
	_, err = snapshot.Marshal(ctx, held.Snapshot(), snapshot.WithCreatedAt(time.Date(2026, 1, 1, 0, 0, 0, 0, time.FixedZone(longText+"\n\xff", 30))))
	c.err("snapshot.Marshal", err)
	_, err = snapshot.Marshal(ctx, held.Snapshot(), snapshot.WithIndent(longText))
	c.err("snapshot.Marshal", err)
	unknown := bytes.Replace(data, []byte(`"U"`), long, 1)
	_, r = diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (graph.Snapshot, error) {
		return snapshot.Unmarshal(ctx, unknown, s, snapshot.WithWarnings(warn))
	})
	c.result("snapshot.Load", r)
	_, r = diagnostictest.Issues(t, func() (*snapshot.Info, error) {
		return snapshot.Stat(ctx, bytes.Replace(unknown, []byte(`"T"`), long, 1))
	})
	c.result("snapshot.Info", r)

	for _, where := range []string{
		"validator", "instance.SchemaBuilder",
		"neo4j.CoerceParams", "snapshot.Marshal", "snapshot.Load", "snapshot.Info",
	} {
		assert.NotZero(t, c.judged[where], where)
	}
}
