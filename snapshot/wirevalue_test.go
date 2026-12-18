package snapshot_test

import (
	"encoding/json"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/schematest"
	"github.com/simon-lentz/yammm/internal/snapparts"
	"github.com/simon-lentz/yammm/internal/snappartstest"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/snapshot"
	"github.com/simon-lentz/yammm/snapshot/snapshottest"
)

// wireTestSchema declares a float in every wire position the emitter must cover.
const wireTestSchema = `schema "wiretest"

type Scale = Float[0.0, 100.0]

type Station {
	id String primary
}

part type Part {
	name String primary
	weight Float
}

type Sensor {
	id String primary
	reading Float
	scale Scale
	samples List<Float>
	embedding Vector[3]
	--> FEED (_) Station {
		gain Float
	}
	*-> PARTS (many) Part
}
`

func loadWireTestSchema(t *testing.T) schema.Schema {
	t.Helper()
	s, err := schema.LoadString(t.Context(), wireTestSchema, "wiretest.yammm")
	require.NoError(t, err)
	return s
}

// An integer at a Float is one no validator stores, so the fixture is a document.
func buildWireTestSnapshot(t *testing.T, s schema.Schema, reading any, samples []any) graph.Snapshot {
	t.Helper()
	stationID := mustTypeID(t, s, "Station")
	sensorID := mustTypeID(t, s, "Sensor")
	gain := wrapProps(map[string]any{"gain": float64(2)})
	sensor := func(id string, reading any, samples []any) snapparts.Instance {
		return snapparts.Instance{TypeID: sensorID, PrimaryKey: wrapKey(id), Properties: wrapProps(map[string]any{
			"id": id, "reading": reading, "scale": float64(5), "samples": samples, "embedding": []any{0.25, float64(1), float64(2)},
		})}
	}

	s1 := sensor("s1", reading, samples)
	s1.Composed = map[string][]snapparts.Instance{"PARTS": {{
		TypeID: mustTypeID(t, s, "Part"), PrimaryKey: wrapKey("p1"),
		Properties: wrapProps(map[string]any{"name": "p1", "weight": float64(3)}),
	}}}
	return snappartstest.Loaded(t, s, snapparts.Parts{
		Attestation: &snapparts.Attestation{Associations: true},
		Instances: []snapparts.Instance{
			{TypeID: stationID, PrimaryKey: wrapKey("st1"), Properties: wrapProps(map[string]any{"id": "st1"})},
			s1,
			sensor("s2", float64(6), []any{float64(8)}),
		},
		Edges: []snapparts.Edge{{
			Relation: "FEED", SourceType: sensorID, SourceKey: wrapKey("s1"), TargetKey: wrapKey("st1"), Properties: gain,
		}},
		Duplicates: []snapparts.Instance{sensor("s1", float64(7), []any{float64(4)})},
		// A missing station: the gain property rides the diagnostics section.
		Unresolved: []snapparts.Unresolved{{
			SourceType: sensorID, SourceKey: wrapKey("s2"), Relation: "FEED", TargetKey: wrapKey("ghost"),
			Reason: "target_missing", Properties: gain,
		}},
	})
}

// marshalFixpoint marshals snap, requires a load of the document to marshal to the same bytes, and returns them.
func marshalFixpoint(t *testing.T, snap graph.Snapshot) string {
	t.Helper()
	data, err := snapshot.Marshal(t.Context(), snap)
	require.NoError(t, err)
	loaded, err := snapshot.Unmarshal(t.Context(), data, snap.Schema())
	require.NoError(t, err)
	again, err := snapshot.Marshal(t.Context(), loaded)
	require.NoError(t, err)
	require.Equal(t, string(data), string(again), "Marshal(Unmarshal(x)) differs from x")
	return string(data)
}

