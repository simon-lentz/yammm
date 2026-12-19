package snapshot_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/schematest"
	"github.com/simon-lentz/yammm/internal/snapparts"
	"github.com/simon-lentz/yammm/internal/snappartstest"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/snapshot"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const storedKeySchema = `schema "keys"

type Company {
	id String primary
}

type Token {
	u UUID primary
}

type Event {
	at Timestamp primary
}

type Pair {
	a String primary
	b Date primary
}

type Holder {
	id String primary
	*-> PARTS (many) Part
}

part type Part {
	code String primary
	at Timestamp primary
}
`

// keyShape names one way a stored key can stand beside the key properties, and whether a key of those values
// standing so is legal.
type keyShape struct {
	name  string
	legal func(vals []any) bool
	key   func(vals []any) []any
	props func(names []string, vals []any) map[string]any
}

func propsOf(names []string, vals []any) map[string]any {
	m := make(map[string]any, len(names))
	for i, n := range names {
		m[n] = vals[i]
	}
	return m
}

const (
	lowerUUID      = "123e4567-e89b-12d3-a456-426614174000"
	upperUUID      = "123E4567-E89B-12D3-A456-426614174000"
	canonicalStamp = "2020-01-02T03:04:05Z"
	rawStamp       = "2020-01-02T03:04:05+00:00"
)

// differ returns vals with its last component replaced by another valid value of the same kind.
func differ(vals []any) []any {
	out := append([]any(nil), vals...)
	if v, ok := out[len(out)-1].(string); ok {
		switch v {
		case canonicalStamp:
			out[len(out)-1] = "2021-01-02T03:04:05Z"
		case lowerUUID:
			out[len(out)-1] = "223e4567-e89b-12d3-a456-426614174000"
		case "2020-01-02":
			out[len(out)-1] = "2021-01-02"
		default:
			out[len(out)-1] = v + "x"
		}
	}
	return out
}

// respell writes every Timestamp and UUID component in another spelling of the same value.
func respell(vals []any) []any {
	out := append([]any(nil), vals...)
	for i, v := range out {
		switch v {
		case canonicalStamp:
			out[i] = rawStamp
		case lowerUUID:
			out[i] = upperUUID
		}
	}
	return out
}

func keyShapes() []keyShape {
	same := func(vals []any) []any { return vals }
	always := func([]any) bool { return true }
	never := func([]any) bool { return false }
	return []keyShape{
		{"agree", always, same, propsOf},
		// A key holds one spelling of its value, and its property may spell it otherwise.
		{"respelled_key", func(vals []any) bool { return slices.Equal(respell(vals), vals) }, respell, propsOf},
		{"respelled_property", always, same, func(names []string, vals []any) map[string]any {
			return propsOf(names, respell(vals))
		}},
		{"key_property_absent", never, same, func(names []string, vals []any) map[string]any {
			return propsOf(names[:len(names)-1], vals)
		}},
		{"key_property_null", never, same, func(names []string, vals []any) map[string]any {
			m := propsOf(names, vals)
			m[names[len(names)-1]] = nil
			return m
		}},
		{"differs", never, differ, propsOf},
		{"short", never, func(v []any) []any { return v[:len(v)-1] }, propsOf},
		{"long", never, func(v []any) []any { return append(append([]any(nil), v...), "extra") }, propsOf},
		{"empty", never, func([]any) []any { return nil }, propsOf},
	}
}

type keyedType struct {
	name     string
	composed bool
	names    []string
	vals     []any
}

func keyedTypes() []keyedType {
	return []keyedType{
		{"Company", false, []string{"id"}, []any{"c1"}},
		{"Token", false, []string{"u"}, []any{lowerUUID}},
		{"Event", false, []string{"at"}, []any{canonicalStamp}},
		{"Pair", false, []string{"a", "b"}, []any{"p", "2020-01-02"}},
		{"Part", true, []string{"code", "at"}, []any{"k1", canonicalStamp}},
	}
}

type storedKeyCase struct {
	typ   keyedType
	shape keyShape
}

func (c storedKeyCase) key() []any            { return c.shape.key(c.typ.vals) }
func (c storedKeyCase) props() map[string]any { return c.shape.props(c.typ.names, c.typ.vals) }
func (c storedKeyCase) String() string        { return c.typ.name + "/" + c.shape.name }
func holderProps() map[string]any             { return map[string]any{"id": "h1"} }
func holderKey() immutable.Key                { return immutable.WrapKey([]any{"h1"}) }
func loadStoredKeySchema(t *testing.T) schema.Schema {
	t.Helper()
	s, err := schema.LoadString(t.Context(), storedKeySchema, "keys.yammm")
	require.NoError(t, err)
	return s
}

func (c storedKeyCase) parts(t *testing.T, s schema.Schema) snapparts.Parts {
	t.Helper()
	id := mustTypeID(t, s, c.typ.name)
	ip := snapparts.Instance{TypeID: id, PrimaryKey: immutable.WrapKey(c.key()), Properties: immutable.WrapProperties(c.props())}
	if !c.typ.composed {
		return snapparts.Parts{Types: []schema.TypeID{id}, Instances: []snapparts.Instance{ip}}
	}
	holder := mustTypeID(t, s, "Holder")
	return snapparts.Parts{Types: []schema.TypeID{holder}, Instances: []snapparts.Instance{{
		TypeID: holder, PrimaryKey: holderKey(), Properties: immutable.WrapProperties(holderProps()),
		Composed: map[string][]snapparts.Instance{"PARTS": {ip}},
	}}}
}

// add offers a legal shape to Graph.Add as a validator states it: the key properties' spelling is the input.
func (c storedKeyCase) add(t *testing.T, s schema.Schema) bool {
	t.Helper()
	props := c.props()
	var inst instance.ValidInstance
	if c.typ.composed {
		inst = schematest.Valid(t, s, "Holder", map[string]any{"id": "h1", "parts": []any{props}})
	} else {
		inst = schematest.Valid(t, s, c.typ.name, props)
	}
	return graph.New(s).Add(context.Background(), inst) == nil
}

type keyWireItem struct {
	Key        []any                    `json:"key"`
	Type       *int                     `json:"type,omitempty"`
	Properties map[string]any           `json:"properties"`
	Composed   map[string][]keyWireItem `json:"composed,omitempty"`
	Provenance any                      `json:"provenance"`
}

type keyWireGroup struct {
	Type  int           `json:"type"`
	Items []keyWireItem `json:"items"`
}

// keyWireFrame marshals a legal snapshot of every type, whose header and types table each wire case reuses.
func keyWireFrame(t *testing.T, s schema.Schema) (head, tail string, rows map[string]int) {
	t.Helper()
	var ids []schema.TypeID
	var insts []snapparts.Instance
	for _, kt := range keyedTypes() {
		c := storedKeyCase{kt, keyShapes()[0]}
		p := c.parts(t, s)
		ids = append(ids, p.Types...)
		insts = append(insts, p.Instances...)
	}
	built := snappartstest.Loaded(t, s, snapparts.Parts{Types: ids, Instances: insts})
	data, readErr := snapshot.Marshal(context.Background(), built)
	require.NoError(t, readErr)
	var doc struct {
		Types []struct{ Name string } `json:"types"`
	}
	require.NoError(t, json.Unmarshal(data, &doc))
	rows = map[string]int{}
	for i, e := range doc.Types {
		rows[e.Name] = i
	}
	text := string(data)
	a := strings.Index(text, `"instances":`)
	b := strings.Index(text, `,"diagnostics":`)
	require.True(t, a >= 0 && b > a, "frame shape changed: %s", data)
	return text[:a+len(`"instances":`)], text[b:], rows
}

func (c storedKeyCase) wire(t *testing.T, head, tail string, rows map[string]int) []byte {
	t.Helper()
	item := keyWireItem{Key: c.key(), Properties: c.props()}
	if item.Key == nil {
		item.Key = []any{}
	}
	group := keyWireGroup{Type: rows[c.typ.name], Items: []keyWireItem{item}}
	if c.typ.composed {
		row := rows["Part"]
		item.Type = &row
		group = keyWireGroup{Type: rows["Holder"], Items: []keyWireItem{{
			Key: []any{"h1"}, Properties: holderProps(), Composed: map[string][]keyWireItem{"PARTS": {item}},
		}}}
	}
	body, err := json.Marshal([]keyWireGroup{group})
	require.NoError(t, err)
	return []byte(head + string(body) + tail)
}

// It crosses each key kind, at a root and at a composed child, with every way a stored key can stand beside
// its properties. Graph.Add is offered the legal shapes alone, since a validator states no other.
func TestStoredKey_TheReadersAcceptExactlyTheLegalShapes(t *testing.T) {
	t.Parallel()
	s := loadStoredKeySchema(t)
	head, tail, rows := keyWireFrame(t, s)
	n := 0
	for _, kt := range keyedTypes() {
		for _, shape := range keyShapes() {
			c := storedKeyCase{kt, shape}
			legal := shape.legal(kt.vals)
			n++
			t.Run(c.String(), func(t *testing.T) {
				t.Parallel()
				if legal {
					assert.True(t, c.add(t, s), "Graph.Add refused a legal shape")
				}
				data := c.wire(t, head, tail, rows)
				_, err := snapshot.Unmarshal(context.Background(), data, s, snapshot.WithIntegrityCheck(false))
				assert.Equal(t, legal, err == nil, "Load: %v", err)
				readErr := snapshot.Verify(context.Background(), data, s, snapshot.WithIntegrityCheck(false))
				assert.Equal(t, legal, readErr == nil, "Verify: %v", readErr)
			})
		}
	}
	require.Equal(t, 45, n, "the cases in the class")
}

const keyKindSchema = `schema "kk"

