package snapshot_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/snapshot"
)

const danglingKeySchema = `schema "dk"

type U {
	id String[2, 2] primary
}

type V {
	id String[2, 2] primary
	day Date primary
}

type W {
	day Date primary
}

type X {
	code String[3, 3] primary
}

type S {
	id UUID primary
	--> TO_U (_:many) U
}

type Y {
	at Timestamp primary
}

part type Line {
	n Integer[0, 5]
}

type T {
	id String primary
	age Integer[0, 150]
	score Integer
	*-> LINES (_:many) Line
	--> TO_U (_:many) U {
		w Integer[0, 5]
	}
	--> TO_V (_:many) V
	--> TO_W (_:many) W
	--> TO_X (_:many) X
	--> TO_S (_:many) S
	--> TO_Y (_:many) Y
	! "score low" score < 10
}
`

const sourceUUID = "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11"

// danglingKeyDoc marshals a root t1 with a resolved edge under each association, a composed Line and a
// target_missing record under TO_U naming u9. A second root S, keyed by sourceUUID, holds one edge to u2.
func danglingKeyDoc(t *testing.T) (schema.Schema, []byte) {
	t.Helper()
	ctx := t.Context()
	s, err := schema.LoadString(ctx, danglingKeySchema, "dk.yammm")
	if err != nil {
		t.Fatalf("load schema: %s", err)
	}
	v := instance.NewValidator(s)
	g := graph.New(s)
	for _, raw := range []struct {
		typ   string
		props map[string]any
	}{
		{"U", map[string]any{"id": "u1"}},
		{"U", map[string]any{"id": "u2"}},
		{"S", map[string]any{"id": sourceUUID, "to_u": []any{map[string]any{"_target_id": "u2"}}}},
		{"V", map[string]any{"id": "v1", "day": "2024-01-02"}},
		{"W", map[string]any{"day": "2024-01-02"}},
		{"X", map[string]any{"code": "abc"}},
		{"Y", map[string]any{"at": "2024-01-02T00:00:00Z"}},
		{"T", map[string]any{
			"id": "t1", "age": int64(30), "score": int64(1),
			"lines": []any{map[string]any{"n": int64(1)}},
			"to_u":  []any{map[string]any{"_target_id": "u1", "w": int64(1)}, map[string]any{"_target_id": "u9"}},
			"to_v":  []any{map[string]any{"_target_id": "v1", "_target_day": "2024-01-02"}},
			"to_w":  []any{map[string]any{"_target_day": "2024-01-02"}},
			"to_x":  []any{map[string]any{"_target_code": "abc"}},
			"to_s":  []any{map[string]any{"_target_id": sourceUUID}},
			"to_y":  []any{map[string]any{"_target_at": "2024-01-02T00:00:00Z"}},
		}},
	} {
		vi, err := v.ValidateOne(ctx, raw.typ, instance.RawInstance{Properties: raw.props})
		if err != nil {
			t.Fatalf("validate %s: %s", raw.typ, err)
		}
		if err := g.Add(ctx, vi); err != nil {
			t.Fatalf("add %s: %s", raw.typ, err)
		}
	}
	doc, readErr := snapshot.Marshal(ctx, g.Snapshot())
	if readErr != nil {
		t.Fatalf("marshal: %s", readErr)
	}
	return s, doc
}

func readIssues(res diag.Result) []string {
	var got []string
	for issue := range res.Issues() {
		got = append(got, issue.Code().String()+": "+issue.Message())
	}
	return got
}