func TestMarshal_FloatEmissionEveryPosition(t *testing.T) {
	t.Parallel()
	s := loadWireTestSchema(t)
	snap := buildWireTestSnapshot(t, s, float64(1860000), []any{float64(1), 2.5})
	doc := marshalFixpoint(t, snap)
	for _, want := range []string{
		`"reading":1860000.0`,        // whole float node property
		`"scale":5.0`,                // aliased float
		`"samples":[1.0,2.5]`,        // list elements, whole and fractional
		`"embedding":[0.25,1.0,2.0]`, // vector elements
		`"weight":3.0`,               // composed child property
		`"reading":7.0`,              // duplicate-section property
		`"reading":6.0`,              // unresolved-source node property
	} {
		assert.Contains(t, doc, want)
	}
	assert.Equal(t, 2, strings.Count(doc, `"gain":2.0`), "gain on the resolved and the unresolved edge")

	loaded, err := snapshot.Unmarshal(t.Context(), []byte(doc), s)
	require.NoError(t, err)
	snapshottest.DiffSnapshots(t, snap, loaded)

	indented, err := snapshot.Marshal(t.Context(), snap, snapshot.WithIndent("\t"))
	require.NoError(t, err)
	yammmtest.Golden(t, "marshal_float_representative.ys", indented)
}

// An integer past 2^53 rounds. The next write states each as a float and is the fixpoint.
func TestRoundTrip_AnIntegerAtAFloatReadsAsItsNearestFloat64(t *testing.T) {
	t.Parallel()
	s := loadWireTestSchema(t)
	const beyondExact = int64(1)<<53 + 1
	snap := buildWireTestSnapshot(t, s, int64(1860000), []any{int64(3), beyondExact})

	inst, ok := snap.InstanceByKey(mustTypeID(t, s, "Sensor"), graph.FormatKey("s1"))
	require.True(t, ok, "the sensor did not load")
	props := inst.Properties().Clone()
	yammmtest.Diff(t, map[string]any{"reading": float64(1860000), "samples": []any{float64(3), float64(9007199254740992)}},
		map[string]any{"reading": props["reading"], "samples": props["samples"]})

	doc := marshalFixpoint(t, snap)
	assert.Contains(t, doc, `"reading":1860000.0`)
	assert.Contains(t, doc, `"samples":[3.0,9007199254740992.0]`)
}

func TestMarshal_ListOfIntegerElementsStayIntShaped(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadString(t.Context(), "schema \"listint\"\n\ntype Tally {\n\tid String primary\n\tcounts List<Integer>\n}\n", "listint.yammm")
	require.NoError(t, err)
	snap := buildSnapshot(t, s, mustValidInstance(t, s, "Tally", []any{"t1"}, map[string]any{"counts": []any{int64(1), int64(2), int64(3)}}))
	data, err := snapshot.Marshal(t.Context(), snap)
	require.NoError(t, err)
	assert.Contains(t, string(data), `"counts":[1,2,3]`)
}

// float32(3.141592653589793) renders "3.1415927", so neither form is a substring of the other.
func TestMarshal_Float64ArmEmitsAtFullWidth(t *testing.T) {
	t.Parallel()
	s := loadWireTestSchema(t)
	data, err := snapshot.Marshal(t.Context(), buildWireTestSnapshot(t, s, math.Pi, []any{float64(1), 2.5}))
	require.NoError(t, err)
	assert.Contains(t, string(data), `"reading":3.141592653589793`)
}

const asHeldSchema = `schema "held"

type T {
	id String primary
	n Integer
	s String
	ts Timestamp
	d Date
	u UUID
	tss List<Timestamp>
	v Vector[2]
	l List<Integer>
	f Float
}
`

// heldSnapshot loads a document whose T a holds props beside its key.
func heldSnapshot(t *testing.T, props map[string]any) (schema.Schema, graph.Snapshot) {
	t.Helper()
	s, err := schema.LoadString(t.Context(), asHeldSchema, "held.yammm")
	require.NoError(t, err)
	props["id"] = "a"
	return s, snappartstest.Loaded(t, s, snapparts.Parts{Instances: []snapparts.Instance{{
		TypeID: mustTypeID(t, s, "T"), PrimaryKey: wrapKey("a"), Properties: wrapProps(props),
	}}})
}

