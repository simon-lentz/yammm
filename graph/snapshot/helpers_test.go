package snapshot_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/graph/snapshot"
	"github.com/simon-lentz/yammm/graph/snapshot/snapshottest"
	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/diagnostictest"
	"github.com/simon-lentz/yammm/internal/schematest"
	"github.com/simon-lentz/yammm/internal/snapparts"
	"github.com/simon-lentz/yammm/internal/snappartstest"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/schema"
)

// linkedFixture builds dir/link -> real/deep/x and returns dir, so link/../f names dir/f on the text and
// dir/real/deep/f on disk.
func linkedFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "real", "deep", "x"), 0o750))
	if err := os.Symlink(filepath.Join("real", "deep", "x"), filepath.Join(dir, "link")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	return dir
}

// collectScanDir drains the iterator into its entries and the error that stopped it. It asserts the zero
// entry beside that error, and reads on to assert that the scan yields nothing after it.
func collectScanDir(t *testing.T, ctx context.Context, dir string) (entries []snapshot.ScanEntry, stop error) {
	t.Helper()
	for entry, err := range snapshot.ScanDir(ctx, dir) {
		switch {
		case stop != nil:
			assert.Fail(t, "the scan yielded after it stopped", "%+v beside %v, after %v", entry, err, stop)
		case err != nil:
			assert.Equal(t, snapshot.ScanEntry{}, entry, "the entry beside %v", err)
			stop = err
		default:
			entries = append(entries, entry)
		}
	}
	return entries, stop
}

func makeSnapshotBytes(t *testing.T, opts ...snapshot.Option) []byte {
	t.Helper()
	s := loadSchema(t, "test")
	snap := buildSnapshot(
		t, s,
		mustValidInstance(t, s, "Person", []any{"p1"}, map[string]any{"name": "Alice"}),
		mustValidInstance(t, s, "Company", []any{"c1"}, map[string]any{"title": "Acme"}),
	)
	data, err := snapshot.Marshal(t.Context(), snap, opts...)
	require.NoError(t, err)
	return data
}

// integrityHashValue matches the first integrity_hash member, compact or indented, and holds its value's
// text.
var integrityHashValue = regexp.MustCompile(`"integrity_hash":\s*"([^"]*)"`)

// rehashDocument recomputes a hand-edited document's integrity hash so every read path accepts the edited
// bytes.
func rehashDocument[D string | []byte](t *testing.T, doc D) []byte {
	t.Helper()
	data := []byte(doc)
	at := integrityHashValue.FindSubmatchIndex(data)
	require.NotNil(t, at, "rehashDocument: no integrity_hash value found")
	start, end := at[2], at[3]
	sum := sha256.Sum256(slices.Concat(data[:start], data[end:]))
	return slices.Concat(data[:start], []byte(fmt.Sprintf("sha256:%x", sum)), data[end:])
}

func wrapKey(parts ...any) immutable.Key { return immutable.WrapKey(parts) }

func wrapProps(m map[string]any) immutable.Properties { return immutable.WrapProperties(m) }

func stampedDoc(t *testing.T, member string) []byte {
	t.Helper()
	data := makeSnapshotBytes(t)
	stamped := editOnce(t, data, `"features":[]`, `"features":[],"created_at":`+member)
	return rehashDocument(t, stamped)
}

// issueCodes counts the issues of every severity.
func issueCodes(res diagnostic.Result) map[diagnostic.Code]int {
	out := map[diagnostic.Code]int{}
	for issue := range res.Issues() {
		out[issue.Code()]++
	}
	return out
}

func errorCodes(res diagnostic.Result) map[diagnostic.Code]int {
	out := res.CodeCounts(diagnostic.Error)
	for code, n := range res.CodeCounts(diagnostic.Fatal) {
		out[code] += n
	}
	return out
}

func readerDoc(t *testing.T, s schema.Schema, rows ...map[string]any) string {
	t.Helper()
	v := instance.NewValidator(s)
	g := graph.New(s)
	for _, row := range rows {
		typ := row["$type"].(string)
		props := map[string]any{}
		for k, val := range row {
			if k != "$type" {
				props[k] = val
			}
		}
		vi, err := v.ValidateOne(t.Context(), typ, instance.RawInstance{Properties: props})
		require.NoError(t, err, typ)
		if err := g.Add(t.Context(), vi); !errors.Is(err, graph.E_DUPLICATE_PK) {
			require.NoError(t, err, typ)
		}
	}
	data := mustMarshal(t, g.Snapshot())
	return string(data)
}

// editOnce replaces the one occurrence of from in doc.
func editOnce[D string | []byte](t *testing.T, doc D, from, to string) D {
	t.Helper()
	require.Equal(t, 1, strings.Count(string(doc), from), "anchor %q in %s", from, doc)
	return D(strings.Replace(string(doc), from, to, 1))
}

func tableRow(t *testing.T, doc, name string) int {
	t.Helper()
	i := strings.Index(doc, `"types":[`)
	j := strings.Index(doc[i:], `]`)
	for k, r := range strings.Split(doc[i+len(`"types":[`):i+j], "},{") {
		if strings.Contains(r, `"name":"`+name+`"`) {
			return k
		}
	}
	require.Fail(t, "no types row", "%s in %s", name, doc)
	return -1
}

