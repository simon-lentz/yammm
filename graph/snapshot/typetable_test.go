package snapshot_test

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/graph/snapshot"
	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/internal/schematest"
	"github.com/simon-lentz/yammm/internal/snapparts"
	"github.com/simon-lentz/yammm/internal/snappartstest"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/schema"
)

// Each part is 40 bytes of ASCII, past the 32 bytes a message repeats.
var (
	lidSchemaName = strings.Repeat("s", 40)
	lidOwnerName  = "Owner" + strings.Repeat("o", 35)
	lidPartName   = "Part" + strings.Repeat("p", 36)
	lidRelation   = "PARTS" + strings.Repeat("r", 35)
	lidReason     = "target_missing" + strings.Repeat("x", 26)
)

// lidCut is the message form of an ASCII text longer than 32 bytes.
func lidCut(s string) string {
	return s[:32] + "… (" + strconv.Itoa(len(s)) + " bytes)"
}

// lidInfoDoc is a document whose types table holds two rows no schema resolves, Owner at row 0 and Part at
// row 1, under one long schema name.
func lidInfoDoc(instances, duplicates, unresolved string) []byte {
	return fmt.Appendf(nil,
		`{"yammm_snapshot":{"version":4,"schema_name":"lid","schema_source":"test://lid.yammm","schema_hash":"sha256:00","schema_hash_algorithm":%d,"integrity_hash":"","features":[]},"types":[{"schema":%q,"name":%q},{"schema":%q,"name":%q}],"instances":[%s],"diagnostics":{"duplicates":[%s],"unresolved":[%s]}}`,
		schema.StructuralHashVersion,
		lidSchemaName, lidOwnerName, lidSchemaName, lidPartName, instances, duplicates, unresolved)
}

// lidRequire also fails when a message repeats a long part whole.
func lidRequire(t *testing.T, res diagnostic.Result, code diagnostic.Code, want string) {
	t.Helper()
	found := false
	for issue := range res.Issues() {
		msg := issue.Message()
		for _, whole := range []string{lidSchemaName, lidOwnerName, lidPartName, lidRelation, lidReason} {
			assert.NotContains(t, msg, whole, "%s", issue.Code())
		}
		if issue.Code() == code && msg == want {
			found = true
		}
	}
	assert.True(t, found, "no %s issue reads\n  %s\nin\n%s", code, want, res)
}