type U {
	id String primary
}

type R {
	id UUID primary
	n String primary
}

type T {
	id String primary
	--> TO_U (_:one) U
	--> TO_R (_:one) R
}
`

// Every primary-key kind stores text, so a root's key property agreeing with the number does not excuse it. A
// reference's key is judged one component at a time, in key order.
func TestRead_AKeyComponentStoredAsNoJSONStringIsRefused(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadString(t.Context(), keyKindSchema, "kk.yammm")
	require.NoError(t, err)
	edged := readerDoc(t, s,
		map[string]any{"$type": "U", "id": "u1"},
		map[string]any{"$type": "T", "id": "t1", "to_u": map[string]any{"_target_id": "u1"}},
	)
	recorded := readerDoc(t, s,
		map[string]any{"$type": "T", "id": "t1", "to_u": map[string]any{"_target_id": "u9"}},
	)
	const uuid = "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11"
	composite := readerDoc(t, s,
		map[string]any{"$type": "R", "id": uuid, "n": "n1"},
		map[string]any{"$type": "T", "id": "t1", "to_r": map[string]any{"_target_id": uuid, "_target_n": "n1"}},
	)
	typ := diag.Detail{Key: diag.DetailKeyType, Value: "kk#T"}
	relation := diag.Detail{Key: diag.DetailKeyRelation, Value: "TO_U"}
	for _, c := range []struct {
		name, doc, from, to, message string
		details                      []diag.Detail
	}{
		{
			"a root's key and its property, a number", edged, `"key":["t1"],"properties":{"id":"t1"}`, `"key":[5],"properties":{"id":5}`,
			`instance of kk#T stores key [5], which holds component 0 as a JSON number; its key property "id" stores text`,
			[]diag.Detail{typ, {Key: diag.DetailKeyPK, Value: "[5]"}},
		},
		{
			"a root's key and its property, a boolean", edged, `"key":["t1"],"properties":{"id":"t1"}`, `"key":[true],"properties":{"id":true}`,
			`instance of kk#T stores key [true], which holds component 0 as a JSON boolean; its key property "id" stores text`,
			[]diag.Detail{typ, {Key: diag.DetailKeyPK, Value: "[true]"}},
		},
		{
			"an edge's target key, a number", edged, `"target_key":["u1"]`, `"target_key":[5]`,
			`edge 0 of kk#T[["t1"]] under "TO_U" carries target key [5], which holds component 0 as a JSON number; its key property "id" stores text`,
			[]diag.Detail{typ, relation, {Key: diag.DetailKeyTargetPK, Value: "[5]"}},
		},
		{
			"a record's target key, a number past exact float", recorded, `"target_key":["u9"]`, `"target_key":[9007199254740993]`,
			`unresolved record 0 of kk#T[["t1"]] under "TO_U" carries target key [9007199254740993], which holds component 0 as a JSON number; its key property "id" stores text`,
			[]diag.Detail{typ, relation, {Key: diag.DetailKeyTargetPK, Value: "[9007199254740993]"}},
		},
		{
			"a record's target key, a boolean", recorded, `"target_key":["u9"]`, `"target_key":[true]`,
			`unresolved record 0 of kk#T[["t1"]] under "TO_U" carries target key [true], which holds component 0 as a JSON boolean; its key property "id" stores text`,
			[]diag.Detail{typ, relation, {Key: diag.DetailKeyTargetPK, Value: "[true]"}},
		},
		{
			"a record's target key, a null", recorded, `"target_key":["u9"]`, `"target_key":[null]`,
			`unresolved record 0 of kk#T[["t1"]] under "TO_U" carries target key [null], which holds component 0 as a JSON null; its key property "id" stores text`,
			[]diag.Detail{typ, relation, {Key: diag.DetailKeyTargetPK, Value: "[null]"}},
		},
		{
			"a record's source key, a number", recorded, `"source_key":["t1"]`, `"source_key":[5]`,
			`unresolved record 0 states source key [5], which holds component 0 as a JSON number; its key property "id" stores text`,
			[]diag.Detail{typ, {Key: diag.DetailKeyPK, Value: "[5]"}},
		},
		{
			"a record's source key, a boolean", recorded, `"source_key":["t1"]`, `"source_key":[true]`,
			`unresolved record 0 states source key [true], which holds component 0 as a JSON boolean; its key property "id" stores text`,
			[]diag.Detail{typ, {Key: diag.DetailKeyPK, Value: "[true]"}},
		},
		{
			"a record's source key, a null", recorded, `"source_key":["t1"]`, `"source_key":[null]`,
			`unresolved record 0 states source key [null], which holds component 0 as a JSON null; its key property "id" stores text`,
			[]diag.Detail{typ, {Key: diag.DetailKeyPK, Value: "[null]"}},
		},
		{
			"a duplicate record's key, a number", edged, `"duplicates":[`, `"duplicates":[{"type":1,"key":[5],"instance":{"key":["u1"],"properties":{"id":"u1"},"provenance":null},"conflict":{"type":1,"key":["u1"]}}`,
			`duplicate record 0 states key [5], which holds component 0 as a JSON number; its key property "id" stores text`,
			[]diag.Detail{{Key: diag.DetailKeyType, Value: "kk#U"}, {Key: diag.DetailKeyPK, Value: "[5]"}},
		},
		{
			"a duplicate record's conflict key, a number", edged, `"duplicates":[`, `"duplicates":[{"type":1,"key":["u1"],"instance":{"key":["u1"],"properties":{"id":"u1"},"provenance":null},"conflict":{"type":1,"key":[5]}}`,
			`duplicate record 0 states conflict key [5], which holds component 0 as a JSON number; its key property "id" stores text`,
			[]diag.Detail{{Key: diag.DetailKeyType, Value: "kk#U"}, {Key: diag.DetailKeyPK, Value: "[5]"}},
		},
		{
			"a composite target key, a number after a respelled UUID", composite, `"target_key":["` + uuid + `","n1"]`, `"target_key":["` + strings.ToUpper(uuid) + `",5]`,
			`edge 0 of kk#T[["t1"]] under "TO_R" carries target key ["A0EEBC99-9C0B-4EF8-BB6D-6BB9BD… (42 bytes), which spells component 0 in a form its UUID key property "id" does not store; it stores "a0eebc99-9c0b-4ef8-bb6d-6bb9bd38"… (36 bytes)`,
			[]diag.Detail{typ, {Key: diag.DetailKeyRelation, Value: "TO_R"}, {Key: diag.DetailKeyTargetPK, Value: `["` + strings.ToUpper(uuid) + `",5]`}},
		},
		{
			"a composite target key, a number after a UUID", composite, `"target_key":["` + uuid + `","n1"]`, `"target_key":["` + uuid + `",5]`,
			`edge 0 of kk#T[["t1"]] under "TO_R" carries target key ["a0eebc99-9c0b-4ef8-bb6d-6bb9bd… (42 bytes), which holds component 1 as a JSON number; its key property "n" stores text`,
			[]diag.Detail{typ, {Key: diag.DetailKeyRelation, Value: "TO_R"}, {Key: diag.DetailKeyTargetPK, Value: `["` + uuid + `",5]`}},
		},
		{
			"a duplicate record's conflict key, judged by the conflict's own type", composite, `"duplicates":[`, `"duplicates":[{"type":1,"key":["t1"],"instance":{"key":["t1"],"properties":{"id":"t1"},"provenance":null},"conflict":{"type":0,"key":["` + strings.ToUpper(uuid) + `","n1"]}}`,
			`duplicate record 0 states conflict key ["A0EEBC99-9C0B-4EF8-BB6D-6BB9BD… (45 bytes), which spells component 0 in a form its UUID key property "id" does not store; it stores "a0eebc99-9c0b-4ef8-bb6d-6bb9bd38"… (36 bytes)`,
			[]diag.Detail{{Key: diag.DetailKeyType, Value: "kk#R"}, {Key: diag.DetailKeyPK, Value: `["` + strings.ToUpper(uuid) + `","n1"]`}},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			doc := editOnce(t, c.doc, c.from, c.to)
			for surface, res := range readBoth(t, s, doc) {
				var got []string
				for issue := range res.Errors() {
					got = append(got, issue.Message())
					assert.Equal(t, c.details, issue.Details(), surface)
				}
				assert.Equal(t, []string{c.message}, got, surface)
				assert.Equal(t, map[diag.Code]int{diag.E_SNAPSHOT_MALFORMED: 1}, errorCodes(res), surface)
			}
		})
	}
}