// readBoth returns what Unmarshal and Verify draw, by name, with the integrity check off.
func readBoth(t *testing.T, s schema.Schema, doc string) map[string]diagnostic.Result {
	t.Helper()
	_, l := loadIssues(t, doc, s, snapshot.WithIntegrityCheck(false))
	return map[string]diagnostic.Result{"Verify": verifyIssues(t, doc, s, snapshot.WithIntegrityCheck(false)), "Load": l}
}

func requireReaderRule(t *testing.T, name string, got map[string]diagnostic.Result, code diagnostic.Code, phrase string) {
	t.Helper()
	for surface, res := range got {
		assert.True(t, drew(res, code, phrase), "%s, %s: no refusal %s naming %q: %s", name, surface, code, phrase, res)
	}
}

// drew reports whether res holds a refusal of code whose message holds phrase.
func drew(res diagnostic.Result, code diagnostic.Code, phrase string) bool {
	for issue := range res.Errors() {
		if issue.Code() == code && strings.Contains(issue.Message(), phrase) {
			return true
		}
	}
	return false
}

func readIssues(res diagnostic.Result) []string {
	var got []string
	for issue := range res.Issues() {
		got = append(got, issue.Code().String()+": "+issue.Message())
	}
	return got
}

// matchIssues fails t unless got holds one issue per prefix in want, in order.
func matchIssues(t *testing.T, got, want []string) {
	t.Helper()
	require.Len(t, got, len(want), "want %q", want)
	for i, w := range want {
		require.True(t, strings.HasPrefix(got[i], w), "issues = %q; want issue %d to start %q", got, i, w)
	}
}

// attWireFixture marshals one validator-built Thing, so the document attests {true, true}.
func attWireFixture(t *testing.T) (schema.Schema, []byte) {
	t.Helper()
	s := loadSchema(t, "attwire")
	v := instance.NewValidator(s)
	vi, validateErr := v.ValidateOne(t.Context(), "Thing", instance.RawInstance{Properties: map[string]any{"id": "t1"}})
	require.NoError(t, validateErr)
	g := graph.New(s)
	require.NoError(t, g.Add(t.Context(), vi))
	data := mustMarshal(t, g.Snapshot())
	return s, data
}

const attTrueSegment = `,"attestation":{"values":true,"associations":true}`

// edited applies each edit once, in order.
func edited[D string | []byte](t *testing.T, doc D, edits ...[2]string) D {
	t.Helper()
	for _, e := range edits {
		doc = editOnce(t, doc, e[0], e[1])
	}
	return doc
}

// tagForm derives the naming rule from the schema's import table and calls neither the emitter nor the
// decoder.
func tagForm(s schema.Schema, id schema.TypeID) string {
	if id.IsZero() || id.SourceID() == s.SourceID() {
		return id.Name()
	}
	if alias, ok := s.FindImportAlias(id.SourceID()); ok {
		return alias + "." + id.Name()
	}
	for member := range s.Closure() {
		if member.SourceID() == id.SourceID() {
			return member.Name() + "#" + id.Name()
		}
	}
	return id.Name()
}

// mustTypeIDIn resolves a type in the entry schema, for an empty alias, or in one of its imports.
func mustTypeIDIn(t *testing.T, s schema.Schema, alias, name string) schema.TypeID {
	t.Helper()
	if alias == "" {
		typ, ok := s.Type(name)
		require.True(t, ok, "type %q not found in entry schema", name)
		return typ.ID()
	}
	imp, ok := s.ImportByAlias(alias)
	require.True(t, ok, "import alias %q not found", alias)
	imported := imp.Schema()
	require.False(t, imported.IsZero(), "import alias %q resolved to no schema", alias)
	typ, ok := imported.Type(name)
	require.True(t, ok, "type %q not found in schema imported as %q", name, alias)
	return typ.ID()
}

// sameNameBeacons holds the entry schema's Beacon beside base's: their tags differ, and their bare names do
// not.
func sameNameBeacons(t *testing.T, s schema.Schema) (graph.Snapshot, schema.TypeID, schema.TypeID) {
	t.Helper()
	localBeacon := mustTypeIDIn(t, s, "", "Beacon")
	importedBeacon := mustTypeIDIn(t, s, "base", "Beacon")
	require.Equal(t, importedBeacon.Name(), localBeacon.Name())
	require.NotEqual(t, tagForm(s, importedBeacon), tagForm(s, localBeacon))
	for _, id := range []schema.TypeID{localBeacon, importedBeacon} {
		_, addressable := schema.AddressableTag(s, id)
		require.True(t, addressable, "fixture is vacuous: %s is not addressable, so it cannot hold a root", id)
	}
	beacon := func(id schema.TypeID, key string) snapparts.Instance {
		return snapparts.Instance{
			TypeID:     id,
			PrimaryKey: immutable.WrapKey([]any{key}),
			Properties: immutable.WrapProperties(map[string]any{"id": key, "power": float64(1)}),
		}
	}
	built := snappartstest.Loaded(t, s, snapparts.Parts{
		Types: []schema.TypeID{localBeacon, importedBeacon},
		Instances: []snapparts.Instance{
			beacon(localBeacon, "local1"),
			beacon(importedBeacon, "imported1"),
		},
	})
	return built, localBeacon, importedBeacon
}