func TestMarshal_MarksEveryHeldFloat(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		prop string
		held any
		want string
	}{
		{"n", float64(0.1), `"n":0.1}`},
		{"n", float64(6), `"n":6.0`},
		{"s", float64(6), `"s":6.0`},
		{"ts", float64(6), `"ts":6.0`},
		{"d", float64(6), `"d":6.0`},
		{"u", float64(6), `"u":6.0`},
		{"tss", []any{float64(6)}, `"tss":[6.0]`},
		{"v", float64(7), `"v":7.0`},
		{"l", float64(8), `"l":8.0`},
		{"l", []any{int64(1), float64(2)}, `"l":[1,2.0]`},
		{"n", []any{float64(6)}, `"n":[6.0]`},
		{"n", map[string]any{"k": float64(6)}, `"n":{"k":6.0}`},
		{"ts", []any{float64(6)}, `"ts":[6.0]`},
		{"f", []any{float64(6)}, `"f":[6.0]`},
		{"v", []any{[]any{float64(6)}, float64(1)}, `"v":[[6.0],1.0]`},
		{"v", "not a vector", `"v":"not a vector"`},
	} {
		_, snap := heldSnapshot(t, map[string]any{c.prop: c.held})
		data, err := snapshot.Marshal(t.Context(), snap)
		require.NoError(t, err)
		assert.Contains(t, string(data), c.want, "%s=%#v", c.prop, c.held)
	}
}

// Without the indicator the document would say 6, and the load would hold an integer the snapshot never held.
func TestMarshal_AFloatHeldUnderAnIntegerReadsBackAsHeld(t *testing.T) {
	t.Parallel()
	s, snap := heldSnapshot(t, map[string]any{"n": float64(6)})
	data, err := snapshot.Marshal(t.Context(), snap)
	require.NoError(t, err)
	loaded, err := snapshot.Unmarshal(t.Context(), data, s)
	require.NoError(t, err)
	got, ok := loaded.InstanceByKey(mustTypeID(t, s, "T"), graph.FormatKey("a"))
	require.True(t, ok)
	n, _ := got.Property("n")
	assert.Equal(t, float64(6), n.Any())

	_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (graph.Snapshot, error) {
		return snapshot.Unmarshal(t.Context(), data, s, snapshot.WithRevalidation(diag.Error), snapshot.WithWarnings(warn))
	})
	assert.True(t, res.HasCode(diag.E_TYPE_MISMATCH), "revalidation drew %s", res)
}

func TestMarshal_ANumberNoFloatHoldsReadsBackAsTheLiteral(t *testing.T) {
	t.Parallel()
	s, snap := heldSnapshot(t, map[string]any{"n": json.Number("1e400")})
	data, err := snapshot.Marshal(t.Context(), snap)
	require.NoError(t, err)
	back, err := snapshot.Unmarshal(t.Context(), data, s)
	require.NoError(t, err)
	inst, ok := back.InstanceByKey(mustTypeID(t, s, "T"), graph.FormatKey("a"))
	require.True(t, ok)
	n, _ := inst.Property("n")
	assert.Equal(t, json.Number("1e400"), n.Any())
}

// The validator reads the literal -0, and a document spells -0.0.
func TestMarshal_ANegativeZeroKeepsItsSignAtAFloat(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadString(t.Context(), "schema \"nz\"\n\ntype Holder {\n\tid String primary\n\tf Float\n\tv Vector[2]\n}\n", "nz.yammm")
	require.NoError(t, err)
	holderT := mustTypeID(t, s, "Holder")
	valid := schematest.Valid(t, s, "Holder", map[string]any{"id": "h1", "f": json.Number("-0"), "v": []any{json.Number("-0"), json.Number("1")}})
	stored, _ := valid.Property("f")
	require.True(t, negativeZero(stored.Any()), "the validator stores -0 at a Float as %#v", stored.Any())
	negZero := math.Copysign(0, -1)
	for name, snap := range map[string]graph.Snapshot{
		"validated": buildSnapshot(t, s, valid),
		"loaded": snappartstest.Loaded(t, s, snapparts.Parts{Instances: []snapparts.Instance{{
			TypeID: holderT, PrimaryKey: wrapKey("h1"), Properties: wrapProps(map[string]any{"id": "h1", "f": negZero, "v": []any{negZero, float64(1)}}),
		}}}),
	} {
		data, err := snapshot.Marshal(t.Context(), snap)
		require.NoError(t, err, name)
		back, err := snapshot.Unmarshal(t.Context(), data, s)
		require.NoError(t, err, name)
		inst, ok := back.InstanceByKey(holderT, `["h1"]`)
		require.True(t, ok, name)
		f, _ := inst.Property("f")
		assert.True(t, negativeZero(f.Any()), "%s: f read back as %#v from %s", name, f.Any(), data)
		v, _ := inst.Property("v")
		elems, ok := v.AsSlice()
		require.True(t, ok, "%s: v read back as %#v", name, v.Any())
		require.Equal(t, 2, elems.Len(), name)
		assert.True(t, negativeZero(elems.At(0).Any()), "%s: v read back as %#v from %s", name, v.Any(), data)
	}
}