// A refused root excuses a reference to the address its key property states. A reference states text, so a key
// property that holds none excuses no reference.
func TestRead_AnUntextKeyPropertyExcusesNoReference(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadString(t.Context(), keyKindSchema, "kk.yammm")
	require.NoError(t, err)
	doc := readerDoc(t, s,
		map[string]any{"$type": "T", "id": "t1", "to_u": map[string]any{"_target_id": "u9"}},
	)
	doc = editOnce(t, doc, `"properties":{"id":"t1"}`, `"properties":{"id":5}`)
	for source, want := range map[string]map[diag.Code]int{
		`""`: {diag.E_SNAPSHOT_MALFORMED: 1, diag.E_SNAPSHOT_DANGLING_REFERENCE: 1},
		`5`:  {diag.E_SNAPSHOT_MALFORMED: 2},
	} {
		for surface, res := range readBoth(t, s, editOnce(t, doc, `"source_key":["t1"]`, `"source_key":[`+source+`]`)) {
			assert.Equal(t, want, errorCodes(res), "source key [%s], %s: %s", source, surface, res)
		}
	}
}

func TestRead_ADuplicatesConflictIsJudgedBesideItsRefusedKey(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadString(t.Context(), keyKindSchema, "kk.yammm")
	require.NoError(t, err)
	doc := readerDoc(t, s,
		map[string]any{"$type": "U", "id": "u1"},
		map[string]any{"$type": "U", "id": "u2"},
	)
	for conflict, want := range map[string]map[diag.Code]int{
		"u1": {diag.E_SNAPSHOT_MALFORMED: 1},
		"u2": {diag.E_SNAPSHOT_MALFORMED: 2},
		"u9": {diag.E_SNAPSHOT_MALFORMED: 1, diag.E_SNAPSHOT_DANGLING_REFERENCE: 1},
	} {
		edited := editOnce(t, doc, `"duplicates":[`, `"duplicates":[{"type":0,"key":[5],"instance":{"key":["u1"],"properties":{"id":"u1"},"provenance":null},"conflict":{"type":0,"key":["`+conflict+`"]}}`)
		for surface, res := range readBoth(t, s, edited) {
			assert.Equal(t, want, errorCodes(res), "conflict %s, %s: %s", conflict, surface, res)
		}
	}
}