// refusedLoad revalidates at Error, so every finding is a failure the issue limit caps.
func refusedLoad(t *testing.T, s schema.Schema, data []byte, opts ...snapshot.Option) diagnostic.Result {
	t.Helper()
	snap, err := snapshot.Unmarshal(t.Context(), data, s, append([]snapshot.Option{snapshot.WithRevalidation(diagnostic.Error)}, opts...)...)
	require.Error(t, err)
	require.True(t, snap.IsZero(), "a revalidation at Error of a failing document loaded it: err=%v", err)
	return diagnostictest.Failures(t, err)
}

func loadNumberRuleSchema(t *testing.T) (schema.Schema, schema.TypeID) {
	t.Helper()
	s := loadSchema(t, "numbers")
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

// spliceAfter inserts text before the document's final brace.
func spliceAfter(t *testing.T, data []byte, text string) []byte {
	t.Helper()
	require.True(t, bytes.HasSuffix(data, []byte("}")), "fixture shape changed; document does not end with a brace")
	out := append([]byte{}, data[:len(data)-1]...)
	out = append(out, text...)
	return append(out, '}')
}

func requireReadersRefuse(t *testing.T, doc []byte, s schema.Schema, code diagnostic.Code) {
	t.Helper()
	_, res := loadIssues(t, doc, s)
	assert.True(t, res.HasCode(code), "Load = %s, want %s", res, code)
	res = verifyIssues(t, doc, s)
	assert.True(t, res.HasCode(code), "Verify = %s, want %s", res, code)
}

// typeName renders t with each named type's package path, which [reflect.Type.String] leaves out, so two
// packages of one name render apart.
func typeName(t reflect.Type) string {
	if t.Name() != "" {
		if p := t.PkgPath(); p != "" {
			return p + "." + t.Name()
		}
		return t.Name()
	}
	switch t.Kind() {
	case reflect.Pointer:
		return "*" + typeName(t.Elem())
	case reflect.Slice:
		return "[]" + typeName(t.Elem())
	case reflect.Array:
		return fmt.Sprintf("[%d]%s", t.Len(), typeName(t.Elem()))
	case reflect.Map:
		return "map[" + typeName(t.Key()) + "]" + typeName(t.Elem())
	case reflect.Chan:
		switch t.ChanDir() {
		case reflect.RecvDir:
			return "<-chan " + typeName(t.Elem())
		case reflect.SendDir:
			return "chan<- " + typeName(t.Elem())
		}
		return "chan " + typeName(t.Elem())
	}
	return t.String()
}

// copiesGraph holds two or more of each collection, and an edge with no property.
func copiesGraph(t *testing.T) (schema.Schema, *graph.Graph) {
	t.Helper()
	ctx := t.Context()
	s := loadSchema(t, "copies")
	v := instance.NewValidator(s)
	g := graph.New(s)
	add := func(typ string, props map[string]any) {
		t.Helper()
		valid, err := v.ValidateOne(ctx, typ, instance.RawInstance{Properties: props})
		require.NoError(t, err)
		_ = g.Add(ctx, valid)
	}
	add("Zone", map[string]any{"id": "z1"})
	add("Company", map[string]any{"id": "c1"})
	add("Company", map[string]any{"id": "c2"})
	add("Order", map[string]any{
		"id":         "o1",
		"note":       "first",
		"placed_by":  map[string]any{"_target_id": "c1", "role": "buyer"},
		"also":       []any{map[string]any{"_target_id": "c2"}, map[string]any{"_target_id": "c1"}},
		"audited_by": map[string]any{"_target_id": "c1"},
		"lines":      []any{map[string]any{"sku": "a", "qty": int64(1), "bolts": []any{map[string]any{"code": "m4"}}}, map[string]any{"sku": "b", "qty": int64(2)}},
		"cfg":        []any{map[string]any{"ver": "1"}},
	})
	add("Order", map[string]any{
		"id":        "o2",
		"placed_by": map[string]any{"_target_id": "missing", "role": "r"},
		"also":      []any{map[string]any{"_target_id": "gone1"}, map[string]any{"_target_id": "gone2"}},
	})
	add("Order", map[string]any{"id": "o1", "note": "the duplicate"})
	add("Zone", map[string]any{"id": "z1"})
	return s, g
}

// personDoc gives p1 a record under WORKS_AT and KNOWS and an edge to p0 under BOSS, so each can be edited
// alone.
func personDoc(t *testing.T, s schema.Schema) string {
	t.Helper()
	return readerDoc(t, s,
		map[string]any{"$type": "Company", "id": "c1"},
		map[string]any{"$type": "Office", "id": "o1"},
		map[string]any{"$type": "Person", "id": "p0", "boss": map[string]any{"_target_id": "p0"}, "friends": []any{map[string]any{"_target_id": "p0"}}},
		map[string]any{
			"$type": "Person", "id": "p1", "boss": map[string]any{"_target_id": "p0"},
			"friends":  []any{map[string]any{"_target_id": "p0"}},
			"works_at": map[string]any{"_target_id": "c9"}, "knows": []any{map[string]any{"_target_id": "p8"}},
		},
	)
}

const (
	keyA = "6ba7b810-9dad-11d1-80b4-00c04fd430c8"
	keyB = "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11"
)

// duplicateEdgeDoc marshals a root t1 with edges to u1 and u3 and target_missing records naming u8 and u9
// under TO_U, edges to keyA and keyB under TO_K, and an edge to u1 under ONE_U.
func duplicateEdgeDoc(t *testing.T) (schema.Schema, []byte) {
	t.Helper()
	ctx := t.Context()
	s := loadSchema(t, "de")
	v := instance.NewValidator(s)
	g := graph.New(s)
	for _, raw := range []struct {
		typ   string
		props map[string]any
	}{
		{"U", map[string]any{"id": "u1"}},
		{"U", map[string]any{"id": "u3"}},
		{"K", map[string]any{"id": keyA}},
		{"K", map[string]any{"id": keyB}},
		{"T", map[string]any{
			"id": "t1",
			"to_u": []any{
				map[string]any{"_target_id": "u1", "w": int64(1)},
				map[string]any{"_target_id": "u3", "w": int64(3)},
				map[string]any{"_target_id": "u8"},
				map[string]any{"_target_id": "u9"},
			},
			"to_k":  []any{map[string]any{"_target_id": keyA}, map[string]any{"_target_id": keyB}},
			"one_u": map[string]any{"_target_id": "u1"},
		}},
	} {
		vi, err := v.ValidateOne(ctx, raw.typ, instance.RawInstance{Properties: raw.props})
		require.NoError(t, err, raw.typ)
		require.NoError(t, g.Add(ctx, vi), raw.typ)
	}
	doc := mustMarshal(t, g.Snapshot())
	return s, doc
}

// revalThing is a valid Thing t1 with a value at every constrained position and one item.
func revalThing() map[string]any {
	return map[string]any{
		"id": "t1", "count": int64(5), "state": "on", "code": "c-9",
		"items": []any{map[string]any{"sku": "sku-1"}},
	}
}

// revalEdit rewrites a document's text, and from is a regular expression.
type revalEdit struct{ from, to string }

// revalDocumentOf marshals insts, edits the text and rehashes it, so the hash holds over values no validator
// approved.
func revalDocumentOf(t *testing.T, s schema.Schema, insts []instance.ValidInstance, edits ...revalEdit) []byte {
	t.Helper()
	g := graph.New(s)
	for _, inst := range insts {
		require.NoError(t, g.Add(t.Context(), inst))
	}
	data := mustMarshal(t, g.Snapshot())
	for _, e := range append([]revalEdit{{`"attestation":\{"values":true`, `"attestation":{"values":false`}}, edits...) {
		re := regexp.MustCompile(e.from)
		require.True(t, re.Match(data), "no %s in %s", e.from, data)
		data = re.ReplaceAllLiteral(data, []byte(e.to))
	}
	return rehashDocument(t, data)
}

// revalDocument is the document of one Thing and the Target "x1", so an edge to it resolves.
func revalDocument(t *testing.T, s schema.Schema, props map[string]any, edits ...revalEdit) []byte {
	t.Helper()
	return revalDocumentOf(t, s, []instance.ValidInstance{
		schematest.Valid(t, s, "Target", map[string]any{"id": "x1"}),
		schematest.Valid(t, s, "Thing", props),
	}, edits...)
}

func revalCleanDocument(t *testing.T, s schema.Schema) []byte {
	t.Helper()
	v := instance.NewValidator(s)

	g := graph.New(s)
	target, validateErr := v.ValidateOne(t.Context(), "Target", instance.RawInstance{Properties: map[string]any{"id": "x1"}})
	require.NoError(t, validateErr)
	thing, validateErr := v.ValidateOne(t.Context(), "Thing", instance.RawInstance{Properties: map[string]any{
		"id":    "t1",
		"count": int64(5),
		"state": "on",
		"code":  "c-9",
		"owner": map[string]any{"_target_id": "x1"},
		"links": []any{map[string]any{"_target_id": "x1", "note": "n"}},
		"items": []any{map[string]any{"sku": "sku-1"}},
	}})
	require.NoError(t, validateErr)
	for _, vi := range []instance.ValidInstance{target, thing} {
		require.NoError(t, g.Add(t.Context(), vi))
	}
	data := mustMarshal(t, g.Snapshot())
	return data
}

// seedValidYS writes a document [snapshot.Marshal] made at path.
func seedValidYS(t *testing.T, path string) {
	t.Helper()
	s := loadSchema(t, "test")
	company := mustValidInstance(t, s, "Company", []any{"c1"},
		map[string]any{"id": "c1", "title": "Acme"})
	snap := buildSnapshot(t, s, company)

	data := mustMarshal(t, snap)
	require.NoError(t, snapshot.WriteFile(path, data), "seed: WriteFile should not error")
}

// detailOf returns the named detail of the first issue carrying code.
func detailOf(res diagnostic.Result, code diagnostic.Code, key string) (string, bool) {
	for issue := range res.Issues() {
		if issue.Code() != code {
			continue
		}
		for _, d := range issue.Details() {
			if d.Key == key {
				return d.Value, true
			}
		}
	}
	return "", false
}

const (
	sbTypes = `"types":[{"schema":"sb","name":"Box"},{"schema":"sb","name":"Company"},{"schema":"sb","name":"Line"},{"schema":"sb","name":"Order"},{"schema":"sb","name":"Person"},{"schema":"sb","name":"Seal"},{"schema":"sb","name":"Tag"}]`

	sbFirstGroup = `"instances":[`
	sbLastGroup  = `}]}],"diagnostics"`
	sbC2         = `{"key":["c2"],"properties":{"id":"c2"},"provenance":null}`
	sbP1         = `{"key":["p1"],"properties":{"age":30,"id":"p1"},"edges":{`
	sbP2         = `{"key":["p2"],"properties":{"id":"p2"},"provenance":null}`
	sbP4         = `{"key":["p4"],"properties":{"id":"p4"},"provenance":null}`
	sbO1         = `{"key":["o1"],"properties":{"id":"o1"},"composed":{`
	sbClients    = `"CLIENTS":[{"target_type":1,"target_key":["c1"],"properties":{}},{"target_type":1,"target_key":["c2"],"properties":{}}]`
	sbEmployer   = `"EMPLOYER":[{"target_type":1,"target_key":["c1"],"properties":{"since":1999}}]`
	// sbEmployerTwice breaks the (one) association EMPLOYER of p1.
	sbEmployerTwice = `"EMPLOYER":[{"target_type":1,"target_key":["c1"],"properties":{"since":1999}},{"target_type":1,"target_key":["c2"],"properties":{"since":1999}}]`
	sbKnows         = `"KNOWS":[{"target_type":4,"target_key":["p2"],"properties":{"note":"n"}}]`
	sbMentor        = `"MENTOR":[{"target_type":4,"target_key":["p2"],"properties":{}}]`
	sbOuterBox      = `"BOX":[{"key":null,"type":0,"properties":{"n":1},"composed"`
	sbLastOrder     = `,"provenance":null}]},{"type":4,"items":[`
	sbInnerBox      = `{"key":null,"type":0,"properties":{"n":2},"provenance":null}`
	sbSeal          = `"SEAL":[{"key":["s1"],"type":5,"properties":{"code":"s1"},"provenance":null}]`
	sbTagT1         = `{"key":["t1"],"type":6,"properties":{"code":"t1"},"provenance":null}`
	sbTagT2         = `{"key":["t2"],"type":6,"properties":{"code":"t2"},"provenance":null}`
	sbTags          = `"TAGS":[` + sbTagT1 + `,` + sbTagT2 + `]`

	sbDupInstance = `"instance":{"key":["c1"],"properties":{"id":"c1"},"provenance":null}`
	sbRootDup     = `{"type":1,"key":["c1"],` + sbDupInstance + `,"conflict":{"type":1,"key":["c1"]}}`
	sbTagDup      = `{"type":6,"key":["t1"],"instance":{"key":["t1"],"properties":{"code":"t1"},"provenance":null},"conflict":{"type":6,"key":["t1"]},"parent_type":3,"parent_key":["o1"],"relation":"TAGS"}`
	sbDups        = `"duplicates":[`

	sbEmpty      = `{"source_type":4,"source_key":["p2"],"relation":"CLIENTS","target_type":1,"target_key":null,"required":true,"reason":"empty"}`
	sbAbsent     = `{"source_type":4,"source_key":["p2"],"relation":"EMPLOYER","target_type":1,"target_key":null,"required":true,"reason":"absent"}`
	sbKnowsLost  = `{"source_type":4,"source_key":["p2"],"relation":"KNOWS","target_type":4,"target_key":["p8"],"required":false,"reason":"target_missing","properties":{"note":"m"}}`
	sbMentorLost = `{"source_type":4,"source_key":["p2"],"relation":"MENTOR","target_type":4,"target_key":["p9"],"required":false,"reason":"target_missing"}`
	sbUnresolved = `"unresolved":[`
)

// singleBreakDoc marshals a graph that holds each record kind: p1 has an edge and p2 an unresolved record
// under each of four associations, o1 holds composed children, and c1 has a duplicate.
func singleBreakDoc(t *testing.T) (schema.Schema, string) {
	t.Helper()
	s := loadSchema(t, "sb")
	v := instance.NewValidator(s)
	g := graph.New(s)
	add := func(typ string, props map[string]any) {
		vi, err := v.ValidateOne(t.Context(), typ, instance.RawInstance{Properties: props})
		require.NoError(t, err, typ)
		if err := g.Add(t.Context(), vi); !errors.Is(err, graph.E_DUPLICATE_PK) {
			require.NoError(t, err)
		}
	}
	add("Company", map[string]any{"id": "c1"})
	add("Company", map[string]any{"id": "c2"})
	add("Company", map[string]any{"id": "c1"})
	add("Person", map[string]any{
		"id": "p1", "age": 30,
		"employer": map[string]any{"_target_id": "c1", "since": 1999},
		"mentor":   map[string]any{"_target_id": "p2"},
		"clients":  []any{map[string]any{"_target_id": "c1"}, map[string]any{"_target_id": "c2"}},
		"knows":    []any{map[string]any{"_target_id": "p2", "note": "n"}},
	})
	add("Person", map[string]any{
		"id": "p2", "clients": []any{},
		"mentor": map[string]any{"_target_id": "p9"},
		"knows":  []any{map[string]any{"_target_id": "p8", "note": "m"}},
	})
	add("Order", map[string]any{
		"id":    "o1",
		"tags":  []any{map[string]any{"code": "t1"}, map[string]any{"code": "t2"}},
		"lines": []any{map[string]any{"note": "a"}, map[string]any{"note": "b"}},
		"seal":  []any{map[string]any{"code": "s1"}},
		"box":   []any{map[string]any{"n": 1, "box": []any{map[string]any{"n": 2}}}},
	})
	data := mustMarshal(t, g.Snapshot())
	doc := string(data)
	require.Contains(t, doc, sbTypes)
	return s, doc
}

// sbLost is a target_missing record of the root at source.
func sbLost(source, relation string, targetRow int, targetKey, props string) string {
	sourceRow := 4
	if source == "o1" {
		sourceRow = 3
	}
	return fmt.Sprintf(`{"source_type":%d,"source_key":[%q],"relation":%q,"target_type":%d,"target_key":%s,"required":false,"reason":"target_missing","properties":%s}`,
		sourceRow, source, relation, targetRow, targetKey, props)
}

func sbRecord(source, relation, reason string) string {
	target := 1
	if relation == "MENTOR" || relation == "KNOWS" {
		target = 4
	}
	return fmt.Sprintf(`{"source_type":4,"source_key":[%q],"relation":%q,"target_type":%d,"target_key":null,"required":true,"reason":%q}`,
		source, relation, target, reason)
}

func failureCount(res diagnostic.Result) int { return len(slices.Collect(res.Errors())) }

func mustTypeID(t *testing.T, s schema.Schema, typeName string) schema.TypeID {
	t.Helper()
	typ, ok := s.Type(typeName)
	require.True(t, ok, "type %q not found", typeName)
	return typ.ID()
}

func mustValidInstance(t *testing.T, s schema.Schema, typeName string, pk []any, props map[string]any) instance.ValidInstance {
	t.Helper()
	return schematest.Valid(t, s, typeName, keyedProps(t, s, typeName, pk, props))
}

// edgeInput returns relName's input field and the target object naming key, with edgeProps beside the foreign
// key.
func edgeInput(t *testing.T, s schema.Schema, typeName, relName string, key []any, edgeProps map[string]any) (string, map[string]any) {
	t.Helper()
	typ, ok := s.Type(typeName)
	require.True(t, ok, "Type %q not found in schema", typeName)
	rel, ok := typ.Relation(relName)
	require.True(t, ok, "Type %q declares no relation %q", typeName, relName)
	target, ok := s.TypeByID(rel.TargetID())
	require.True(t, ok, "relation %q targets no type", relName)
	obj := make(map[string]any, len(key)+len(edgeProps))
	maps.Copy(obj, edgeProps)
	i := 0
	for pk := range target.PrimaryKeys() {
		obj["_target_"+pk.Name()] = key[i]
		i++
	}
	return rel.FieldName(), obj
}

func mustValidInstanceWithEdge(t *testing.T, s schema.Schema, typeName string, pk []any, props map[string]any, relName string, targetKeys [][]any) instance.ValidInstance { //nolint:unparam // test helper kept general
	t.Helper()
	data := keyedProps(t, s, typeName, pk, props)
	field, obj := edgeInput(t, s, typeName, relName, targetKeys[0], nil)
	data[field] = obj
	return schematest.Valid(t, s, typeName, data)
}

// keyedProps adds each key property pk states and props does not, so a fixture holds its key as a validated
// instance does.
func keyedProps(t *testing.T, s schema.Schema, typeName string, pk []any, props map[string]any) map[string]any {
	t.Helper()
	typ, ok := s.Type(typeName)
	require.True(t, ok, "Type %q not found in schema", typeName)
	out := make(map[string]any, len(props)+len(pk))
	maps.Copy(out, props)
	i := 0
	for p := range typ.PrimaryKeys() {
		if _, stated := out[p.Name()]; !stated && i < len(pk) {
			out[p.Name()] = pk[i]
		}
		i++
	}
	return out
}

func buildSnapshot(t *testing.T, s schema.Schema, instances ...instance.ValidInstance) graph.Snapshot {
	t.Helper()
	return snapshottest.BuildSnapshot(t, s, instances...)
}

// storedNullDoc returns a document whose T holds s and n and an edge to U carrying w, each of which a test
// spells null.
func storedNullDoc(t *testing.T) (schema.Schema, string) {
	t.Helper()
	s := loadSchema(t, "sn")
	doc := readerDoc(t, s,
		map[string]any{"$type": "U", "id": "u1"},
		map[string]any{"$type": "T", "id": "t1", "s": "x", "n": int64(7), "to_u": map[string]any{"_target_id": "u1", "w": "y"}},
	)
	return s, doc
}

// unnameableFixture returns the entry schema, the deep schema and the identity of each Beacon. The entry
// reaches deep's Beacon only through base, and declares a Beacon of other properties.
func unnameableFixture(t *testing.T) (s, deep schema.Schema, entryBeacon, deepBeacon schema.TypeID) {
	t.Helper()
	s = loadSources(t, "unnameable")
	base, ok := s.ImportByAlias("base")
	require.True(t, ok, "import alias base did not resolve")
	require.False(t, base.Schema().IsZero(), "import alias base did not resolve")
	imp, ok := base.Schema().ImportByAlias("deep")
	require.True(t, ok, "import alias deep did not resolve")
	require.False(t, imp.Schema().IsZero(), "import alias deep did not resolve")
	deep = imp.Schema()
	deepBeacon = mustTypeID(t, deep, "Beacon")
	_, addressable := schema.AddressableTag(s, deepBeacon)
	require.False(t, addressable, "fixture is vacuous: the entry schema can name deep.Beacon")
	return s, deep, mustTypeID(t, s, "Beacon"), deepBeacon
}

func malformedMessages(result diagnostic.Result) []string {
	var out []string
	for issue := range result.Issues() {
		if issue.Code() == snapshot.E_SNAPSHOT_MALFORMED {
			out = append(out, issue.Message())
		}
	}
	return out
}

// sectionRange returns the bytes of one top-level section, from the comma before its key through the end of
// its value. It relies on the fixed key order and fails when that moves.
func sectionRange(t *testing.T, data []byte, key string) (int, int) {
	t.Helper()
	start := bytes.Index(data, []byte(fmt.Sprintf(`,%q:`, key)))
	require.GreaterOrEqual(t, start, 0, "no %s section in %s", key, data)
	if key == "instances" {
		end := bytes.Index(data, []byte(`,"diagnostics":`))
		require.Greater(t, end, start, "diagnostics does not follow instances in %s", data)
		return start, end
	}
	require.Equal(t, "diagnostics", key)
	require.True(t, bytes.HasSuffix(data, []byte("}")))
	return start, len(data) - 1
}

// dropSection splices out one top-level section, since a map round trip loses the key order.
func dropSection(t *testing.T, data []byte, key string) []byte {
	t.Helper()
	start, end := sectionRange(t, data, key)
	return slices.Concat(data[:start], data[end:])
}

func nullSection(t *testing.T, data []byte, key string) []byte {
	t.Helper()
	start, end := sectionRange(t, data, key)
	return slices.Concat(data[:start], []byte(fmt.Sprintf(`,%q:null`, key)), data[end:])
}

// textDocument is one Note whose metadata value, key, id, body and list element are placeholders an edit
// replaces.
func textDocument(t *testing.T) (string, schema.Schema) {
	t.Helper()
	s := loadSchema(t, "text")
	note, ok := s.Type("Note")
	require.True(t, ok)
	doc := string(snappartstest.Document(t, s, snapparts.Parts{Instances: []snapparts.Instance{{
		TypeID: note.ID(), PrimaryKey: immutable.WrapKey([]any{"KEY"}),
		Properties: immutable.WrapProperties(map[string]any{"id": "KEY", "body": "BODY", "tags": []any{"ELEMENT"}}),
	}}}))
	return string(rehashDocument(t, []byte(editOnce(t, doc, `"features":[]`, `"features":[],"metadata":{"run":"META"}`)))), s
}

var wholeDocumentReaders = []struct {
	name string
	read func(t *testing.T, doc []byte, s schema.Schema) diagnostic.Result
}{
	{"Load", func(t *testing.T, doc []byte, s schema.Schema) diagnostic.Result {
		t.Helper()
		_, res := loadIssues(t, doc, s)
		return res
	}},
	{"Verify", func(t *testing.T, doc []byte, s schema.Schema) diagnostic.Result {
		t.Helper()
		return verifyIssues(t, doc, s)
	}},
	{"Info", func(t *testing.T, doc []byte, _ schema.Schema) diagnostic.Result {
		t.Helper()
		_, res := statIssues(t, doc)
		return res
	}},
	{"UpdateMetadata", func(t *testing.T, doc []byte, _ schema.Schema) diagnostic.Result {
		t.Helper()
		_, res := updateIssues(t, doc, replaceMetadata(map[string]string{"k": "v"}))
		return res
	}},
}

var headerReaders = []struct {
	name string
	read func(t *testing.T, doc []byte) (*snapshot.Header, diagnostic.Result)
}{
	{"ReadHeader", func(t *testing.T, doc []byte) (*snapshot.Header, diagnostic.Result) {
		t.Helper()
		return headerIssues(t, strings.NewReader(string(doc)))
	}},
	{"ScanDir", func(t *testing.T, doc []byte) (*snapshot.Header, diagnostic.Result) {
		t.Helper()
		dir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dir, "doc.ys"), doc, 0o600))
		entries, err := collectScanDir(t, t.Context(), dir)
		require.NoError(t, err)
		require.Len(t, entries, 1)
		return entries[0].Header, diagnostictest.Failures(t, entries[0].Err)
	}},
}