// A key component that is not the text its kind stores is malformed wherever the key points. Otherwise the
// edge's key is judged at its address, so revalidation judges no component of it, and a target_missing
// record's key is judged unless a refused unit stands at its target.
func TestRead_AnEdgeThatNamesNoRootDrawsOneIssueForItsKey(t *testing.T) {
	t.Parallel()
	s, doc := danglingKeyDoc(t)
	const (
		edgeU  = `"target_key":["u1"]`
		edgeV  = `"target_key":["v1","2024-01-02"]`
		edgeW  = `"target_key":["2024-01-02"]`
		edgeX  = `"target_key":["abc"]`
		edgeS  = `"target_key":["` + sourceUUID + `"]`
		edgeY  = `"target_key":["2024-01-02T00:00:00Z"]`
		lostU9 = `"target_key":["u9"]`
	)
	dangling := func(phrase string) []string {
		return []string{diag.E_SNAPSHOT_DANGLING_REFERENCE.String() + ": edge target " + phrase}
	}
	malformed := func(messages ...string) []string {
		var got []string
		for _, m := range messages {
			got = append(got, diag.E_SNAPSHOT_MALFORMED.String()+": "+m)
		}
		return got
	}
	const (
		numberAtU = `edge 0 of dk#T[["t1"]] under "TO_U" carries target key [5], which holds component 0 as a JSON number; its key property "id" stores text`
		rootAt5   = `instance of dk#U stores key ["u1"], which component 0 disagrees with property "id", which holds [5]`
	)
	for _, c := range []struct {
		name  string
		edits [][2]string
		plain []string
		// reval is what a read under revalidation at Error adds to plain.
		reval []string
	}{
		{name: "untouched"},
		{
			name:  "a key that resolves to no root",
			edits: [][2]string{{edgeU, strings.Replace(edgeU, `"u1"`, `"u7"`, 1)}},
			plain: dangling(`dk#U[["u7"]]`),
		},
		{
			name:  "a number at a String key",
			edits: [][2]string{{edgeU, strings.Replace(edgeU, `"u1"`, `5`, 1)}},
			plain: malformed(numberAtU),
		},
		{
			name:  "a null at a String key",
			edits: [][2]string{{edgeU, strings.Replace(edgeU, `"u1"`, `null`, 1)}},
			plain: malformed(`edge 0 of dk#T[["t1"]] under "TO_U" carries target key [null], which holds component 0 as a JSON null; its key property "id" stores text`),
		},
		{
			name:  "a bool at a String key",
			edits: [][2]string{{edgeU, strings.Replace(edgeU, `"u1"`, `true`, 1)}},
			plain: malformed(`edge 0 of dk#T[["t1"]] under "TO_U" carries target key [true], which holds component 0 as a JSON boolean; its key property "id" stores text`),
		},
		{
			name:  "a number at a record's String key",
			edits: [][2]string{{lostU9, `"target_key":[5]`}},
			plain: malformed(`unresolved record 0 of dk#T[["t1"]] under "TO_U" carries target key [5], which holds component 0 as a JSON number; its key property "id" stores text`),
		},
		{
			name: "a number at a String key beside an invariant break",
			edits: [][2]string{
				{edgeU, strings.Replace(edgeU, `"u1"`, `5`, 1)},
				{`"score":1`, `"score":50`},
			},
			plain: malformed(numberAtU),
		},
		{
			name: "a number at a String key at the address a refused root states",
			edits: [][2]string{
				{edgeU, strings.Replace(edgeU, `"u1"`, `5`, 1)},
				{`"properties":{"id":"u1"}`, `"properties":{"id":5}`},
			},
			plain: malformed(numberAtU, rootAt5),
		},
		{
			name:  "a number at a record's String key beside an invariant break",
			edits: [][2]string{{lostU9, `"target_key":[5]`}, {`"score":1`, `"score":50`}},
			plain: malformed(`unresolved record 0 of dk#T[["t1"]] under "TO_U" carries target key [5], which holds component 0 as a JSON number; its key property "id" stores text`),
		},
		{
			name:  "a UUID key in upper case on an edge that names no types-table row",
			edits: [][2]string{{`"target_type":1,` + edgeS, `"target_type":null,"target_key":["` + strings.ToUpper(sourceUUID) + `"]`}},
			plain: malformed(
				`edge 0 of dk#T[["t1"]] under "TO_S" carries target key ["A0EEBC99-9C0B-4EF8-BB6D-6BB9BD… (40 bytes), which spells component 0 in a form its UUID key property "id" does not store`,
				`edge 0 under dk#T.TO_S carries no types-table row`),
		},
		{
			name:  "a number at the Date component of a composite key",
			edits: [][2]string{{edgeV, `"target_key":["v1",5]`}},
			plain: malformed(`edge 0 of dk#T[["t1"]] under "TO_V" carries target key ["v1",5], which holds component 1 as a JSON number; its key property "day" stores text`),
		},
		{
			name:  "a String key outside its length bounds",
			edits: [][2]string{{edgeX, `"target_key":["abcd"]`}},
			plain: dangling(`dk#X[["abcd"]]`),
		},
		{
			name:  "a Date key no calendar holds",
			edits: [][2]string{{edgeW, strings.Replace(edgeW, `"2024-01-02"`, `"2024-13-45"`, 1)}},
			plain: dangling(`dk#W[["2024-13-45"]]`),
		},
		{
			name:  "a composite key with one component its property refuses",
			edits: [][2]string{{edgeV, `"target_key":["v1","2024-13-45"]`}},
			plain: dangling(`dk#V[["v1","2024-13-45"]]`),
		},
		{
			name:  "a composite key with every component its property refuses",
			edits: [][2]string{{edgeV, `"target_key":["v10","2024-02-30"]`}},
			plain: dangling(`dk#V[["v10","2024-02-30"]]`),
		},
		{
			name: "a refused key beside a property its constraint refuses",
			edits: [][2]string{
				{edgeU, strings.Replace(edgeU, `"u1"`, `"u10"`, 1)},
				{`"age":30`, `"age":200`},
			},
			plain: dangling(`dk#U[["u10"]]`),
			reval: []string{diag.E_CONSTRAINT_FAIL.String() + `: revalidation of dk#T[["t1"]]: property "age"`},
		},
		{
			name: "a key that resolves to no root beside a composed child its constraint refuses",
			edits: [][2]string{
				{edgeU, strings.Replace(edgeU, `"u1"`, `"u7"`, 1)},
				{`"n":1`, `"n":9`},
			},
			plain: dangling(`dk#U[["u7"]]`),
			reval: []string{diag.E_CONSTRAINT_FAIL.String() + `: revalidation of dk#T[["t1"]]: `},
		},
		{
			name: "a refused key beside a composed child its constraint refuses",
			edits: [][2]string{
				{edgeU, strings.Replace(edgeU, `"u1"`, `"u10"`, 1)},
				{`"n":1`, `"n":9`},
			},
			plain: dangling(`dk#U[["u10"]]`),
			reval: []string{diag.E_CONSTRAINT_FAIL.String() + `: revalidation of dk#T[["t1"]]: `},
		},
		{
			name: "a refused key beside an invariant break",
			edits: [][2]string{
				{edgeU, strings.Replace(edgeU, `"u1"`, `"u10"`, 1)},
				{`"score":1`, `"score":50`},
			},
			plain: dangling(`dk#U[["u10"]]`),
			reval: []string{diag.E_INVARIANT_FAIL.String() + `: revalidation of dk#T[["t1"]]: `},
		},
		{
			name: "a refused key beside an edge property out of its bounds on the same edge",
			edits: [][2]string{
				{edgeU, strings.Replace(edgeU, `"u1"`, `"u10"`, 1)},
				{`"properties":{"w":1}`, `"properties":{"w":9}`},
			},
			plain: dangling(`dk#U[["u10"]]`),
			reval: []string{diag.E_CONSTRAINT_FAIL.String() + `: revalidation of dk#T[["t1"]]: edge property "w"`},
		},
		{
			name:  "a UUID key no UUID reads",
			edits: [][2]string{{edgeS, `"target_key":["zzz"]`}},
			plain: dangling(`dk#S[["zzz"]]`),
		},
		{
			name:  "a Timestamp key no Timestamp reads",
			edits: [][2]string{{edgeY, `"target_key":["2024-01-02 00:00"]`}},
			plain: dangling(`dk#Y[["2024-01-02 00:00"]]`),
		},
		{
			name:  "a Timestamp key naming the root's instant at another offset",
			edits: [][2]string{{edgeY, `"target_key":["2024-01-02T01:00:00+01:00"]`}},
			plain: dangling(`dk#Y[["2024-01-02T01:00:00+01:00"]]`),
		},
		{
			name:  "a refused key on the second edge of a list",
			edits: [][2]string{{edgeX, edgeX + `,"properties":{}},{"target_type":6,"target_key":["abcd"]`}},
			plain: dangling(`dk#X[["abcd"]]`),
		},
		{
			name: "a refused key on an edge of a source whose UUID key is spelled in upper case",
			edits: [][2]string{
				{`"key":["` + sourceUUID + `"]`, `"key":["` + strings.ToUpper(sourceUUID) + `"]`},
				{`"id":"` + sourceUUID + `"`, `"id":"` + strings.ToUpper(sourceUUID) + `"`},
				{`"target_key":["u2"]`, `"target_key":["u10"]`},
			},
			plain: append(dangling(`dk#U[["u10"]] in dk#S[["A0EEBC99`),
				diag.E_SNAPSHOT_MALFORMED.String()+`: instance of dk#S stores key ["A0EEBC99`),
		},
		{
			name: "a refused key at the address a refused root states",
			edits: [][2]string{
				{edgeU, `"target_key":["u10"]`},
				{`"properties":{"id":"u1"}`, `"properties":{"id":"u10"}`},
			},
			plain: []string{diag.E_SNAPSHOT_MALFORMED.String() + `: instance of dk#U stores key ["u1"], which component 0 disagrees with property "id"`},
		},
		{
			name: "a refused key at the address a refused root is stored at",
			edits: [][2]string{
				{edgeU, `"target_key":["u10"]`},
				{`"key":["u1"],"properties":{"id":"u1"}`, `"key":["u10"],"properties":{}`},
			},
			plain: []string{diag.E_SNAPSHOT_MALFORMED.String() + `: instance of dk#U stores key ["u10"], which cannot agree with key property "id": it is absent or null`},
		},
		{
			name: "a record with a refused key at the address a refused root states",
			edits: [][2]string{
				{lostU9, `"target_key":["u10"]`},
				{`"properties":{"id":"u1"}`, `"properties":{"id":"u10"}`},
			},
			plain: []string{diag.E_SNAPSHOT_MALFORMED.String() + `: instance of dk#U stores key ["u1"], which component 0 disagrees with property "id"`},
		},
		{
			name: "an edge and a record with a refused key at the address a refused root is stored at",
			edits: [][2]string{
				{edgeU, `"target_key":["u10"]`},
				{lostU9, `"target_key":["u10"]`},
				{`"key":["u1"],"properties":{"id":"u1"}`, `"key":["u10"],"properties":{}`},
			},
			plain: []string{diag.E_SNAPSHOT_MALFORMED.String() + `: instance of dk#U stores key ["u10"], which cannot agree with key property "id": it is absent or null`},
		},
		{
			name: "a refused key on a dangling edge beside a record holding the same key",
			edits: [][2]string{
				{edgeU, strings.Replace(edgeU, `"u1"`, `"u10"`, 1)},
				{lostU9, `"target_key":["u10"]`},
			},
			plain: dangling(`dk#U[["u10"]]`),
			reval: []string{diag.E_CONSTRAINT_FAIL.String() + `: revalidation of dk#T[["t1"]]: FK field "_target_id": string length 3 exceeds maximum 2`},
		},
		{
			name:  "a record whose key its property refuses",
			edits: [][2]string{{lostU9, `"target_key":["u10"]`}},
			reval: []string{diag.E_CONSTRAINT_FAIL.String() + `: revalidation of dk#T[["t1"]]: FK field "_target_id": string length 3 exceeds maximum 2`},
		},
		{
			name:  "a key of another arity",
			edits: [][2]string{{edgeU, strings.Replace(edgeU, `["u1"]`, `["u1","x"]`, 1)}},
			plain: []string{diag.E_SNAPSHOT_MALFORMED.String() + `: edge 0 of dk#T[["t1"]] under "TO_U" carries a 2-part target key`},
		},
		{
			name:  "a list at a key component",
			edits: [][2]string{{edgeU, strings.Replace(edgeU, `["u1"]`, `[["u1"]]`, 1)}},
			plain: []string{diag.E_SNAPSHOT_MALFORMED.String() + `: edge 0 of ["t1"] under "TO_U" carries target key [["u1"]], whose component 0 is not a scalar`},
		},
	} {
		data := doc
		for _, e := range c.edits {
			if bytes.Count(data, []byte(e[0])) != 1 {
				t.Fatalf("%s: the document does not hold %q once:\n%s", c.name, e[0], doc)
			}
			data = bytes.Replace(data, []byte(e[0]), []byte(e[1]), 1)
		}
		for _, mode := range []struct {
			name string
			opts []snapshot.Option
			want []string
		}{
			{"plain", nil, c.plain},
			{"revalidate", []snapshot.Option{snapshot.WithRevalidation(diag.Error)}, append(append([]string(nil), c.plain...), c.reval...)},
		} {
			opts := append([]snapshot.Option{snapshot.WithIntegrityCheck(false)}, mode.opts...)
			t.Run(c.name+"/Load/"+mode.name, func(t *testing.T) {
				t.Parallel()
				_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (graph.Snapshot, error) {
					return snapshot.Unmarshal(t.Context(), data, s, append([]snapshot.Option{snapshot.WithWarnings(warn)}, opts...)...)
				})
				matchIssues(t, readIssues(res), mode.want)
			})
			t.Run(c.name+"/Verify/"+mode.name, func(t *testing.T) {
				t.Parallel()
				matchIssues(t, readIssues(diagtest.CaptureErr(t, func(warn func(diag.Issue)) error {
					return snapshot.Verify(t.Context(), data, s, append([]snapshot.Option{snapshot.WithWarnings(warn)}, opts...)...)
				})), mode.want)
			})
		}
	}
}