// Stat reads no schema, so it holds no key to text and matches a reference to its root by number.
func TestInfo_MatchesAKeyNumberInAnySpelling(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadString(t.Context(), keyKindSchema, "kk.yammm")
	require.NoError(t, err)
	doc := readerDoc(t, s,
		map[string]any{"$type": "T", "id": "t1", "to_u": map[string]any{"_target_id": "u9"}},
	)
	doc = editOnce(t, doc, `"source_key":["t1"]`, `"source_key":[1]`)
	for _, spelled := range []string{"1.0", "1e0"} {
		data := rehashDocument(t, []byte(editOnce(t, doc, `"key":["t1"]`, `"key":[`+spelled+`]`)))
		_, res := diagtest.Issues(t, func() (*snapshot.Info, error) {
			return snapshot.Stat(t.Context(), data)
		})
		assert.Equal(t, map[diag.Code]int{diag.E_SNAPSHOT_MALFORMED: 1}, errorCodes(res), "a root stored at [%s]: %s", spelled, res)
	}
}

func TestRead_ARecordWhoseSourceKeyHoldsAListIsRefused(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadString(t.Context(), keyKindSchema, "kk.yammm")
	require.NoError(t, err)
	doc := readerDoc(t, s,
		map[string]any{"$type": "T", "id": "t1", "to_u": map[string]any{"_target_id": "u9"}},
	)
	doc = editOnce(t, doc, `"source_key":["t1"]`, `"source_key":[["t1"]]`)
	requireReaderRule(t, "a list at a record's source key", readBoth(t, s, doc), diag.E_SNAPSHOT_MALFORMED,
		`states source key [["t1"]], whose component 0 is not a scalar graph.ParseKey reads back`)
}

// A later component's disagreement does not replace the first component that is no JSON string.
func TestRead_AComponentOfACompositeKeyIsJudgedWhereItStands(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadString(t.Context(), `schema "kc"

type C {
	a String primary
	b String primary
}
`, "kc.yammm")
	require.NoError(t, err)
	doc := readerDoc(t, s, map[string]any{"$type": "C", "a": "x", "b": "y"})
	for _, c := range []struct{ name, from, to, phrase string }{
		{
			"a number at the second component", `"key":["x","y"],"properties":{"a":"x","b":"y"}`,
			`"key":["x",5],"properties":{"a":"x","b":5}`, `holds component 1 as a JSON number; its key property "b" stores text`,
		},
		{
			"a number at the first component before a disagreement", `"key":["x","y"],"properties":{"a":"x","b":"y"}`,
			`"key":[5,"y"],"properties":{"a":5,"b":"z"}`, `holds component 0 as a JSON number; its key property "a" stores text`,
		},
	} {
		requireReaderRule(t, c.name, readBoth(t, s, editOnce(t, doc, c.from, c.to)), diag.E_SNAPSHOT_MALFORMED, c.phrase)
	}
}

const keyTextSchema = `schema "key_text"

type K {
	id UUID primary
	at Timestamp primary
	--> TO_M (_) M
}

type M {
	id UUID primary
	at Timestamp primary
}

type T {
	id String primary
	--> TO_K (_) K
	*-> PARTS (_:many) P
}

part type P {
	id UUID primary
	at Timestamp primary
}
`

// Each key below is a UUID and a Timestamp, in the text each kind stores.
const (
	rootUUID, rootAt     = "550e8400-e29b-41d4-a716-446655440001", "2020-01-02T03:04:05Z"
	targetUUID, targetAt = "550e8400-e29b-41d4-a716-446655440002", "2021-01-02T03:04:05Z"
	partUUID, partAt     = "550e8400-e29b-41d4-a716-446655440003", "2022-01-02T03:04:05Z"
)

// keyTextInputs are the instances keyTextDocument adds: a K root with a record under TO_M naming a missing M,
// a duplicate of the K, and a T root with an edge to the K and a composed P.
func keyTextInputs(uuid, at func(string) string) []struct {
	typ   string
	props map[string]any
	ok    bool
} {
	k := func() map[string]any { return map[string]any{"id": uuid(rootUUID), "at": at(rootAt)} }
	withRecord := k()
	withRecord["to_m"] = map[string]any{"_target_id": uuid(targetUUID), "_target_at": at(targetAt)}
	return []struct {
		typ   string
		props map[string]any
		ok    bool
	}{
		{"K", withRecord, true},
		{"K", k(), false},
		{"T", map[string]any{
			"id":    "t1",
			"to_k":  map[string]any{"_target_id": uuid(rootUUID), "_target_at": at(rootAt)},
			"parts": []any{map[string]any{"id": uuid(partUUID), "at": at(partAt)}},
		}, true},
	}
}

// keyTextDocument marshals the graph of keyTextInputs, every key spelled by uuid or at, and signs it again.
func keyTextDocument(t *testing.T, uuid, at func(string) string) (schema.Schema, []byte) {
	t.Helper()
	s, err := schema.LoadString(t.Context(), keyTextSchema, "key_text.yammm")
	require.NoError(t, err)
	g := graph.New(s)
	for _, in := range keyTextInputs(uuid, at) {
		err := g.Add(t.Context(), schematest.Valid(t, s, in.typ, in.props))
		require.Equal(t, in.ok, err == nil, "add %s: %v", in.typ, err)
	}
	data, readErr := snapshot.Marshal(t.Context(), g.Snapshot())
	require.NoError(t, readErr)
	return s, data
}

func asWritten(s string) string { return s }

// keyPosition is one key the format states, and issues counts what Info reports when it alone is respelled.
type keyPosition struct {
	name, holder, uuid, at string
	info                   map[diag.Code]int
	// typ is the type the refusal names; relation is set where the key is a target key.
	typ, relation string
}