const (
	lowerUUID      = "123e4567-e89b-12d3-a456-426614174000"
	upperUUID      = "123E4567-E89B-12D3-A456-426614174000"
	canonicalStamp = "2020-01-02T03:04:05Z"
	rawStamp       = "2020-01-02T03:04:05+00:00"
)

func wireTypeTable(t *testing.T, data []byte) []struct {
	Schema string `json:"schema"`
	Name   string `json:"name"`
} {
	t.Helper()
	var doc struct {
		Types []struct {
			Schema string `json:"schema"`
			Name   string `json:"name"`
		} `json:"types"`
	}
	require.NoError(t, json.Unmarshal(data, &doc))
	return doc.Types
}

// duplicateOfAComposingRoot builds a Parent holding Child c1, and a duplicate of that Parent.
func duplicateOfAComposingRoot(t *testing.T) graph.Snapshot {
	t.Helper()
	ctx := t.Context()
	s := loadSchema(t, "test_comp")

	g := graph.New(s)
	require.NoError(t, g.Add(ctx, schematest.Valid(t, s, "Parent", map[string]any{
		"id": "p1", "name": "Root",
		"children": []any{map[string]any{"id": "c1", "value": "first"}},
	})))
	require.Error(t, g.Add(ctx, mustValidInstance(t, s, "Parent", []any{"p1"}, map[string]any{"name": "Again"})))

	snap := g.Snapshot()
	require.Len(t, slices.Collect(snap.Duplicates()), 1)
	return snap
}