func TestStat_AWrittenTypeIdentityIsCutByItsParts(t *testing.T) {
	owner := lidCut(lidSchemaName) + "#" + lidCut(lidOwnerName)
	part := lidCut(lidSchemaName) + "#" + lidCut(lidPartName)
	rootA := `{"type":0,"items":[{"key":["a"],"properties":{},"provenance":null}]}`
	tests := []struct {
		name                              string
		instances, duplicates, unresolved string
		code                              diagnostic.Code
		want                              string
	}{
		{
			name:      "two groups of one row",
			instances: `{"type":0,"items":[]},{"type":0,"items":[]}`,
			code:      snapshot.E_SNAPSHOT_MALFORMED,
			want:      "instances entries 0 and 1 both reference types-table row 0 (" + owner + ")",
		},
		{
			name:      "root stating another row",
			instances: `{"type":0,"items":[{"key":["a"],"type":1,"properties":{},"provenance":null}]}`,
			code:      snapshot.E_SNAPSHOT_TYPE_MISMATCH,
			want:      `root instance ["a"] declares type row 1 (` + part + `) inside the section entry of row 0 (` + owner + `)`,
		},
		{
			name:      "root stating a row past the table",
			instances: `{"type":0,"items":[{"key":["a"],"type":9,"properties":{},"provenance":null}]}`,
			code:      snapshot.E_SNAPSHOT_TYPE_MISMATCH,
			want:      `root instance ["a"] declares type row 9 (types[9]) inside the section entry of row 0 (` + owner + `)`,
		},
		{
			name:      "two roots at one key",
			instances: `{"type":0,"items":[{"key":["a"],"properties":{},"provenance":null},{"key":["a"],"properties":{},"provenance":null}]}`,
			code:      graph.E_DUPLICATE_PK,
			want:      `duplicate primary key ["a"] for type ` + diagnostic.QuoteValue(lidSchemaName) + "#" + diagnostic.QuoteValue(lidOwnerName),
		},
		{
			name:      "composed child with edges",
			instances: `{"type":0,"items":[{"key":["a"],"properties":{},"composed":{"PARTS":[{"key":["x"],"type":1,"properties":{},"edges":{"E":[{"target_type":0,"target_key":["a"],"properties":{}}]},"provenance":null}]},"provenance":null}]}`,
			code:      snapshot.E_SNAPSHOT_INVALID_COMPOSED,
			want:      "composed child " + part + " has edges (composed children must not carry edges)",
		},
		{
			name:      "stored key component not a scalar",
			instances: `{"type":0,"items":[{"key":[["a"]],"properties":{},"provenance":null}]}`,
			code:      snapshot.E_SNAPSHOT_MALFORMED,
			want:      `instance of ` + owner + ` stores key [["a"]], whose component 0 is not a scalar graph.ParseKey reads back`,
		},
		{
			name:       "duplicate instance stating another row",
			instances:  rootA,
			duplicates: `{"type":0,"key":["a"],"instance":{"key":["a"],"type":1,"properties":{},"provenance":null},"conflict":{"type":0,"key":["a"]}}`,
			code:       snapshot.E_SNAPSHOT_TYPE_MISMATCH,
			want:       `duplicate instance ` + owner + `[["a"]] declares type row 1 (` + part + `) but its record states row 0 (` + owner + `)`,
		},
		{
			name:       "duplicate whose conflict is absent",
			duplicates: `{"type":0,"key":["z"],"instance":{"key":["z"],"properties":{},"provenance":null},"conflict":{"type":0,"key":["z"]}}`,
			code:       snapshot.E_SNAPSHOT_DANGLING_REFERENCE,
			want:       `duplicate conflict ` + owner + `[["z"]] names no root instance`,
		},
		{
			name:       "unresolved record whose source is absent",
			unresolved: `{"source_type":0,"source_key":["nope"],"relation":"R","target_type":1,"target_key":["t"],"required":false,"reason":"target_missing"}`,
			code:       snapshot.E_SNAPSHOT_DANGLING_REFERENCE,
			want:       `unresolved edge source ` + owner + `[["nope"]] names no root instance`,
		},
		{
			name:      "edge target key component not a scalar",
			instances: fmt.Sprintf(`{"type":0,"items":[{"key":["a"],"properties":{},"edges":{%q:[{"target_type":1,"target_key":[["t"]],"properties":{}}]},"provenance":null}]}`, lidRelation),
			code:      snapshot.E_SNAPSHOT_MALFORMED,
			want:      `edge 0 of ["a"] under "` + lidRelation[:32] + `"… (40 bytes) carries target key [["t"]], whose component 0 is not a scalar graph.ParseKey reads back`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, res := statIssues(t, lidInfoDoc(tt.instances, tt.duplicates, tt.unresolved))
			lidRequire(t, res, tt.code, tt.want)
		})
	}
}

func TestLoad_AnUndocumentedReasonIsCut(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "lid")
	doc := fmt.Appendf(nil,
		`{"yammm_snapshot":{"version":4,"schema_name":"lid","schema_source":"test://lid.yammm","schema_hash":%q,"schema_hash_algorithm":%d,"integrity_hash":"","features":[]},"types":[{"schema":"lid","name":"Company"},{"schema":"lid","name":"Person"}],"instances":[{"type":0,"items":[{"key":["c1"],"properties":{"id":"c1"},"provenance":null}]},{"type":1,"items":[{"key":["p1"],"properties":{"id":"p1"},"edges":{"EMPLOYER":[{"target_type":0,"target_key":["c1"],"properties":{}}]},"provenance":null}]}],"diagnostics":{"duplicates":[],"unresolved":[{"source_type":1,"source_key":["p1"],"relation":"EMPLOYER","target_type":0,"target_key":null,"required":true,"reason":%q}]}}`,
		schema.StructuralHash(s), schema.StructuralHashVersion, lidReason)
	for _, opts := range [][]snapshot.Option{nil, {snapshot.WithRevalidation(diagnostic.Warning)}} {
		_, res := loadIssues(t, doc, s, opts...)
		lidRequire(t, res, snapshot.E_SNAPSHOT_MALFORMED,
			`unresolved record 0 states reason "`+lidReason[:32]+`"… (40 bytes), which is not one of target_missing, absent or empty`)
	}
}