func keyPositions() []keyPosition {
	key := func(uuid, at string) string { return `["` + uuid + `","` + at + `"]` }
	root, target, part := key(rootUUID, rootAt), key(targetUUID, targetAt), key(partUUID, partAt)
	dangling := func(n int) map[diag.Code]int { return map[diag.Code]int{diag.E_SNAPSHOT_DANGLING_REFERENCE: n} }
	return []keyPosition{
		// The edge, the record and the duplicate's conflict each name the root.
		{"a root's key", `"items":[{"key":` + root, rootUUID, rootAt, dangling(3), "K", ""},
		{"a keyed part's key", `"key":` + part, partUUID, partAt, map[diag.Code]int{}, "P", ""},
		{"an edge's target key", `"target_key":` + root, rootUUID, rootAt, dangling(1), "T", "TO_K"},
		{"a record's source key", `"source_key":` + root, rootUUID, rootAt, dangling(1), "K", ""},
		{"a record's target key", `"target_key":` + target, targetUUID, targetAt, map[diag.Code]int{}, "K", "TO_M"},
		{"a duplicate's key", `"key":` + root + `,"instance"`, rootUUID, rootAt, map[diag.Code]int{diag.E_SNAPSHOT_MALFORMED: 1}, "K", ""},
		{"a duplicate's conflict key", `"key":` + root + `}`, rootUUID, rootAt, dangling(1), "K", ""},
	}
}

type keySpelling struct {
	name   string
	uuid   bool
	respel func(string) string
}

func keySpellings() []keySpelling {
	return []keySpelling{
		{"UUID in upper case", true, strings.ToUpper},
		{"UUID in braces", true, func(u string) string { return "{" + u + "}" }},
		{"UUID as a urn", true, func(u string) string { return "urn:uuid:" + u }},
		{"UUID as bare hex", true, func(u string) string { return strings.ReplaceAll(u, "-", "") }},
		{"Timestamp at +00:00", false, func(a string) string { return strings.TrimSuffix(a, "Z") + "+00:00" }},
		{"Timestamp at -00:00", false, func(a string) string { return strings.TrimSuffix(a, "Z") + "-00:00" }},
		{"Timestamp with a zero fraction", false, func(a string) string { return strings.TrimSuffix(a, "Z") + ".000Z" }},
	}
}

// respellAt rewrites the one key at p with sp, and signs the document again.
func respellAt(t *testing.T, doc []byte, p keyPosition, sp keySpelling) []byte {
	t.Helper()
	require.Equal(t, 1, bytes.Count(doc, []byte(p.holder)), "%s: the document holds %q other than once:\n%s", p.name, p.holder, doc)
	component := p.at
	if sp.uuid {
		component = p.uuid
	}
	spelled := sp.respel(component)
	holder := strings.Replace(p.holder, `"`+component+`"`, `"`+spelled+`"`, 1)
	return rehashDocument(t, bytes.Replace(doc, []byte(p.holder), []byte(holder), 1))
}

// respelledDetails are the details of the refusal of p's key respelled by sp.
func respelledDetails(p keyPosition, sp keySpelling) []diag.Detail {
	uuid, at := p.uuid, p.at
	if sp.uuid {
		uuid = sp.respel(uuid)
	} else {
		at = sp.respel(at)
	}
	key := `["` + uuid + `","` + at + `"]`
	typ := diag.Detail{Key: diag.DetailKeyType, Value: "key_text#" + p.typ}
	if p.relation == "" {
		return []diag.Detail{typ, {Key: diag.DetailKeyPK, Value: key}}
	}
	return []diag.Detail{typ, {Key: diag.DetailKeyRelation, Value: p.relation}, {Key: diag.DetailKeyTargetPK, Value: key}}
}

func respelledText(p keyPosition, sp keySpelling) []string {
	index, stored := 1, p.at
	if sp.uuid {
		index, stored = 0, p.uuid
	}
	return []string{fmt.Sprintf("spells component %d in a form", index), "; it stores " + diag.QuoteValue(stored)}
}

// Info reads no kind and compares keys as written, so it reports a component only where it parts two keys of
// one address.
func TestRead_AKeyComponentSpelledOtherwiseThanItsKindStoresIsMalformed(t *testing.T) {
	t.Parallel()
	s, doc := keyTextDocument(t, asWritten, asWritten)
	for _, p := range keyPositions() {
		for _, sp := range keySpellings() {
			data := respellAt(t, doc, p, sp)
			t.Run(p.name+"/"+sp.name, func(t *testing.T) {
				t.Parallel()
				snap, res := diagtest.Capture(t, func(warn func(diag.Issue)) (graph.Snapshot, error) {
					return snapshot.Unmarshal(t.Context(), data, s, snapshot.WithWarnings(warn))
				})
				assert.True(t, snap.IsZero(), "Load returned a snapshot")
				want := map[diag.Code]int{diag.E_SNAPSHOT_MALFORMED: 1}
				assert.Equal(t, want, errorCodes(res), "Load: %s", res)
				for _, says := range respelledText(p, sp) {
					assert.Contains(t, res.String(), says, "Load")
				}
				vres := diagtest.CaptureErr(t, func(warn func(diag.Issue)) error {
					return snapshot.Verify(t.Context(), data, s, snapshot.WithWarnings(warn))
				})
				assert.Equal(t, want, errorCodes(vres), "Verify")
				for surface, r := range map[string]diag.Result{"Load": res, "Verify": vres} {
					for issue := range r.Errors() {
						assert.Equal(t, respelledDetails(p, sp), issue.Details(), surface)
					}
				}
				_, ires := diagtest.Issues(t, func() (*snapshot.Info, error) {
					return snapshot.Stat(t.Context(), data)
				})
				assert.Equal(t, p.info, errorCodes(ires), "Info: %s", ires)
			})
		}
	}
}