func v3Doc(t *testing.T) []byte {
	t.Helper()
	data := mustMarshal(t, duplicateOfAComposingRoot(t))
	return data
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

//go:embed testdata/schemas
var schemaFiles embed.FS

// schemaText returns testdata/schemas/<name>.yammm.
func schemaText(name string) string {
	return string(yammmtest.Must(schemaFiles.ReadFile("testdata/schemas/" + name + ".yammm")))
}

func loadSchema(tb testing.TB, name string) schema.Schema {
	tb.Helper()
	s, err := schema.LoadString(tb.Context(), schemaText(name), name+".yammm")
	require.NoError(tb, err)
	return s
}

// loadSources loads entry.yammm of testdata/schemas/<dir>, which imports base.yammm, which imports deep.yammm.
func loadSources(t *testing.T, dir string) schema.Schema {
	t.Helper()
	sources := map[string][]byte{}
	for _, name := range []string{"entry", "base", "deep"} {
		sources[name+".yammm"] = []byte(schemaText(dir + "/" + name))
	}
	s, err := schema.LoadSourcesWithEntry(t.Context(), sources, "entry.yammm", schema.WithSourcesOnly(true), schema.WithModuleRoot("."))
	require.NoError(t, err)
	return s
}

// loadIssues returns the snapshot and every issue, a warning included.
func loadIssues[D string | []byte](t *testing.T, doc D, s schema.Schema, opts ...snapshot.Option) (graph.Snapshot, diagnostic.Result) {
	t.Helper()
	return diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (graph.Snapshot, error) {
		return snapshot.Unmarshal(t.Context(), []byte(doc), s, append([]snapshot.Option{snapshot.WithWarnings(warn)}, opts...)...)
	})
}