func negativeZero(v any) bool {
	f, ok := v.(float64)
	return ok && f == 0 && math.Signbit(f)
}

func TestMarshal_AStringReadsBackAsTheBytesHeld(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadString(t.Context(), `schema "utf8wire"

type Target {
	key String primary
}

type Holder {
	id String primary
	text String
	tags List<String>
	--> LINK (_:many) Target {
		label String
	}
}
`, "utf8wire.yammm")
	require.NoError(t, err)
	for _, text := range []string{"a\uFFFDb", "\u00e9\u2713", "\U0001F600"} {
		holder := schematest.Valid(t, s, "Holder", map[string]any{
			"id": "h1", "text": text, "tags": []any{"ok", text},
			"link": []any{map[string]any{"_target_key": "t1", "label": text}},
		})
		snap := buildSnapshot(t, s, schematest.Valid(t, s, "Target", map[string]any{"key": "t1"}), holder)
		data, err := snapshot.Marshal(t.Context(), snap)
		require.NoError(t, err, "%q", text)
		loaded, err := snapshot.Unmarshal(t.Context(), data, s)
		require.NoError(t, err, "%q", text)
		inst, ok := loaded.InstanceByKey(mustTypeID(t, s, "Holder"), `["h1"]`)
		require.True(t, ok, "%q", text)
		got, _ := inst.Property("text")
		assert.Equal(t, text, got.Any())
		tags, _ := inst.Property("tags")
		assert.Equal(t, []any{"ok", text}, tags.Clone())
		edges := slices.Collect(loaded.EdgesFrom(inst))
		require.Len(t, edges, 1, "%q", text)
		label, _ := edges[0].Properties().Get("label")
		assert.Equal(t, text, label.Any())
	}
}

// temporalTestSchema puts a canonicalizing kind in every wire position the rule reaches.
const temporalTestSchema = `schema "temporaltest"

type EventTime = Timestamp

type Station {
	id String primary
}

part type Reading {
	name String primary
	taken_at Timestamp
}

type Sensor {
	id String primary
	created_at Timestamp
	logged_at Timestamp
	aliased EventTime
	run_id UUID
	installed Date
	samples List<Timestamp>
	--> FEED (_) Station {
		seen_at Timestamp
	}
	*-> READINGS (many) Reading
}
`

func loadTemporalSchema(t *testing.T) schema.Schema {
	t.Helper()
	s, err := schema.LoadString(t.Context(), temporalTestSchema, "temporaltest.yammm")
	require.NoError(t, err)
	return s
}

// The one spelling every position reaches, whichever form the caller submitted.
const (
	canonicalCreated   = "2026-08-19T12:00:00.5Z"
	canonicalLogged    = "2026-08-19T12:00:00+02:00"
	canonicalRunID     = "0a35ef0f-9d40-4b6b-a0a1-0d1a5a0e1f2b"
	canonicalInstalled = "2026-08-19"
)

func temporalProps(id string, native bool) map[string]any {
	if native {
		return map[string]any{
			"id":         id,
			"created_at": time.Date(2026, 8, 19, 12, 0, 0, 500000000, time.UTC),
			"logged_at":  time.Date(2026, 8, 19, 12, 0, 0, 0, time.FixedZone("", 2*60*60)),
			"aliased":    time.Date(2026, 8, 19, 12, 0, 0, 500000000, time.UTC),
			"run_id":     uuid.MustParse(canonicalRunID),
			"installed":  time.Date(2026, 8, 19, 6, 0, 0, 0, time.UTC),
			"samples": []any{
				time.Date(2026, 8, 19, 12, 0, 0, 500000000, time.UTC),
				"2026-08-19T13:00:00+00:00",
			},
		}
	}
	return map[string]any{
		"id":         id,
		"created_at": "2026-08-19T12:00:00.500Z",
		"logged_at":  canonicalLogged,
		"aliased":    "2026-08-19T12:00:00.500Z",
		"run_id":     strings.ToUpper(canonicalRunID),
		"installed":  canonicalInstalled,
		"samples":    []any{"2026-08-19T12:00:00.500Z", "2026-08-19T13:00:00+00:00"},
	}
}

