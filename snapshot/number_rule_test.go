package snapshot_test

import (
	"encoding/json"
	"math"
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

const numberRuleSchema = `schema "numbers"

type Ratio = Float

type Gauge {
	id String primary
	count Integer
	level Float
	ratio Ratio
	levels List<Float>
	counts List<Integer>
	points Vector[2]
	--> LINK (_:many) Gauge {
		weight Float
	}
}
`

func loadNumberRuleSchema(t *testing.T) (schema.Schema, schema.TypeID) {
	t.Helper()
	s, err := schema.LoadString(t.Context(), numberRuleSchema, "numbers.yammm")
	if err != nil {
		t.Fatalf("schema: %s", err)
	}
	return s, mustTypeID(t, s, "Gauge")
}

// numberRuleDoc writes a Gauge g1 whose property name is spelled, with an edge to g2 whose weight is spelled
// likewise.
func numberRuleDoc(t *testing.T, s schema.Schema, gauge schema.TypeID, name string, spelled any) []byte {
	t.Helper()
	weight := json.Number("1.5")
	if name == "weight" {
		weight = spelled.(json.Number)
	}
	props := map[string]any{"id": "g1"}
	if name != "weight" {
		props[name] = spelled
	}
	return snappartstest.Document(t, s, snapparts.Parts{
		Types: []schema.TypeID{gauge},
		Instances: []snapparts.Instance{
			{TypeID: gauge, PrimaryKey: immutable.WrapKey([]any{"g1"}), Properties: immutable.WrapProperties(props)},
			{TypeID: gauge, PrimaryKey: immutable.WrapKey([]any{"g2"}), Properties: immutable.WrapProperties(map[string]any{"id": "g2"})},
		},
		Edges: []snapparts.Edge{{
			Relation: "LINK", SourceType: gauge, SourceKey: immutable.WrapKey([]any{"g1"}), TargetKey: immutable.WrapKey([]any{"g2"}),
			Properties: immutable.WrapProperties(map[string]any{"weight": weight}),
		}},
	})
}

// sameNumber compares a float64 by its bits, so a negative zero is not zero.
func sameNumber(got, want any) bool {
	g, gf := got.(float64)
	w, wf := want.(float64)
	if gf || wf {
		return gf && wf && math.Float64bits(g) == math.Float64bits(w)
	}
	if gl, ok := got.([]any); ok {
		wl, ok := want.([]any)
		if !ok || len(gl) != len(wl) {
			return false
		}
		for i := range gl {
			if !sameNumber(gl[i], wl[i]) {
				return false
			}
		}
		return true
	}
	return got == want
}

// A literal at a Float is its nearest float64, an integer literal past int64 at an Integer stays the literal,
// and one no finite float64 holds stays the literal anywhere.
func TestLoad_ReadsANumberAtTheKindItsPositionDeclares(t *testing.T) {
	t.Parallel()
	s, gauge := loadNumberRuleSchema(t)
	for _, c := range []struct {
		name    string
		prop    string
		spelled any
		want    any
		written string
	}{
		{"an integer at an Integer", "count", json.Number("5"), int64(5), `"count":5,`},
		{"-0 at an Integer", "count", json.Number("-0"), int64(0), `"count":0,`},
		{"an integer past int64 at an Integer", "count", json.Number("9223372036854775808"), json.Number("9223372036854775808"), `"count":9223372036854775808,`},
		{"an integer below int64 at an Integer", "count", json.Number("-9223372036854775809"), json.Number("-9223372036854775809"), `"count":-9223372036854775809,`},
		{"a whole float at an Integer", "count", json.Number("5.0"), float64(5), `"count":5.0,`},
		{"an integer at a Float", "level", json.Number("5"), float64(5), `"level":5.0}`},
		{"-0 at a Float", "level", json.Number("-0"), math.Copysign(0, -1), `"level":-0.0}`},
		{"an integer past 2^53 at a Float", "level", json.Number("9007199254740993"), float64(9007199254740992), `"level":9007199254740992.0}`},
		{"an integer past int64 at a Float", "level", json.Number("99999999999999999999"), float64(1e20), `"level":100000000000000000000.0}`},
		{"an exponent at a Float", "level", json.Number("1e2"), float64(100), `"level":100.0}`},
		{"a literal no float64 holds at a Float", "level", json.Number("1e400"), json.Number("1e400"), `"level":1e400}`},
		{"an integer at an alias of Float", "ratio", json.Number("7"), float64(7), `"ratio":7.0}`},
		{"integers in a List of Float", "levels", []any{json.Number("1"), json.Number("-0"), json.Number("2.5")}, []any{float64(1), math.Copysign(0, -1), 2.5}, `"levels":[1.0,-0.0,2.5]}`},
		{"integers in a List of Integer", "counts", []any{json.Number("1"), json.Number("18446744073709551616")}, []any{int64(1), json.Number("18446744073709551616")}, `"counts":[1,18446744073709551616],`},
		{"integers in a Vector", "points", []any{json.Number("3"), json.Number("4")}, []any{float64(3), float64(4)}, `"points":[3.0,4.0]}`},
		{"an integer at an edge property", "weight", json.Number("2"), float64(2), `"weight":2.0`},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			doc := numberRuleDoc(t, s, gauge, c.prop, c.spelled)
			snap, err := snapshot.Unmarshal(t.Context(), rehashDocument(t, doc), s)
			if err != nil {
				t.Fatalf("Load: %s", err)
			}
			g1, ok := snap.InstanceByKey(gauge, graph.FormatKey("g1"))
			if !ok {
				t.Fatal("g1 did not load")
			}
			var got any
			if c.prop == "weight" {
				for e := range snap.Edges() {
					got = e.Properties().Clone()["weight"]
				}
			} else {
				got = g1.Properties().Clone()[c.prop]
			}
			if !sameNumber(got, c.want) {
				t.Errorf("loaded %#v, want %#v", got, c.want)
			}
			data, readErr := snapshot.Marshal(t.Context(), snap)
			if readErr != nil {
				t.Fatalf("Marshal: %s", readErr)
			}
			if !strings.Contains(string(data), c.written) {
				t.Errorf("the document does not state %s:\n%s", c.written, data)
			}
			again, readErr2 := snapshot.Unmarshal(t.Context(), rehashDocument(t, data), s)
			if readErr2 != nil {
				t.Fatalf("second Load: %s", readErr2)
			}
			data2, mres2 := snapshot.Marshal(t.Context(), again)
			if mres2 != nil {
				t.Fatalf("second Marshal: %s", mres2)
			}
			if string(data2) != string(data) {
				t.Errorf("the write is not a fixpoint of the next load:\n%s\n%s", data, data2)
			}
		})
	}
}