// A String key holding a UUID's text in upper case, and one instant at another offset, which is another
// address.
func TestRead_AKeyItsKindStoresAsWrittenIsNotRespelled(t *testing.T) {
	t.Parallel()
	s, doc := keyTextDocument(t, asWritten, asWritten)
	upper := strings.ToUpper(rootUUID)
	for _, c := range []struct {
		name     string
		from, to string
		want     map[diag.Code]int
	}{
		{"the document as written", "", "", map[diag.Code]int{}},
		{
			"a String key holding a UUID in upper case",
			`"key":["t1"],"properties":{"id":"t1"}`, `"key":["` + upper + `"],"properties":{"id":"` + upper + `"}`,
			map[diag.Code]int{},
		},
		{
			"an edge naming the root's instant at another offset",
			`"target_key":["` + rootUUID + `","` + rootAt + `"]`, `"target_key":["` + rootUUID + `","2020-01-02T04:04:05+01:00"]`,
			map[diag.Code]int{diag.E_SNAPSHOT_DANGLING_REFERENCE: 1},
		},
	} {
		data := doc
		if c.from != "" {
			require.Equal(t, 1, bytes.Count(doc, []byte(c.from)), "%s: the document holds %q other than once", c.name, c.from)
			data = rehashDocument(t, bytes.Replace(doc, []byte(c.from), []byte(c.to), 1))
		}
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (graph.Snapshot, error) {
				return snapshot.Unmarshal(t.Context(), data, s, snapshot.WithWarnings(warn))
			})
			assert.Equal(t, c.want, errorCodes(res), "Load: %s", res)
			assert.Equal(t, c.want, errorCodes(diagtest.CaptureErr(t, func(warn func(diag.Issue)) error {
				return snapshot.Verify(t.Context(), data, s, snapshot.WithWarnings(warn))
			})), "Verify")
		})
	}
}

func TestInfo_ReportsNoDanglingReferenceLoadResolves(t *testing.T) {
	t.Parallel()
	s, doc := keyTextDocument(t, asWritten, asWritten)
	accepted := 0
	check := func(name string, data []byte) {
		if _, err := snapshot.Unmarshal(t.Context(), data, s); err != nil {
			return
		}
		accepted++
		_, err := snapshot.Stat(t.Context(), data)
		assert.NoError(t, err, "%s: Load accepts the document and Stat refuses it", name)
	}
	check("the document as written", doc)
	for _, p := range keyPositions() {
		for _, sp := range keySpellings() {
			data := respellAt(t, doc, p, sp)
			check(p.name+"/"+sp.name, data)
		}
	}
	require.NotZero(t, accepted, "Load accepted no document, so nothing was compared")
}

var storedKeys = regexp.MustCompile(`"(key|target_key|source_key)":\[[^\]]*\]`)

func keysOf(data []byte) []string {
	var out []string
	for _, m := range storedKeys.FindAll(data, -1) {
		out = append(out, string(m))
	}
	slices.Sort(out)
	return out
}

func TestLoad_AnAcceptedDocumentKeepsEveryKeyOnReMarshal(t *testing.T) {
	t.Parallel()
	s, doc := keyTextDocument(t, asWritten, asWritten)
	accepted := 0
	check := func(name string, data []byte) {
		if _, err := snapshot.Unmarshal(t.Context(), data, s); err != nil {
			return
		}
		accepted++
		// Revalidation hands the validator its own copy of each key.
		for mode, opts := range map[string][]snapshot.Option{
			"plain":      nil,
			"revalidate": {snapshot.WithRevalidation(diag.Error)},
		} {
			snap, err := snapshot.Unmarshal(t.Context(), data, s, opts...)
			require.NoError(t, err, "%s, %s", name, mode)
			out, readErr := snapshot.Marshal(t.Context(), snap)
			require.NoError(t, readErr, "%s, %s: marshal", name, mode)
			assert.Equal(t, keysOf(data), keysOf(out), "%s, %s: keys after a reload", name, mode)
		}
	}
	check("the document as written", doc)
	for _, p := range keyPositions() {
		for _, sp := range keySpellings() {
			data := respellAt(t, doc, p, sp)
			check(p.name+"/"+sp.name, data)
		}
	}
	require.NotZero(t, accepted, "Load accepted no document, so nothing was compared")
}

func TestMarshal_WritesEverySpellingOfAKeyAsItsKindStoresIt(t *testing.T) {
	t.Parallel()
	_, want := keyTextDocument(t, asWritten, asWritten)
	uuids, stamps := keySpellings()[:4], keySpellings()[4:]
	for i := range uuids {
		u, a := uuids[i], stamps[i%len(stamps)]
		s, doc := keyTextDocument(t, u.respel, a.respel)
		assert.Equal(t, keysOf(want), keysOf(doc), "%s and %s", u.name, a.name)
		_, err := snapshot.Unmarshal(t.Context(), doc, s)
		assert.NoError(t, err, "%s and %s: the reader refuses what the writer wrote", u.name, a.name)
	}
}

func TestRead_ADuplicatesConflictKeyIsJudgedBesideTheRecordsOtherBreaks(t *testing.T) {
	t.Parallel()
	s, doc := keyTextDocument(t, asWritten, asWritten)
	key := `["` + rootUUID + `","` + rootAt + `"]`
	upper := `["` + strings.ToUpper(rootUUID) + `","` + rootAt + `"]`
	conflict := [2]string{`"conflict":{"type":0,"key":` + key, `"conflict":{"type":0,"key":` + upper}
	for _, c := range []struct {
		name  string
		edits [][2]string
		want  int
	}{
		{"a relation the record states", [][2]string{{`"duplicates":[{"type":0,`, `"duplicates":[{"type":0,"relation":"PARTS",`}}, 1},
		{"a relation the record states, and the conflict key respelled", [][2]string{{`"duplicates":[{"type":0,`, `"duplicates":[{"type":0,"relation":"PARTS",`}, conflict}, 2},
		{"the instance's stored key respelled, and the conflict key", [][2]string{{`"instance":{"key":` + key, `"instance":{"key":` + upper}, conflict}, 2},
		{"the record's key respelled, and the conflict key", [][2]string{{`"duplicates":[{"type":0,"key":` + key, `"duplicates":[{"type":0,"key":` + upper}, conflict}, 2},
	} {
		data := doc
		for _, e := range c.edits {
			require.Equal(t, 1, bytes.Count(data, []byte(e[0])), "%s: the document holds %q other than once:\n%s", c.name, e[0], data)
			data = bytes.Replace(data, []byte(e[0]), []byte(e[1]), 1)
		}
		data = rehashDocument(t, data)
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			want := map[diag.Code]int{diag.E_SNAPSHOT_MALFORMED: c.want}
			assertLoadAndVerifyDraw(t, s, data, want)
		})
	}
}