func TestLoad_ADeclaredAssociationNameIsWhole(t *testing.T) {
	declared := "EMPLOYER_" + strings.Repeat("E", 31)
	s, err := schema.LoadString(t.Context(), strings.Replace(schemaText("lid"), "EMPLOYER", declared, 1), "lid.yammm")
	require.NoError(t, err)
	doc := func(targetKey string) []byte {
		return fmt.Appendf(nil,
			`{"yammm_snapshot":{"version":4,"schema_name":"lid","schema_source":"test://lid.yammm","schema_hash":%q,"schema_hash_algorithm":%d,"integrity_hash":"","features":[]},"types":[{"schema":"lid","name":"Company"},{"schema":"lid","name":"Person"}],"instances":[{"type":0,"items":[{"key":["c1"],"properties":{"id":"c1"},"provenance":null}]},{"type":1,"items":[{"key":["p1"],"properties":{"id":"p1"},"edges":{%q:[{"target_type":0,"target_key":%s,"properties":{}}]},"provenance":null}]}],"diagnostics":{"duplicates":[],"unresolved":[]}}`,
			schema.StructuralHash(s), schema.StructuralHashVersion, declared, targetKey)
	}
	for _, tt := range []struct {
		name, targetKey, want string
	}{
		{"a target key of another arity", `["c1","x"]`, `edge 0 of lid#Person[["p1"]] under "` + declared + `" carries a 2-part target key; the target declares 1`},
		{"a target key component that is not a scalar", `[["c1"]]`, `edge 0 of ["p1"] under "` + declared + `" carries target key [["c1"]], whose component 0 is not a scalar graph.ParseKey reads back`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, res := loadIssues(t, doc(tt.targetKey), s)
			assert.Contains(t, malformedMessages(res), tt.want)
		})
	}
}

func TestDecode_UnresolvedDuplicateRowDoesNotNameRowZero(t *testing.T) {
	t.Parallel()
	s, data := attWireFixture(t)
	edited := editOnce(t, data, `"duplicates":[]`, `"duplicates":[{"type":null,"key":["x"],`+
		`"instance":{"key":["x"],"properties":{},"edges":{"NOPE":[{"target_type":0,"target_key":["x"],"properties":{}}]},"provenance":null},`+
		`"conflict":{"type":0,"key":["x"]}}]`)
	_, res := loadIssues(t, edited, s, snapshot.WithIntegrityCheck(false))
	issues := slices.DeleteFunc(slices.Collect(res.Issues()), func(i diagnostic.Issue) bool { return i.Code() != snapshot.E_SNAPSHOT_EDGES_ON_DUPLICATE })
	require.Len(t, issues, 1, "%s", res)
	assert.Contains(t, issues[0].Message(), "(no types-table row)")
	for _, d := range issues[0].Details() {
		assert.NotEqual(t, diagnostic.DetailKeyType, d.Key, d.Value)
	}
}

func TestDecode_ARepeatedUnknownRowIsUnknownOnce(t *testing.T) {
	t.Parallel()
	s, data := attWireFixture(t)
	const row, gone = `{"schema":"attwire","name":"Thing"}`, `{"schema":"attwire","name":"Gone"}`
	for surface, res := range readBoth(t, s, editOnce(t, string(data), row, row+","+gone+","+gone)) {
		counts := issueCodes(res)
		assert.Equal(t, 1, counts[snapshot.E_SNAPSHOT_MALFORMED], "%s: %s", surface, res)
		assert.Equal(t, 1, counts[snapshot.E_SNAPSHOT_UNKNOWN_TYPE], "%s: %s", surface, res)
	}
}

// Two loads of identical text under two module roots have one StructuralHash and different type identities.
func loadUnderModuleRoot(t *testing.T, moduleRoot string) schema.Schema {
	t.Helper()
	s, err := schema.LoadSourcesWithEntry(t.Context(),
		map[string][]byte{"geo.yammm": []byte(schemaText("geo"))}, "geo.yammm", schema.WithModuleRoot(moduleRoot))
	require.NoError(t, err, moduleRoot)
	return s
}