// matchIssues fails t unless got holds one issue per prefix in want, in order.
func matchIssues(t *testing.T, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("issues = %q; want %d holding %q", got, len(want), want)
	}
	for i, w := range want {
		if !strings.HasPrefix(got[i], w) {
			t.Fatalf("issues = %q; want issue %d to start %q", got, i, w)
		}
	}
}

// The read repeats, since the order the relations are visited in is not fixed.
func TestRead_EachRelationsDanglingEdgesAreJudged(t *testing.T) {
	t.Parallel()
	s, doc := danglingKeyDoc(t)
	data := bytes.Replace(doc, []byte(`"target_key":["u1"]`), []byte(`"target_key":["u7"]`), 1)
	data = bytes.Replace(data, []byte(`"target_key":["abc"]`), []byte(`"target_key":["abcd"]`), 1)
	want := []string{
		diag.E_SNAPSHOT_DANGLING_REFERENCE.String() + `: edge target dk#U[["u7"]]`,
		diag.E_SNAPSHOT_DANGLING_REFERENCE.String() + `: edge target dk#X[["abcd"]]`,
	}
	for range 20 {
		_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (graph.Snapshot, error) {
			return snapshot.Unmarshal(t.Context(), data, s, snapshot.WithIntegrityCheck(false), snapshot.WithRevalidation(diag.Error), snapshot.WithWarnings(warn))
		})
		matchIssues(t, readIssues(res), want)
	}
}