func TestRead_TwoChildrenOfOneSlotCompareTheirKeysAsWritten(t *testing.T) {
	t.Parallel()
	s, doc := keyTextDocument(t, asWritten, asWritten)
	child := func(at string) string {
		return `{"key":["` + partUUID + `","` + at + `"],"type":2,"properties":{"at":"` + at + `","id":"` + partUUID + `"},"provenance":null}`
	}
	offset := strings.TrimSuffix(partAt, "Z") + "+00:00"
	for _, c := range []struct {
		name          string
		first, second string
		want          map[diag.Code]int
	}{
		{"both in stored text", partAt, partAt, map[diag.Code]int{diag.E_DUPLICATE_COMPOSED_PK: 1}},
		{"one at +00:00", partAt, offset, map[diag.Code]int{diag.E_SNAPSHOT_MALFORMED: 1}},
		{"both at +00:00", offset, offset, map[diag.Code]int{diag.E_SNAPSHOT_MALFORMED: 2}},
	} {
		from := `"PARTS":[` + child(partAt) + `]`
		require.Equal(t, 1, bytes.Count(doc, []byte(from)), "the document holds %q other than once:\n%s", from, doc)
		data := rehashDocument(t, bytes.Replace(doc, []byte(from), []byte(`"PARTS":[`+child(c.first)+`,`+child(c.second)+`]`), 1))
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			assertLoadAndVerifyDraw(t, s, data, c.want)
		})
	}
}

// A row two entries reference is one break more, drawn at its first entry. A refused root stands at its key
// as written and at the address its properties state, so a reference to its key in stored text dangles.
func TestRead_ARespelledKeyBesideAnotherBreak(t *testing.T) {
	t.Parallel()
	s, doc := keyTextDocument(t, asWritten, asWritten)
	const otherUUID = "550e8400-e29b-41d4-a716-446655440009"
	key := `["` + rootUUID + `","` + rootAt + `"]`
	upper := `["` + strings.ToUpper(rootUUID) + `","` + rootAt + `"]`
	root := func(k, id string) string {
		return `{"key":` + k + `,"properties":{"at":"` + rootAt + `","id":"` + id + `"},"provenance":null}`
	}
	refusedRoot := func(entries string) [2]string {
		return [2]string{`{"type":0,"items":[` + root(key, rootUUID) + `]}`, entries}
	}
	malformed := func(n int) map[diag.Code]int { return map[diag.Code]int{diag.E_SNAPSHOT_MALFORMED: n} }
	standsAsWritten := map[diag.Code]int{diag.E_SNAPSHOT_MALFORMED: 1, diag.E_SNAPSHOT_DANGLING_REFERENCE: 3}
	for _, c := range []struct {
		name string
		edit [2]string
		want map[diag.Code]int
	}{
		{
			"a duplicate whose row names no type",
			[2]string{`"duplicates":[{"type":0,"key":` + key + `,"instance":{"key":` + key, `"duplicates":[{"type":9,"key":` + upper + `,"instance":{"key":` + upper},
			malformed(1),
		},
		{
			"a record whose source row names no type",
			[2]string{`"source_type":0,"source_key":` + key, `"source_type":9,"source_key":` + upper},
			malformed(1),
		},
		{
			"an edge's target key with an unreadable component",
			[2]string{`"target_key":` + key, `"target_key":[[1],"` + strings.TrimSuffix(rootAt, "Z") + `+00:00"]`},
			malformed(1),
		},
		{
			"a refused root under a row that names no type",
			[2]string{`{"type":0,"items":[` + root(key, rootUUID), `{"type":9,"items":[` + root(upper, otherUUID)},
			standsAsWritten,
		},
		{
			"a refused root in the first of two entries of one row",
			refusedRoot(`{"type":0,"items":[` + root(upper, otherUUID) + `]},{"type":0,"items":[]}`),
			map[diag.Code]int{diag.E_SNAPSHOT_MALFORMED: 2, diag.E_SNAPSHOT_DANGLING_REFERENCE: 3},
		},
		{
			"a refused root in the second of two entries of one row",
			refusedRoot(`{"type":0,"items":[]},{"type":0,"items":[` + root(upper, otherUUID) + `]}`),
			standsAsWritten,
		},
	} {
		require.Equal(t, 1, bytes.Count(doc, []byte(c.edit[0])), "%s: the document holds %q other than once:\n%s", c.name, c.edit[0], doc)
		data := rehashDocument(t, bytes.Replace(doc, []byte(c.edit[0]), []byte(c.edit[1]), 1))
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			assertLoadAndVerifyDraw(t, s, data, c.want)
		})
	}
}

func assertLoadAndVerifyDraw(t *testing.T, s schema.Schema, data []byte, want map[diag.Code]int) {
	t.Helper()
	_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (graph.Snapshot, error) {
		return snapshot.Unmarshal(t.Context(), data, s, snapshot.WithWarnings(warn))
	})
	assert.Equal(t, want, errorCodes(res), "Load: %s", res)
	res = diagtest.CaptureErr(t, func(warn func(diag.Issue)) error {
		return snapshot.Verify(t.Context(), data, s, snapshot.WithWarnings(warn))
	})
	assert.Equal(t, want, errorCodes(res), "Verify: %s", res)
}