// The identities do not depend on the process.
func loadUnderSyntheticRoot(t *testing.T, root string) schema.Schema {
	t.Helper()
	s, err := schema.LoadSourcesWithEntry(t.Context(),
		map[string][]byte{"geo.yammm": []byte(schemaText("geo"))}, "geo.yammm",
		schema.WithSourcesOnly(true), schema.WithSyntheticRoot(root))
	require.NoError(t, err, root)
	return s
}

func marshalCounty(t *testing.T, s schema.Schema) []byte {
	t.Helper()
	county, ok := s.Type("County")
	require.True(t, ok, "fixture is missing County")
	id := county.ID()
	built := snappartstest.Loaded(t, s, snapparts.Parts{
		Types: []schema.TypeID{id},
		Instances: []snapparts.Instance{
			{
				TypeID:     id,
				PrimaryKey: immutable.WrapKey([]any{"01001"}),
				Properties: immutable.WrapProperties(map[string]any{"fips": "01001", "name": "Autauga"}),
			},
		},
	})
	data := mustMarshal(t, built)
	return data
}

func headerOf(t *testing.T, data []byte) *snapshot.Header {
	t.Helper()
	header, err := snapshot.ReadHeader(t.Context(), bytes.NewReader(data))
	require.NoError(t, err)
	return header
}

func mustBind(t *testing.T, data []byte, s schema.Schema, what string) {
	t.Helper()
	require.True(t, headerOf(t, data).SchemaHashMatches(s), "%s: the header does not classify the document as current", what)
	loaded, err := snapshot.Unmarshal(t.Context(), data, s)
	require.NoError(t, err, what)
	require.False(t, loaded.IsZero(), "%s: expected a loaded snapshot", what)
}

// StructuralHash excludes source paths, so a table keyed by path would leave every row unbindable under a
// matching hash.
func TestTypeTable_PathMoveDoesNotUnbindRows(t *testing.T) {
	t.Parallel()

	written := loadUnderModuleRoot(t, "/project")
	read := loadUnderModuleRoot(t, "/elsewhere")
	mustBind(t, marshalCounty(t, written), read, "a schema loaded from another directory")
}

func TestSyntheticRoot_SnapshotReadsBackFromAnotherWorkingDirectory(t *testing.T) {
	// t.Chdir forbids t.Parallel.
	written := loadUnderSyntheticRoot(t, "embedded://app")
	data := marshalCounty(t, written)

	t.Chdir(t.TempDir())

	mustBind(t, data, loadUnderSyntheticRoot(t, "embedded://app"), "the synthetic root from another working directory")

	// A "." module root resolves against the working directory, so every type has another source path here.
	mustBind(t, data, loadUnderModuleRoot(t, "."), "a cwd-derived load")
}

const layoutEntry = `schema "app"

import "lib/item" as x

type Item {
	id String primary
	--> HOLDS (_:one) x.Item
}
`

const layoutLib = `schema "lib"

type Item {
	id String primary
	--> NEXT (_:one) Item
}
`

// Moving the entry file moves its source path past the library's while both texts and schema names stay. Both
// schemas declare Item, so only the schema name tells their identities apart.
func loadLayout(t *testing.T, entryPath string) schema.Schema {
	t.Helper()
	s, err := schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{
		entryPath:        []byte(layoutEntry),
		"lib/item.yammm": []byte(layoutLib),
	}, entryPath, schema.WithSourcesOnly(true), schema.WithModuleRoot("/project"))
	require.NoError(t, err, entryPath)
	return s
}

// Keys resolve on the host, so the library's path is read from the closure.
func entryAfterLibrary(t *testing.T, s schema.Schema) bool {
	t.Helper()
	for member := range s.Closure() {
		if member.Name() == "lib" {
			return s.SourceID().String() > member.SourceID().String()
		}
	}
	require.Fail(t, "the closure holds no schema lib")
	return false
}