func verifyIssues[D string | []byte](t *testing.T, doc D, s schema.Schema, opts ...snapshot.Option) diagnostic.Result {
	t.Helper()
	return diagnostictest.CaptureErr(t, func(warn func(diagnostic.Issue)) error {
		return snapshot.Verify(t.Context(), []byte(doc), s, append([]snapshot.Option{snapshot.WithWarnings(warn)}, opts...)...)
	})
}

func statIssues[D string | []byte](t *testing.T, doc D) (*snapshot.Info, diagnostic.Result) {
	t.Helper()
	return diagnostictest.Issues(t, func() (*snapshot.Info, error) { return snapshot.Stat(t.Context(), []byte(doc)) })
}

func headerIssues(t *testing.T, r io.Reader) (*snapshot.Header, diagnostic.Result) {
	t.Helper()
	return diagnostictest.Issues(t, func() (*snapshot.Header, error) { return snapshot.ReadHeader(t.Context(), r) })
}

func updateIssues[D string | []byte](t *testing.T, doc D, edit func(map[string]string) error) ([]byte, diagnostic.Result) {
	t.Helper()
	return diagnostictest.Issues(t, func() ([]byte, error) { return snapshot.UpdateMetadata(t.Context(), []byte(doc), edit) })
}

func mustMarshal(t *testing.T, snap graph.Snapshot, opts ...snapshot.Option) []byte {
	t.Helper()
	data, err := snapshot.Marshal(t.Context(), snap, opts...)
	require.NoError(t, err)
	return data
}

// replaceMetadata returns an edit for [snapshot.UpdateMetadata] that replaces the whole metadata with want.
func replaceMetadata(want map[string]string) func(meta map[string]string) error {
	return func(meta map[string]string) error {
		clear(meta)
		maps.Copy(meta, want)
		return nil
	}
}