// The integer 1 and the float 1.0 render alike and differ.
func TestRead_ANumberInAKeyIsRefused(t *testing.T) {
	t.Parallel()
	s, gauge := loadNumberRuleSchema(t)
	root := func(key, id any) snapparts.Instance {
		return snapparts.Instance{TypeID: gauge, PrimaryKey: immutable.WrapKey([]any{key}), Properties: immutable.WrapProperties(map[string]any{"id": id})}
	}
	sound := root("g1", "g1")
	for _, c := range []struct {
		name   string
		parts  snapparts.Parts
		phrase string
	}{
		{
			"a root key 1 whose property is 1.0",
			snapparts.Parts{Instances: []snapparts.Instance{root(json.Number("1"), json.Number("1.0"))}},
			`component 0 disagrees with property "id", which holds [1.0]`,
		},
		{
			"a root key 100 whose property is 1e2",
			snapparts.Parts{Instances: []snapparts.Instance{root(json.Number("100"), json.Number("1e2"))}},
			`component 0 disagrees with property "id", which holds [1e2]`,
		},
		{
			"a root key past int64",
			snapparts.Parts{Instances: []snapparts.Instance{root(json.Number("9223372036854775808"), json.Number("9223372036854775808"))}},
			`stores key [9223372036854775808], whose component 0 is not a scalar graph.ParseKey reads back`,
		},
		{
			"a root key -0",
			snapparts.Parts{Instances: []snapparts.Instance{root(json.Number("-0"), json.Number("-0"))}},
			`stores key [-0], whose component 0 is not a scalar graph.ParseKey reads back`,
		},
		{"a record's source key 1.0", snapparts.Parts{
			Instances: []snapparts.Instance{sound},
			Unresolved: []snapparts.Unresolved{{
				SourceType: gauge, SourceKey: immutable.WrapKey([]any{json.Number("1.0")}), Relation: "LINK",
				TargetKey: immutable.WrapKey([]any{"ghost"}), Reason: "target_missing",
			}},
		}, `unresolved record 0 states source key [1.0], whose component 0 is not a scalar graph.ParseKey reads back`},
		{"a record's source key past int64", snapparts.Parts{
			Instances: []snapparts.Instance{sound},
			Unresolved: []snapparts.Unresolved{{
				SourceType: gauge, SourceKey: immutable.WrapKey([]any{json.Number("18446744073709551616")}), Relation: "LINK",
				TargetKey: immutable.WrapKey([]any{"ghost"}), Reason: "target_missing",
			}},
		}, `unresolved record 0 states source key [18446744073709551616], whose component 0`},
		{"an edge's target key past int64", snapparts.Parts{
			Instances: []snapparts.Instance{sound},
			Edges: []snapparts.Edge{{
				Relation: "LINK", SourceType: gauge, SourceKey: immutable.WrapKey([]any{"g1"}),
				TargetKey: immutable.WrapKey([]any{json.Number("9223372036854775808")}),
			}},
		}, `carries target key [9223372036854775808], whose component 0`},
		{"a duplicate's key 1.0", snapparts.Parts{
			Instances:  []snapparts.Instance{sound},
			Duplicates: []snapparts.Instance{root(json.Number("1.0"), json.Number("1"))},
		}, `whose component 0 is not a scalar graph.ParseKey reads back`},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			c.parts.Types = []schema.TypeID{gauge}
			res := diagtest.CaptureErr(t, func(warn func(diag.Issue)) error {
				return snapshot.Verify(t.Context(), rehashDocument(t, snappartstest.Document(t, s, c.parts)), s, snapshot.WithIssueLimit(0), snapshot.WithWarnings(warn))
			})
			found := false
			for issue := range res.Errors() {
				found = found || issue.Code() == diag.E_SNAPSHOT_MALFORMED && strings.Contains(issue.Message(), c.phrase)
			}
			assert.True(t, found, "want %s naming %q: %s", diag.E_SNAPSHOT_MALFORMED, c.phrase, res)
		})
	}

	withDup := string(snappartstest.Document(t, s, snapparts.Parts{
		Types: []schema.TypeID{gauge}, Instances: []snapparts.Instance{sound}, Duplicates: []snapparts.Instance{sound},
	}))
	require.NoError(t, snapshot.Verify(t.Context(), rehashDocument(t, []byte(withDup)), s), "a duplicate of the key g1")
	for name, edit := range map[string][2]string{
		"a duplicate record's key 1.0": {`"duplicates":[{"type":0,"key":["g1"],`, `"duplicates":[{"type":0,"key":[1.0],`},
		"a conflict key 1.0":           {`"conflict":{"type":0,"key":["g1"]}`, `"conflict":{"type":0,"key":[1.0]}`},
	} {
		res := diagtest.CaptureErr(t, func(warn func(diag.Issue)) error {
			return snapshot.Verify(t.Context(), rehashDocument(t, []byte(editOnce(t, withDup, edit[0], edit[1]))), s, snapshot.WithIssueLimit(0), snapshot.WithWarnings(warn))
		})
		assert.Equal(t, 1, sbFailures(res), "%s: %s", name, res)
		assert.Contains(t, res.String(), `states`, name)
		assert.Contains(t, res.String(), `[1.0], whose component 0 is not a scalar graph.ParseKey reads back`, name)
	}

	two := root("g2", "g2")
	withDupOfTwo := string(snappartstest.Document(t, s, snapparts.Parts{
		Types: []schema.TypeID{gauge}, Instances: []snapparts.Instance{two}, Duplicates: []snapparts.Instance{two},
	}))
	for name, edit := range map[string][2]string{
		"a duplicate record's key 1.0 beside its instance's key g2": {`"duplicates":[{"type":0,"key":["g2"],`, `"duplicates":[{"type":0,"key":[1.0],`},
		"a conflict key 1.0 naming no root":                         {`"conflict":{"type":0,"key":["g2"]}`, `"conflict":{"type":0,"key":[1.0]}`},
	} {
		res := diagtest.CaptureErr(t, func(warn func(diag.Issue)) error {
			return snapshot.Verify(t.Context(), rehashDocument(t, []byte(editOnce(t, withDupOfTwo, edit[0], edit[1]))), s, snapshot.WithIssueLimit(0), snapshot.WithWarnings(warn))
		})
		assert.Equal(t, 1, sbFailures(res), "%s: %s", name, res)
		assert.Contains(t, res.String(), `[1.0], whose component 0 is not a scalar graph.ParseKey reads back`, name)
	}

	withRecord := string(snappartstest.Document(t, s, snapparts.Parts{
		Types: []schema.TypeID{gauge}, Instances: []snapparts.Instance{sound},
		Unresolved: []snapparts.Unresolved{{
			SourceType: gauge, SourceKey: immutable.WrapKey([]any{json.Number("1.0")}), Relation: "LINK",
			TargetKey: immutable.WrapKey([]any{"ghost"}), Reason: "target_missing",
		}},
	}))
	res := diagtest.CaptureErr(t, func(warn func(diag.Issue)) error {
		return snapshot.Verify(t.Context(), rehashDocument(t, []byte(editOnce(t, withRecord, `"source_type":0`, `"source_type":9`))), s, snapshot.WithIssueLimit(0), snapshot.WithWarnings(warn))
	})
	assert.Equal(t, 2, sbFailures(res), "a record of an unresolved row with source key 1.0: %s", res)
	assert.Contains(t, res.String(), `source references types table row 9`)
	assert.Contains(t, res.String(), `unresolved record 0 states source key [1.0], whose component 0`)

	for _, kp := range [][2]json.Number{{"1", "1"}, {"1.5", "1.50"}, {"0", "-0"}, {"100", "100"}} {
		doc := snappartstest.Document(t, s, snapparts.Parts{Types: []schema.TypeID{gauge}, Instances: []snapparts.Instance{root(kp[0], kp[1])}})
		res := diagtest.CaptureErr(t, func(warn func(diag.Issue)) error {
			return snapshot.Verify(t.Context(), rehashDocument(t, doc), s, snapshot.WithIssueLimit(0), snapshot.WithWarnings(warn))
		})
		assert.Equal(t, 1, sbFailures(res), "key [%s] with property %s: %s", kp[0], kp[1], res)
		assert.Contains(t, res.String(), `holds component 0 as a JSON number; its key property "id" stores text`, "key [%s] with property %s", kp[0], kp[1])
	}
}