// layoutGraph has each schema's type source one edge, one unresolved record and one duplicate.
func layoutGraph(t *testing.T, s schema.Schema) graph.Snapshot {
	t.Helper()
	g := graph.New(s)
	target := func(key string) map[string]any { return map[string]any{"_target_id": key} }
	adds := []struct {
		typeName string
		props    map[string]any
	}{
		{"Item", map[string]any{"id": "k", "holds": target("k")}},
		{"Item", map[string]any{"id": "k", "holds": target("k")}},
		{"Item", map[string]any{"id": "a2", "holds": target("gone")}},
		{"x.Item", map[string]any{"id": "k", "next": target("gone")}},
		{"x.Item", map[string]any{"id": "k", "next": target("gone")}},
		{"x.Item", map[string]any{"id": "j", "next": target("k")}},
	}
	for _, add := range adds {
		err := g.Add(t.Context(), schematest.Valid(t, s, add.typeName, add.props))
		if !errors.Is(err, graph.E_DUPLICATE_PK) {
			require.NoError(t, err, "%s %v", add.typeName, add.props["id"])
		}
	}
	return g.Snapshot()
}

func typeNames(snap graph.Snapshot) []string {
	var names []string
	for _, id := range snap.Types() {
		names = append(names, schema.TagForm(snap.Schema(), id))
	}
	return names
}

func edgeSources(snap graph.Snapshot) []string {
	var names []string
	for e := range snap.Edges() {
		names = append(names, schema.TagForm(snap.Schema(), e.Source().TypeID()))
	}
	return names
}

// A document's bytes follow the schema names, not the source paths.
func TestMarshal_ClosureLayoutDoesNotMoveBytes(t *testing.T) {
	t.Parallel()

	atRoot, inDir := loadLayout(t, "main.yammm"), loadLayout(t, "a/main.yammm")
	require.NotEqual(t, entryAfterLibrary(t, inDir), entryAfterLibrary(t, atRoot), "fixture is vacuous: the two layouts order the entry and the library alike")
	a, b := layoutGraph(t, atRoot), layoutGraph(t, inDir)
	require.Len(t, slices.Collect(a.Edges()), 2)
	require.Len(t, slices.Collect(a.Unresolved()), 2)
	require.Len(t, slices.Collect(a.Duplicates()), 2)
	assert.Equal(t, typeNames(a), typeNames(b), "Types")
	assert.Equal(t, edgeSources(a), edgeSources(b), "Edges")
	ab := mustMarshal(t, a)
	bb := mustMarshal(t, b)
	assert.Equal(t, bb, ab)
}

// longNamedSchema declares one type whose name is longer than a value a message shows whole.
func longNamedSchema(t *testing.T, typeName string) schema.Schema {
	t.Helper()
	s, err := schema.LoadString(t.Context(), fmt.Sprintf(`schema "test"

type %s {
	id String primary
}
`, typeName), "long_named.yammm")
	require.NoError(t, err)
	return s
}

func TestReaders_ARepeatedTypesRowIsShownWholeOnlyWhereASchemaDeclaresIt(t *testing.T) {
	t.Parallel()
	declared, undeclared := "Account"+strings.Repeat("Ledger", 6), "Unknown"+strings.Repeat("Ledger", 6)
	s := longNamedSchema(t, declared)
	data := mustMarshal(t, buildSnapshot(t, s, mustValidInstance(t, s, declared, []any{"a1"}, map[string]any{"id": "a1"})))
	rowOf := func(name string) string { return `{"schema":"test","name":"` + name + `"}` }
	const repeated = "types table rows 0 and 1 carry one identity test#"

	once := map[diagnostic.Code]int{snapshot.E_SNAPSHOT_MALFORMED: 1}
	for name, bound := range map[string]struct {
		text  string
		codes map[diagnostic.Code]int
	}{
		declared:   {declared, once},
		undeclared: {undeclared[:32] + "… (43 bytes)", map[diagnostic.Code]int{snapshot.E_SNAPSHOT_MALFORMED: 1, snapshot.E_SNAPSHOT_UNKNOWN_TYPE: 1}},
	} {
		doc := editOnce(t, data, `"types":[`+rowOf(declared)+`]`, `"types":[`+rowOf(name)+`,`+rowOf(name)+`]`)
		_, load := loadIssues(t, doc, s, snapshot.WithIntegrityCheck(false))
		_, stat := statIssues(t, doc)
		_, header := headerIssues(t, bytes.NewReader(doc))
		_, update := updateIssues(t, doc, yammmtest.ReplaceMetadata(map[string]string{"k": "v"}))
		cut := name[:32] + "… (43 bytes)"
		for surface, c := range map[string]struct {
			res   diagnostic.Result
			want  string
			codes map[diagnostic.Code]int
		}{
			"Load":           {load, bound.text, bound.codes},
			"Verify":         {verifyIssues(t, doc, s, snapshot.WithIntegrityCheck(false)), bound.text, bound.codes},
			"Stat":           {stat, cut, once},
			"ReadHeader":     {header, cut, once},
			"UpdateMetadata": {update, cut, once},
		} {
			assert.Equal(t, c.codes, issueCodes(c.res), "%s, %s: %s", surface, name, c.res)
			assert.Contains(t, malformedMessages(c.res), repeated+c.want, "%s, %s", surface, name)
		}
	}
}

