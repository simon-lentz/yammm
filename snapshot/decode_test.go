package snapshot_test

import (
	"bytes"
	"maps"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/instance/path"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/snapshot"
)

const placedSchema = `schema "placed"

type Team {
	id String primary
}

type Person {
	id String primary
	age Integer[0, 150]
	--> FANS (_:many) Team { w Integer }
	! "few_fans" FANS -> Len <= 3
}
`

// placedRow is the provenance of the row at index i of people.json.
func placedRow(i int) instance.Provenance {
	at := location.Position{Line: i + 1, Column: 1, Offset: i}
	return instance.NewProvenance("people.json", path.Root.Key("Person").Index(i), location.Span{Start: at, End: at})
}

func placedRoot(t *testing.T, s schema.Schema, i int, props map[string]any) instance.ValidInstance {
	t.Helper()
	vi, err := instance.NewValidator(s).ValidateOne(t.Context(), "Person", instance.RawInstance{Properties: props, Provenance: placedRow(i)})
	if err != nil {
		t.Fatal(err)
	}
	return vi
}

func fan(id string, w int64) map[string]any { return map[string]any{"_target_id": id, "w": w} }

// placedGraph holds teams a to d and a Person p at row 0 with fans a and b.
func placedGraph(t *testing.T) (schema.Schema, *graph.Graph) {
	t.Helper()
	ctx := t.Context()
	s, err := schema.LoadString(ctx, placedSchema, "placed.yammm")
	if err != nil {
		t.Fatal(err)
	}
	g := graph.New(s)
	v := instance.NewValidator(s)
	for _, id := range []string{"a", "b", "c", "d"} {
		vi, err := v.ValidateOne(ctx, "Team", instance.RawInstance{Properties: map[string]any{"id": id}})
		if err != nil {
			t.Fatal(err)
		}
		if err := g.Add(ctx, vi); err != nil {
			t.Fatal(err)
		}
	}
	p := placedRoot(t, s, 0, map[string]any{"id": "p", "age": int64(30), "fans": []any{fan("a", 1), fan("b", 2)}})
	if err := g.Add(ctx, p); err != nil {
		t.Fatal(err)
	}
	return s, g
}

// One merged root's breach, judged by graph.Graph.Check and by a revalidating read of the graph's snapshot.
func TestUnmarshal_RevalidationPlacesABreachWhereCheckDoes(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s, g := placedGraph(t)
	if _, err := g.AddOrMerge(ctx, placedRoot(t, s, 1, map[string]any{"id": "p", "fans": []any{fan("c", 3), fan("d", 4)}})); err != nil {
		t.Fatal(err)
	}
	data, err := snapshot.Marshal(ctx, g.Snapshot())
	if err != nil {
		t.Fatal(err)
	}
	breach := func(err error) diag.Issue {
		t.Helper()
		for is := range diagtest.Failures(t, err).Issues() {
			if is.Code() == diag.E_INVARIANT_FAIL {
				return is
			}
		}
		t.Fatalf("%v holds no E_INVARIANT_FAIL", err)
		return diag.Issue{}
	}
	checked := breach(g.Check(ctx))
	_, readErr := snapshot.Unmarshal(ctx, data, s, snapshot.WithRevalidation(diag.Error))
	read := breach(readErr)
	if checked.SourceName() != "people.json" || checked.Path() != "$.Person[0]" {
		t.Fatalf("Check places the breach at %q %q, want people.json $.Person[0]", checked.SourceName(), checked.Path())
	}
	if read.SourceName() != checked.SourceName() || read.Path() != checked.Path() {
		t.Errorf("Unmarshal places the breach at %q %q, Check at %q %q", read.SourceName(), read.Path(), checked.SourceName(), checked.Path())
	}
}

// The fans a to c become three listings of zz, which no root holds. The second also holds a w the type
// refuses, so the third is the repeat, which leaves the second judgement.
func TestRead_RevalidationPlacesEachFindingUnderTheRootsProvenance(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s, g := placedGraph(t)
	if _, err := g.AddOrMerge(ctx, placedRoot(t, s, 0, map[string]any{"id": "p", "fans": []any{fan("c", 3)}})); err != nil {
		t.Fatal(err)
	}
	doc, err := snapshot.Marshal(ctx, g.Snapshot())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(doc, []byte(`"provenance":{"source_name":"people.json","path":"$.Person[0]"}`)) {
		t.Fatalf("the document stores no provenance for p: %s", doc)
	}
	for _, c := range []struct {
		name  string
		edits [][2]string
		want  map[string]diag.Code
	}{
		{
			name:  "a property",
			edits: [][2]string{{`"age":30`, `"age":200`}},
			want:  map[string]diag.Code{"$.Person[0].age": diag.E_CONSTRAINT_FAIL},
		},
		{
			name: "an edge property beside a repeat",
			edits: [][2]string{
				{`"target_key":["a"],"properties":{"w":1}`, `"target_key":["zz"],"properties":{"w":1}`},
				{`"target_key":["b"],"properties":{"w":2}`, `"target_key":["zz"],"properties":{"w":"x"}`},
				{`"target_key":["c"],"properties":{"w":3}`, `"target_key":["zz"],"properties":{"w":3}`},
			},
			want: map[string]diag.Code{"$.Person[0].fans[1].w": diag.E_TYPE_MISMATCH},
		},
	} {
		data := edited(t, doc, c.edits...)
		check := func(t *testing.T, res diag.Result) {
			t.Helper()
			got := make(map[string]diag.Code)
			for is := range res.Issues() {
				if is.Code() == diag.E_SNAPSHOT_DANGLING_REFERENCE {
					continue
				}
				if is.SourceName() != "people.json" {
					t.Errorf("%s stands in %q, want people.json: %s", is.Code(), is.SourceName(), is.Message())
				}
				got[is.Path()] = is.Code()
			}
			if !maps.Equal(got, c.want) {
				t.Errorf("findings by path = %v, want %v", got, c.want)
			}
		}
		opts := []snapshot.Option{snapshot.WithIntegrityCheck(false), snapshot.WithRevalidation(diag.Warning)}
		t.Run(c.name+"/Unmarshal", func(t *testing.T) {
			t.Parallel()
			_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (graph.Snapshot, error) {
				return snapshot.Unmarshal(t.Context(), data, s, append(opts, snapshot.WithWarnings(warn))...)
			})
			check(t, res)
		})
		t.Run(c.name+"/Verify", func(t *testing.T) {
			t.Parallel()
			check(t, diagtest.CaptureErr(t, func(warn func(diag.Issue)) error {
				return snapshot.Verify(t.Context(), data, s, append(opts, snapshot.WithWarnings(warn))...)
			}))
		})
	}
}