func buildTemporalSnapshot(t *testing.T, s schema.Schema, native bool) graph.Snapshot {
	t.Helper()
	seenAt := any("2026-08-19T14:00:00+00:00")
	if native {
		seenAt = time.Date(2026, 8, 19, 14, 0, 0, 0, time.UTC)
	}
	raw := instance.RawInstance{Properties: temporalProps("s1", native)}
	raw.Properties["feed"] = map[string]any{"_target_id": "st1", "seen_at": seenAt}
	raw.Properties["readings"] = []any{map[string]any{"name": "r1", "taken_at": seenAt}}
	sensor, err := instance.NewValidator(s).ValidateOne(t.Context(), "Sensor", raw)
	require.NoError(t, err)
	return buildSnapshot(t, s, schematest.Valid(t, s, "Station", map[string]any{"id": "st1"}), sensor)
}

// Both representations of the three kinds marshal to one byte sequence.
func TestMarshal_TemporalKindsReachOneFixpoint(t *testing.T) {
	t.Parallel()
	s := loadTemporalSchema(t)
	doc := marshalFixpoint(t, buildTemporalSnapshot(t, s, true))
	fromStrings, err := snapshot.Marshal(t.Context(), buildTemporalSnapshot(t, s, false))
	require.NoError(t, err)
	assert.Equal(t, doc, string(fromStrings), "the two representations of one document marshal differently")
	for _, want := range []string{
		`"created_at":"` + canonicalCreated + `"`,
		`"logged_at":"` + canonicalLogged + `"`,
		`"aliased":"` + canonicalCreated + `"`,
		`"run_id":"` + canonicalRunID + `"`,
		`"installed":"` + canonicalInstalled + `"`,
		`"samples":["` + canonicalCreated + `","2026-08-19T13:00:00Z"]`,
		`"seen_at":"2026-08-19T14:00:00Z"`,
		`"taken_at":"2026-08-19T14:00:00Z"`,
	} {
		assert.Contains(t, doc, want)
	}
}

func loadedSensor(t *testing.T, s schema.Schema, props map[string]any) graph.Snapshot {
	t.Helper()
	return snappartstest.Loaded(t, s, snapparts.Parts{Instances: []snapparts.Instance{{
		TypeID: mustTypeID(t, s, "Sensor"), PrimaryKey: immutable.WrapKey([]any{"s1"}),
		Properties: immutable.WrapProperties(props),
	}}})
}

// A stored document can hold text its kind cannot render, so an error there would make it unwritable.
func TestMarshal_HealsOrPassesThroughALoadedValue(t *testing.T) {
	t.Parallel()
	s := loadTemporalSchema(t)
	for name, c := range map[string]struct {
		props map[string]any
		want  []string
	}{
		"text each kind renders": {
			map[string]any{
				"created_at": "2026-08-19T12:00:00.500+00:00",
				"logged_at":  canonicalLogged,
				"run_id":     strings.ToUpper(canonicalRunID),
				"installed":  canonicalInstalled,
				"samples":    []any{"2026-08-19T12:00:00.500+00:00"},
			},
			[]string{
				`"created_at":"` + canonicalCreated + `"`,
				`"logged_at":"` + canonicalLogged + `"`,
				`"run_id":"` + canonicalRunID + `"`,
				`"installed":"` + canonicalInstalled + `"`,
				`"samples":["` + canonicalCreated + `"]`,
			},
		},
		"text no kind renders": {
			map[string]any{"created_at": "2026-08-19T12:00:00.500+00:00", "logged_at": "2026-08-19 12:00:00", "run_id": "not-a-uuid"},
			[]string{`"created_at":"` + canonicalCreated + `"`, `"logged_at":"2026-08-19 12:00:00"`, `"run_id":"not-a-uuid"`},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c.props["id"] = "s1"
			doc := marshalFixpoint(t, loadedSensor(t, s, c.props))
			for _, want := range c.want {
				assert.Contains(t, doc, want)
			}
		})
	}
}

// A change to a stored form is a move of every persisted key.
func TestMarshal_TemporalGoldenBytes(t *testing.T) {
	t.Parallel()
	s := loadTemporalSchema(t)
	data, err := snapshot.Marshal(t.Context(), buildTemporalSnapshot(t, s, true), snapshot.WithIndent("\t"))
	require.NoError(t, err)
	yammmtest.Golden(t, "marshal_temporal_representative.ys", data)
}