// Dropping the group would keep the byte fixpoint, because both generations would drop it.
func TestMarshal_WritesAnEmptyGroupForATypeWithNoInstance(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "copies")
	company, zone := mustTypeID(t, s, "Company"), mustTypeID(t, s, "Zone")
	for name, c := range map[string]struct {
		instances []snapparts.Instance
		group     string
		types     []schema.TypeID
	}{
		"alone": {nil, `"instances":[{"type":0,"items":[]}]`, []schema.TypeID{company}},
		"beside a root of a type the parts do not list": {
			[]snapparts.Instance{{
				TypeID:     zone,
				PrimaryKey: immutable.WrapKey([]any{"z1"}),
				Properties: immutable.WrapProperties(map[string]any{"id": "z1"}),
			}},
			`"instances":[{"type":0,"items":[]},{"type":1,"items":[{`,
			[]schema.TypeID{company, zone},
		},
	} {
		first := mustMarshal(t, snappartstest.Loaded(t, s, snapparts.Parts{Types: []schema.TypeID{company}, Instances: c.instances}))
		require.Contains(t, string(first), c.group, name)
		loaded, err := snapshot.Unmarshal(t.Context(), first, s)
		require.NoError(t, err, name)
		assert.Equal(t, c.types, loaded.Types(), name)
		assert.Equal(t, string(first), string(mustMarshal(t, loaded)), name)
	}
}

// Two types can share a bare name, so an order on the name alone leaves their rows to map iteration.
func TestMarshal_OrdersTheTypesTableByIdentity(t *testing.T) {
	t.Parallel()
	s := loadSources(t, "identity")
	built, _, _ := sameNameBeacons(t, s)
	data := mustMarshal(t, built)
	var refs []string
	for _, row := range wireTypeTable(t, data) {
		refs = append(refs, row.Schema+"#"+row.Name)
	}
	assert.Equal(t, []string{"base#Beacon", "geo#Beacon"}, refs)
	for range 8 {
		require.Equal(t, string(data), string(mustMarshal(t, built)))
	}
}

// The entry schema declares the bare name of the first row, so a reader that bound by name alone would load
// it.
func TestLoad_RefusesATypesRowTheClosureDoesNotDeclare(t *testing.T) {
	t.Parallel()
	s, doc := singleBreakDoc(t)
	for _, row := range []string{`{"schema":"ghost","name":"Box"}`, `{"schema":"sb","name":"Ghost"}`} {
		edited := editOnce(t, doc, `{"schema":"sb","name":"Box"}`, row)
		loaded, res := loadIssues(t, edited, s, snapshot.WithIntegrityCheck(false))
		assert.True(t, loaded.IsZero(), row)
		want := map[diagnostic.Code]int{snapshot.E_SNAPSHOT_UNKNOWN_TYPE: 1}
		assert.Equal(t, want, errorCodes(res), "%s: %s", row, res)
		res = verifyIssues(t, edited, s, snapshot.WithIntegrityCheck(false))
		assert.Equal(t, want, errorCodes(res), "%s: %s", row, res)
	}
}

// The target's type holds no instance here, so the table alone carries it.
func TestMarshal_GivesAnUnresolvedTargetsTypeARow(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "test")
	snap := buildSnapshot(t, s,
		mustValidInstanceWithEdge(t, s, "Person", []any{"p1"}, map[string]any{"name": "Alice"}, "EMPLOYER", [][]any{{"c-missing"}}))
	data := mustMarshal(t, snap)
	assert.Contains(t, string(data), `{"schema":"test","name":"Company"}`)
	_, err := snapshot.Unmarshal(t.Context(), data, s)
	assert.NoError(t, err)
}