func TestLoad_RevalidationRefusesAnIntegerPastInt64AtAnInteger(t *testing.T) {
	t.Parallel()
	s, gauge := loadNumberRuleSchema(t)
	for prop, refused := range map[string]bool{"count": true, "level": false} {
		doc := numberRuleDoc(t, s, gauge, prop, json.Number("9223372036854775808"))
		_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (graph.Snapshot, error) {
			return snapshot.Unmarshal(t.Context(), rehashDocument(t, doc), s, snapshot.WithRevalidation(diag.Error), snapshot.WithWarnings(warn))
		})
		if got := res.HasCode(diag.E_TYPE_MISMATCH); got != refused {
			t.Errorf("%s: revalidation refused = %v, want %v: %s", prop, got, refused, res)
		}
	}
}

func TestLoad_ReadsAnUnresolvedRecordsNumberAtItsRelationsKind(t *testing.T) {
	t.Parallel()
	s, gauge := loadNumberRuleSchema(t)
	doc := snappartstest.Document(t, s, snapparts.Parts{
		Types: []schema.TypeID{gauge},
		Instances: []snapparts.Instance{
			{TypeID: gauge, PrimaryKey: immutable.WrapKey([]any{"g1"}), Properties: immutable.WrapProperties(map[string]any{"id": "g1"})},
		},
		Unresolved: []snapparts.Unresolved{{
			SourceType: gauge, SourceKey: immutable.WrapKey([]any{"g1"}), Relation: "LINK",
			TargetKey: immutable.WrapKey([]any{"ghost"}), Reason: "target_missing",
			Properties: immutable.WrapProperties(map[string]any{"weight": json.Number("2")}),
		}},
	})
	snap, err := snapshot.Unmarshal(t.Context(), rehashDocument(t, doc), s)
	if err != nil {
		t.Fatalf("Load: %s", err)
	}
	for rec := range snap.Unresolved() {
		if got, _ := rec.Properties().Get("weight"); got.Any() != float64(2) {
			t.Errorf("the record's weight is %#v, want float64(2)", got.Any())
		}
	}
	data, readErr := snapshot.Marshal(t.Context(), snap)
	if readErr != nil {
		t.Fatalf("Marshal: %s", readErr)
	}
	if !strings.Contains(string(data), `"weight":2.0`) {
		t.Errorf("the record's weight is not written as a float:\n%s", data)
	}
}
