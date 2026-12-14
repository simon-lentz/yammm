package snapshot_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/google/uuid"
	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/instancetest"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/snapshot"
	"github.com/simon-lentz/yammm/snapshot/snapshottest"
)

func testSchema(t *testing.T) schema.Schema {
	t.Helper()
	s, err := schema.LoadString(t.Context(), `schema "test"

type Person {
	id String primary
	name String required
	--> EMPLOYER (one) Company
}

type Company {
	id String primary
	title String required
}
`, "test.yammm")
	if err != nil {
		t.Fatalf("testSchema: %s", err)
	}
	return s
}

// testSchemaWithEdgeProps is testSchema with every edge property the edge-property tests store.
func testSchemaWithEdgeProps(t *testing.T) schema.Schema {
	t.Helper()
	s, err := schema.LoadString(t.Context(), `schema "test"

type Person {
	id String primary
	name String
	--> EMPLOYER (one) Company {
		role String
		since Integer
		kind String
		source String
		weight Float
		locale String
		tag String
	}
}

type Company {
	id String primary
	title String
}
`, "test.yammm")
	if err != nil {
		t.Fatalf("testSchemaWithEdgeProps: %s", err)
	}
	return s
}

func testSchemaWithComposition(t *testing.T) schema.Schema {
	t.Helper()
	s, err := schema.LoadString(t.Context(), `schema "test_comp"

type Parent {
	id String primary
	name String required
	*-> CHILDREN (many) Child
}

part type Child {
	id String primary
	value String required
}
`, "test_comp.yammm")
	if err != nil {
		t.Fatalf("testSchemaWithComposition: %s", err)
	}
	return s
}

func mustTypeID(t *testing.T, s schema.Schema, typeName string) schema.TypeID {
	t.Helper()
	typ, ok := s.Type(typeName)
	if !ok {
		t.Fatalf("type %q not found", typeName)
	}
	return typ.ID()
}

func mustValidInstance(t *testing.T, s schema.Schema, typeName string, pk []any, props map[string]any) instance.ValidInstance {
	t.Helper()
	return instancetest.Valid(t, s, typeName, keyedProps(t, s, typeName, pk, props))
}

// edgeInput returns relName's input field and the target object naming key, with edgeProps beside the foreign
// key.
func edgeInput(t *testing.T, s schema.Schema, typeName, relName string, key []any, edgeProps map[string]any) (string, map[string]any) {
	t.Helper()
	typ, ok := s.Type(typeName)
	if !ok {
		t.Fatalf("Type %q not found in schema", typeName)
	}
	rel, ok := typ.Relation(relName)
	if !ok {
		t.Fatalf("Type %q declares no relation %q", typeName, relName)
	}
	target, ok := s.TypeByID(rel.TargetID())
	if !ok {
		t.Fatalf("relation %q targets no type", relName)
	}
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
	return instancetest.Valid(t, s, typeName, data)
}

func mustValidInstanceWithEdgeProps(t *testing.T, s schema.Schema, typeName string, pk []any, props map[string]any, relName string, targetKey []any, edgeProps map[string]any) instance.ValidInstance { //nolint:unparam // test helper kept general
	t.Helper()
	data := keyedProps(t, s, typeName, pk, props)
	field, obj := edgeInput(t, s, typeName, relName, targetKey, edgeProps)
	data[field] = obj
	return instancetest.Valid(t, s, typeName, data)
}

// keyedProps adds each key property pk states and props does not, so a fixture holds its key as a validated
// instance does.
func keyedProps(t *testing.T, s schema.Schema, typeName string, pk []any, props map[string]any) map[string]any {
	t.Helper()
	typ, ok := s.Type(typeName)
	if !ok {
		t.Fatalf("Type %q not found in schema", typeName)
	}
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

func TestMarshal_NilPanics(t *testing.T) {
	defer func() {
		r := recover()
		if r == nil {
			t.Error("expected panic for nil snapshot")
		}
	}()
	_, _ = snapshot.Marshal(context.Background(), graph.Snapshot{})
}

func TestVerify_ZeroSchemaPanics(t *testing.T) {
	defer func() {
		r := recover()
		if r == nil {
			t.Error("expected panic for nil schema")
		}
	}()
	_ = snapshot.Verify(context.Background(), []byte(`{}`), schema.Schema{})
}

func TestLoad_ZeroSchemaPanics(t *testing.T) {
	defer func() {
		r := recover()
		if r == nil {
			t.Error("expected panic for nil schema")
		}
	}()
	_, _ = snapshot.Unmarshal(context.Background(), []byte(`{}`), schema.Schema{})
}

func TestMarshal_EmptySnapshot(t *testing.T) {
	s := testSchema(t)
	snap := buildSnapshot(t, s)
	ctx := context.Background()

	data, readErr := snapshot.Marshal(ctx, snap)
	if err := readErr; err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Marshal produced empty output")
	}

	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("Marshal output is not valid JSON: %v", err)
	}

	if _, ok := raw["yammm_snapshot"]; !ok {
		t.Error("missing yammm_snapshot header")
	}
	if _, ok := raw["types"]; !ok {
		t.Error("missing types")
	}
	if _, ok := raw["instances"]; !ok {
		t.Error("missing instances")
	}
	if _, ok := raw["diagnostics"]; !ok {
		t.Error("missing diagnostics")
	}
}

func TestMarshal_Deterministic(t *testing.T) {
	s := testSchema(t)
	company := mustValidInstance(t, s, "Company", []any{"c1"}, map[string]any{"id": "c1", "title": "Acme"})
	person := mustValidInstanceWithEdge(t, s, "Person", []any{"p1"}, map[string]any{"id": "p1", "name": "Alice"}, "EMPLOYER", [][]any{{"c1"}})
	snap := buildSnapshot(t, s, company, person)
	snapshottest.AssertDeterministic(t, snap)
}

func TestMarshalLoad_RoundTrip_Basic(t *testing.T) {
	s := testSchema(t)
	company := mustValidInstance(t, s, "Company", []any{"c1"}, map[string]any{"id": "c1", "title": "Acme"})
	person := mustValidInstanceWithEdge(t, s, "Person", []any{"p1"}, map[string]any{"id": "p1", "name": "Alice"}, "EMPLOYER", [][]any{{"c1"}})
	snap := buildSnapshot(t, s, company, person)
	snapshottest.AssertRoundTrip(t, snap)
}

func TestMarshalLoad_RoundTrip_Empty(t *testing.T) {
	s := testSchema(t)
	snap := buildSnapshot(t, s)
	snapshottest.AssertRoundTrip(t, snap)
}

func TestMarshalLoad_RoundTrip_WithComposition(t *testing.T) {
	s := testSchemaWithComposition(t)
	parent := instancetest.Valid(t, s, "Parent", map[string]any{
		"id": "p1", "name": "Dad",
		"children": []any{map[string]any{"id": "ch1", "value": "hello"}},
	})

	g := graph.New(s)
	if err := g.Add(context.Background(), parent); err != nil {
		t.Fatalf("Add: %s", err)
	}

	snap := g.Snapshot()
	snapshottest.AssertRoundTrip(t, snap)
}

func TestMarshalLoad_EdgeReconstruction(t *testing.T) {
	s := testSchema(t)
	company := mustValidInstance(t, s, "Company", []any{"c1"}, map[string]any{"id": "c1", "title": "Acme"})
	person := mustValidInstanceWithEdge(t, s, "Person", []any{"p1"}, map[string]any{"id": "p1", "name": "Alice"}, "EMPLOYER", [][]any{{"c1"}})
	snap := buildSnapshot(t, s, company, person)

	ctx := context.Background()
	data, readErr := snapshot.Marshal(ctx, snap)
	if err := readErr; err != nil {
		t.Fatalf("Marshal: %v", err)
	}

	loaded, readErr := snapshot.Unmarshal(ctx, data, s)
	if err := readErr; err != nil {
		t.Fatalf("Load: %v", err)
	}

	persons := slices.Collect(loaded.InstancesOf(tidOf(t, s, "Person")))
	if len(persons) != 1 {
		t.Fatalf("expected 1 Person, got %d", len(persons))
	}

	edges := slices.Collect(loaded.EdgesFrom(persons[0]))
	if len(edges) != 1 {
		t.Fatalf("expected 1 edge from Person, got %d", len(edges))
	}

	edge := edges[0]
	if edge.Relation() != "EMPLOYER" {
		t.Errorf("edge relation: got %q, want %q", edge.Relation(), "EMPLOYER")
	}
	if edge.Target().TypeName() != "Company" {
		t.Errorf("edge target type: got %q, want %q", edge.Target().TypeName(), "Company")
	}
	if edge.Target().PrimaryKey().String() != `["c1"]` {
		t.Errorf("edge target key: got %q, want %q", edge.Target().PrimaryKey().String(), `["c1"]`)
	}
}

func TestVerify_SchemaMismatch(t *testing.T) {
	s := testSchema(t)
	snap := buildSnapshot(t, s,
		mustValidInstance(t, s, "Company", []any{"c1"}, map[string]any{"id": "c1", "title": "Acme"}))

	ctx := context.Background()
	data, _ := snapshot.Marshal(ctx, snap)

	otherSchema, err := schema.LoadString(t.Context(), `schema "other"

type Widget {
	id String primary
}
`, "other.yammm")
	if err != nil {
		t.Fatalf("build other schema: %s", err)
	}

	verifyResult := diagtest.CaptureErr(t, func(warn func(diag.Issue)) error {
		return snapshot.Verify(ctx, data, otherSchema, snapshot.WithWarnings(warn))
	})
	if diagtest.Err(verifyResult) == nil {
		t.Error("expected schema mismatch error")
	}

	found := false
	for issue := range verifyResult.Errors() {
		if issue.Code() == diag.E_SNAPSHOT_INCOMPATIBLE_SCHEMA {
			found = true
		}
	}
	if !found {
		t.Error("expected E_SNAPSHOT_INCOMPATIBLE_SCHEMA")
	}
}

func TestVerify_UnsupportedVersion(t *testing.T) {
	doc := `{"yammm_snapshot":{"version":99,"schema_name":"test","schema_source":"test://test.yammm","schema_hash":"sha256:abc","schema_hash_algorithm":1,"integrity_hash":"","features":[]},"types":[],"instances":{},"diagnostics":{"duplicates":[],"unresolved":[]}}`

	s := testSchema(t)
	result := diagtest.CaptureErr(t, func(warn func(diag.Issue)) error {
		return snapshot.Verify(context.Background(), []byte(doc), s, snapshot.WithWarnings(warn))
	})
	if diagtest.Err(result) == nil {
		t.Error("expected version error")
	}

	found := false
	for issue := range result.Errors() {
		if issue.Code() == diag.E_SNAPSHOT_UNSUPPORTED_VERSION {
			found = true
		}
	}
	if !found {
		t.Error("expected E_SNAPSHOT_UNSUPPORTED_VERSION")
	}
}

func TestVerify_IntegrityMismatch(t *testing.T) {
	s := testSchema(t)
	snap := buildSnapshot(t, s,
		mustValidInstance(t, s, "Company", []any{"c1"}, map[string]any{"id": "c1", "title": "Acme"}))

	ctx := context.Background()
	data, _ := snapshot.Marshal(ctx, snap)

	corrupted := make([]byte, len(data))
	copy(corrupted, data)
	idx := strings.Index(string(corrupted), "Acme")
	if idx > 0 {
		corrupted[idx] = 'X'
	}

	result := diagtest.CaptureErr(t, func(warn func(diag.Issue)) error {
		return snapshot.Verify(ctx, corrupted, s, snapshot.WithWarnings(warn))
	})
	if diagtest.Err(result) == nil {
		t.Error("expected integrity mismatch")
	}

	found := false
	for issue := range result.Errors() {
		if issue.Code() == diag.E_SNAPSHOT_INTEGRITY_MISMATCH {
			found = true
		}
	}
	if !found {
		t.Error("expected E_SNAPSHOT_INTEGRITY_MISMATCH")
	}
}

func TestVerify_SkipIntegrityCheck(t *testing.T) {
	s := testSchema(t)
	snap := buildSnapshot(t, s,
		mustValidInstance(t, s, "Company", []any{"c1"}, map[string]any{"id": "c1", "title": "Acme"}))

	ctx := context.Background()
	data, _ := snapshot.Marshal(ctx, snap)

	corrupted := make([]byte, len(data))
	copy(corrupted, data)
	idx := strings.Index(string(corrupted), "Acme")
	if idx > 0 {
		corrupted[idx] = 'X'
	}

	result := diagtest.CaptureErr(t, func(warn func(diag.Issue)) error {
		return snapshot.Verify(ctx, corrupted, s, snapshot.WithIntegrityCheck(false), snapshot.WithWarnings(warn))
	})
	for issue := range result.Errors() {
		if issue.Code() == diag.E_SNAPSHOT_INTEGRITY_MISMATCH {
			t.Error("should not get E_SNAPSHOT_INTEGRITY_MISMATCH with the check off")
		}
	}
}

// The control for the test above: an implementation that ignored the argument would pass it.
func TestVerify_WithIntegrityCheckTrue_ReportsTheMismatch(t *testing.T) {
	s := testSchema(t)
	snap := buildSnapshot(t, s,
		mustValidInstance(t, s, "Company", []any{"c1"}, map[string]any{"id": "c1", "title": "Acme"}))

	ctx := context.Background()
	data, _ := snapshot.Marshal(ctx, snap)

	corrupted := bytes.Replace(data, []byte("Acme"), []byte("Xcme"), 1)
	if bytes.Equal(corrupted, data) {
		t.Fatal("the corruption did not apply")
	}

	err := snapshot.Verify(ctx, corrupted, s, snapshot.WithIntegrityCheck(true))
	if !errors.Is(err, diag.E_SNAPSHOT_INTEGRITY_MISMATCH) {
		t.Errorf("expected E_SNAPSHOT_INTEGRITY_MISMATCH with the check on, got: %s", err)
	}
}

func TestVerify_MalformedJSON(t *testing.T) {
	s := testSchema(t)
	err := snapshot.Verify(context.Background(), []byte(`not json`), s)
	if err == nil {
		t.Error("expected error for malformed JSON")
	}
}

func TestVerify_MissingHeader(t *testing.T) {
	s := testSchema(t)
	result := diagtest.CaptureErr(t, func(warn func(diag.Issue)) error {
		return snapshot.Verify(context.Background(), []byte(`{"types":[]}`), s, snapshot.WithWarnings(warn))
	})
	if diagtest.Err(result) == nil {
		t.Error("expected error for missing header")
	}

	found := false
	for issue := range result.Errors() {
		if issue.Code() == diag.E_SNAPSHOT_MALFORMED {
			found = true
		}
	}
	if !found {
		t.Error("expected E_SNAPSHOT_MALFORMED")
	}
}

func TestInfo_Basic(t *testing.T) {
	s := testSchema(t)
	company := mustValidInstance(t, s, "Company", []any{"c1"}, map[string]any{"id": "c1", "title": "Acme"})
	person := mustValidInstanceWithEdge(t, s, "Person", []any{"p1"}, map[string]any{"id": "p1", "name": "Alice"}, "EMPLOYER", [][]any{{"c1"}})
	snap := buildSnapshot(t, s, company, person)

	ctx := context.Background()
	data, _ := snapshot.Marshal(ctx, snap)

	info, readErr := snapshot.Stat(ctx, data)
	if err := readErr; err != nil {
		t.Fatalf("Info: %v", err)
	}
	if info == nil {
		t.Fatal("Info returned nil")
	}

	if info.Version != 4 {
		t.Errorf("Version: got %d, want 4", info.Version)
	}
	if info.SchemaName != "test" {
		t.Errorf("SchemaName: got %q, want %q", info.SchemaName, "test")
	}
	if info.TotalInstances != 2 {
		t.Errorf("TotalInstances: got %d, want 2", info.TotalInstances)
	}
	if info.TotalEdges != 1 {
		t.Errorf("TotalEdges: got %d, want 1", info.TotalEdges)
	}
	if info.IntegrityStatus != snapshot.IntegrityOK {
		t.Errorf("IntegrityStatus: got %s, want %s", info.IntegrityStatus, snapshot.IntegrityOK)
	}
}

func TestReadHeader_Basic(t *testing.T) {
	s := testSchema(t)
	company := mustValidInstance(t, s, "Company", []any{"c1"}, map[string]any{"id": "c1", "title": "Acme"})
	person := mustValidInstanceWithEdge(t, s, "Person", []any{"p1"}, map[string]any{"id": "p1", "name": "Alice"}, "EMPLOYER", [][]any{{"c1"}})
	snap := buildSnapshot(t, s, company, person)

	ctx := context.Background()
	data, _ := snapshot.Marshal(ctx, snap)

	header, err := snapshot.ReadHeader(ctx, bytes.NewReader(data))
	require.NoError(t, err, "ReadHeader should succeed")
	require.NotNil(t, header, "ReadHeader should return a non-nil Header")

	assert.Equal(t, 4, header.Version, "Version")
	assert.Equal(t, "test", header.SchemaName, "SchemaName")
	assert.NotEmpty(t, header.SchemaHash, "SchemaHash should be populated")
	assert.NotEmpty(t, header.IntegrityHash, "IntegrityHash should be populated (value, not verified)")
	assert.ElementsMatch(t,
		[]snapshot.TypeRef{{Schema: "test", Name: "Company"}, {Schema: "test", Name: "Person"}},
		header.Types, "Types should include both types")
}

func TestReadHeader_WithMetadata(t *testing.T) {
	s := testSchema(t)
	snap := buildSnapshot(t, s,
		mustValidInstance(t, s, "Company", []any{"c1"}, map[string]any{"id": "c1", "title": "Acme"}))

	ctx := context.Background()
	data, _ := snapshot.Marshal(ctx, snap, snapshot.WithMetadata(map[string]string{
		"pipeline":            "catalog.book_ingest",
		"extraction_complete": "true",
	}))

	header, err := snapshot.ReadHeader(ctx, bytes.NewReader(data))
	require.NoError(t, err)
	require.NotNil(t, header.Metadata, "Metadata should be present")
	assert.Equal(t, "catalog.book_ingest", header.Metadata["pipeline"])
	assert.Equal(t, "true", header.Metadata["extraction_complete"])
}

func TestReadHeader_WithCreatedAt(t *testing.T) {
	s := testSchema(t)
	snap := buildSnapshot(t, s,
		mustValidInstance(t, s, "Company", []any{"c1"}, map[string]any{"id": "c1", "title": "Acme"}))

	created, err := time.Parse(time.RFC3339, "2026-04-16T14:30:00Z")
	require.NoError(t, err)
	ctx := context.Background()
	data, _ := snapshot.Marshal(ctx, snap, snapshot.WithCreatedAt(created))

	header, readErr := snapshot.ReadHeader(ctx, bytes.NewReader(data))
	require.NoError(t, readErr)
	assert.Equal(t, created, header.CreatedAt, "CreatedAt should round-trip as RFC 3339")
}

func TestReadHeader_CreatedAtOmitted(t *testing.T) {
	s := testSchema(t)
	snap := buildSnapshot(t, s,
		mustValidInstance(t, s, "Company", []any{"c1"}, map[string]any{"id": "c1", "title": "Acme"}))

	ctx := context.Background()
	data, _ := snapshot.Marshal(ctx, snap)

	header, err := snapshot.ReadHeader(ctx, bytes.NewReader(data))
	require.NoError(t, err)
	assert.True(t, header.CreatedAt.IsZero(), "CreatedAt should be zero when not set during marshal")
}

func TestReadHeader_ConsistentWithInfo(t *testing.T) {
	s := testSchema(t)
	company := mustValidInstance(t, s, "Company", []any{"c1"}, map[string]any{"id": "c1", "title": "Acme"})
	person := mustValidInstanceWithEdge(t, s, "Person", []any{"p1"}, map[string]any{"id": "p1", "name": "Alice"}, "EMPLOYER", [][]any{{"c1"}})
	snap := buildSnapshot(t, s, company, person)

	ctx := context.Background()
	data, _ := snapshot.Marshal(ctx, snap, snapshot.WithMetadata(map[string]string{"key": "val"}))

	info, err := snapshot.Stat(ctx, data)
	require.NoError(t, err)
	header, readErr := snapshot.ReadHeader(ctx, bytes.NewReader(data))
	require.NoError(t, readErr)

	assert.Equal(t, info.Header, *header)
}

func TestReadHeader_IntegrityNotVerified(t *testing.T) {
	s := testSchema(t)
	snap := buildSnapshot(t, s,
		mustValidInstance(t, s, "Company", []any{"c1"}, map[string]any{"id": "c1", "title": "Acme"}))

	ctx := context.Background()
	data, _ := snapshot.Marshal(ctx, snap)

	info, _ := snapshot.Stat(ctx, data)
	require.Equal(t, snapshot.IntegrityOK, info.IntegrityStatus, "clean data should verify integrity")

	// The header is unchanged, and its hash covers the whole document.
	corrupted := make([]byte, len(data))
	copy(corrupted, data)
	corruptIdx := bytes.Index(corrupted, []byte("Acme"))
	require.Positive(t, corruptIdx, "should find Acme string to corrupt")
	corrupted[corruptIdx+3] = 'f'

	infoCorrupt, _ := snapshot.Stat(ctx, corrupted)
	assert.Equal(t, snapshot.IntegrityMismatch, infoCorrupt.IntegrityStatus, "Stat should detect body corruption")

	// ReadHeader does not verify the hash.
	header, err := snapshot.ReadHeader(ctx, bytes.NewReader(corrupted))
	require.NoError(t, err, "ReadHeader should not error on body corruption")
	assert.NotEmpty(t, header.IntegrityHash, "ReadHeader returns the stored hash value")
	assert.Equal(t, info.IntegrityHash, header.IntegrityHash,
		"the stored integrity hash is unchanged by body corruption")
}

func TestReadHeader_EmptyInput(t *testing.T) {
	_, err := snapshot.ReadHeader(context.Background(), bytes.NewReader(nil))
	require.Error(t, err, "ReadHeader should error on nil input")
}

func TestReadHeader_HappyPath(t *testing.T) {
	s := testSchema(t)
	company := mustValidInstance(t, s, "Company", []any{"c1"}, map[string]any{"id": "c1", "title": "Acme"})
	person := mustValidInstanceWithEdge(t, s, "Person", []any{"p1"}, map[string]any{"id": "p1", "name": "Alice"}, "EMPLOYER", [][]any{{"c1"}})
	snap := buildSnapshot(t, s, company, person)

	ctx := context.Background()
	data, _ := snapshot.Marshal(ctx, snap)

	header, err := snapshot.ReadHeader(ctx, bytes.NewReader(data))
	require.NoError(t, err, "ReadHeader should succeed on well-formed input")
	require.NotNil(t, header, "ReadHeader should return a non-nil Header")

	assert.Equal(t, 4, header.Version)
	assert.Equal(t, "test", header.SchemaName)
	assert.NotEmpty(t, header.SchemaHash)
	assert.NotEmpty(t, header.IntegrityHash, "IntegrityHash is the stored value, not a verification result")
	assert.ElementsMatch(t,
		[]snapshot.TypeRef{{Schema: "test", Name: "Company"}, {Schema: "test", Name: "Person"}},
		header.Types)
}

func TestReadHeader_ExceedsMaxHeaderSize(t *testing.T) {
	s := testSchema(t)
	snap := buildSnapshot(t, s,
		mustValidInstance(t, s, "Company", []any{"c1"}, map[string]any{"id": "c1", "title": "Acme"}))

	ctx := context.Background()
	huge := strings.Repeat("x", snapshot.MaxHeaderSize+10*1024)
	data, _ := snapshot.Marshal(ctx, snap, snapshot.WithMetadata(map[string]string{"huge": huge}))

	_, result := diagtest.Issues(t, func() (*snapshot.Header, error) {
		return snapshot.ReadHeader(ctx, bytes.NewReader(data))
	})
	require.Error(t, diagtest.Err(result), "header exceeding MaxHeaderSize should error")

	var found bool
	for issue := range result.Errors() {
		if issue.Code() == diag.E_SNAPSHOT_MALFORMED && issue.Message() == fmt.Sprintf("header exceeded MaxHeaderSize (%d bytes)", snapshot.MaxHeaderSize) {
			found = true
		}
	}
	assert.True(t, found, "over-limit header should surface E_SNAPSHOT_MALFORMED with an 'exceeded MaxHeaderSize' message")
}

func TestReadHeader_MaxHeaderSizeBoundaryMidToken(t *testing.T) {
	// The cap falls inside an unclosed string, where the decoder's own error would hide the cause.
	s := testSchema(t)
	snap := buildSnapshot(t, s,
		mustValidInstance(t, s, "Company", []any{"c1"}, map[string]any{"id": "c1", "title": "Acme"}))

	ctx := context.Background()
	midTok := strings.Repeat("y", snapshot.MaxHeaderSize+10*1024)
	data, _ := snapshot.Marshal(ctx, snap, snapshot.WithMetadata(map[string]string{"mid": midTok}))

	_, result := diagtest.Issues(t, func() (*snapshot.Header, error) {
		return snapshot.ReadHeader(ctx, bytes.NewReader(data))
	})
	require.Error(t, diagtest.Err(result), "mid-token over-limit header should error")

	// The json.Decoder's own text changes between versions.
	var found bool
	for issue := range result.Errors() {
		if issue.Code() == diag.E_SNAPSHOT_MALFORMED && issue.Message() == fmt.Sprintf("header exceeded MaxHeaderSize (%d bytes)", snapshot.MaxHeaderSize) {
			found = true
			break
		}
	}
	assert.True(t, found, "mid-token cap should produce the 'exceeded MaxHeaderSize' message, not a generic JSON error")
}

// assertLoadTruncationClean cuts a longer document at offset and requires a refusal and no snapshot.
func assertLoadTruncationClean(t *testing.T, offset int) {
	t.Helper()
	s := testSchema(t)
	snap := buildSnapshot(t, s,
		mustValidInstance(t, s, "Company", []any{"c1"}, map[string]any{"id": "c1", "title": "Acme"}))

	ctx := context.Background()
	// The slack holds the rest of the header.
	huge := strings.Repeat("x", offset+10*1024)
	data, _ := snapshot.Marshal(ctx, snap, snapshot.WithMetadata(map[string]string{"huge": huge}))
	require.Greater(t, len(data), offset, "fixture must exceed truncation offset")

	truncated := data[:offset]
	loaded, result := diagtest.Capture(t, func(warn func(diag.Issue)) (graph.Snapshot, error) {
		return snapshot.Unmarshal(ctx, truncated, s, snapshot.WithWarnings(warn))
	})

	assert.True(t, loaded.IsZero(), "truncated Load must not return a partial struct")
	require.Error(t, diagtest.Err(result), "truncated Load must surface errors")

	var found bool
	for issue := range result.Errors() {
		if issue.Code() == diag.E_SNAPSHOT_MALFORMED {
			found = true
			break
		}
	}
	assert.True(t, found, "truncated Load must surface E_SNAPSHOT_MALFORMED")
}

func TestLoad_TruncatedHeader_32KiB(t *testing.T) {
	assertLoadTruncationClean(t, 32*1024)
}

func TestLoad_TruncatedHeader_1MiB(t *testing.T) {
	assertLoadTruncationClean(t, 1*1024*1024)
}

func TestLoad_TruncatedHeader_15MiB(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping 15 MiB fixture in -short mode")
	}
	assertLoadTruncationClean(t, 15*1024*1024)
}

func TestReadHeader_SlowReader(t *testing.T) {
	s := testSchema(t)
	snap := buildSnapshot(t, s,
		mustValidInstance(t, s, "Company", []any{"c1"}, map[string]any{"id": "c1", "title": "Acme"}))

	ctx := context.Background()
	data, _ := snapshot.Marshal(ctx, snap)

	// Small chunks exercise the decoder's partial reads and the limitReader's count.
	pr, pw := io.Pipe()
	go func() {
		defer pw.Close()
		const chunkSize = 64
		for off := 0; off < len(data); off += chunkSize {
			end := min(off+chunkSize, len(data))
			if _, err := pw.Write(data[off:end]); err != nil {
				return
			}
			time.Sleep(1 * time.Millisecond)
		}
	}()

	header, readErr := snapshot.ReadHeader(ctx, pr)
	require.NoError(t, readErr, "slow reader should not surface an error on well-formed input")
	require.NotNil(t, header)
	assert.Equal(t, "test", header.SchemaName)
	assert.ElementsMatch(t, []snapshot.TypeRef{{Schema: "test", Name: "Company"}}, header.Types)
}

func TestReadHeader_ContextCancellation(t *testing.T) {
	s := testSchema(t)
	snap := buildSnapshot(t, s,
		mustValidInstance(t, s, "Company", []any{"c1"}, map[string]any{"id": "c1", "title": "Acme"}))
	data, _ := snapshot.Marshal(context.Background(), snap)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, result := diagtest.Issues(t, func() (*snapshot.Header, error) {
		return snapshot.ReadHeader(ctx, bytes.NewReader(data))
	})
	require.Error(t, diagtest.Err(result), "cancelled context should produce a diagnostic")

	var found bool
	for issue := range result.BySeverity(diag.Fatal) {
		if issue.Code() == diag.E_CONTEXT_CANCELLED {
			found = true
		}
	}
	assert.True(t, found, "cancelled context should produce Fatal E_CONTEXT_CANCELLED")
}

type errReader struct{ err error }

func (er *errReader) Read(_ []byte) (int, error) { return 0, er.err }

func TestReadHeader_ReaderErrors(t *testing.T) {
	// A truncation is a malformed document, on disk or in transit. Any other reader error is an I/O failure.
	cases := []struct {
		name string
		err  error
		want diag.Code
	}{
		{"io.EOF", io.EOF, diag.E_SNAPSHOT_MALFORMED},
		{"io.ErrUnexpectedEOF", io.ErrUnexpectedEOF, diag.E_SNAPSHOT_MALFORMED},
		{"an error wrapping io.EOF", fmt.Errorf("gz: %w", io.EOF), diag.E_SNAPSHOT_MALFORMED},
		{"arbitrary I/O error", errors.New("synthetic disk failure"), diag.E_SNAPSHOT_IO},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, result := diagtest.Issues(t, func() (*snapshot.Header, error) {
				return snapshot.ReadHeader(context.Background(), &errReader{err: tc.err})
			})
			require.Error(t, diagtest.Err(result), "reader error should error")
			var issues []diag.Issue
			for issue := range result.Errors() {
				issues = append(issues, issue)
			}
			require.Len(t, issues, 1, "%s", tc.name)
			assert.Equal(t, tc.want, issues[0].Code(), "%s", tc.name)
			if tc.want == diag.E_SNAPSHOT_IO {
				assert.Equal(t, diag.Fatal, issues[0].Severity(), "an I/O failure is Fatal")
				assert.Equal(t, "read header: "+tc.err.Error(), issues[0].Message())
				assert.Contains(t, issues[0].Details(), diag.Detail{Key: diag.DetailKeyDetail, Value: tc.err.Error()})
			}
		})
	}
}

// bytesThenErrors returns data with the first error, then each later error in turn with no data.
type bytesThenErrors struct {
	data []byte
	errs []error
}

func (r *bytesThenErrors) Read(p []byte) (int, error) {
	if len(r.errs) == 0 {
		return 0, io.EOF
	}
	n := copy(p, r.data)
	r.data = r.data[n:]
	err := r.errs[0]
	r.errs = r.errs[1:]
	return n, err
}

// The JSON decoder drops an error returned beside data.
func TestReadHeader_ReportsTheFirstReaderError(t *testing.T) {
	first, second := errors.New("first failure"), errors.New("second failure")
	r := &bytesThenErrors{data: []byte(`{"yammm_snapshot":`), errs: []error{first, second}}
	_, result := diagtest.Issues(t, func() (*snapshot.Header, error) {
		return snapshot.ReadHeader(context.Background(), r)
	})
	var got []string
	for issue := range result.Errors() {
		if issue.Code() == diag.E_SNAPSHOT_IO {
			got = append(got, issue.Message())
		}
	}
	assert.Equal(t, []string{"read header: first failure"}, got)
}

func TestReadHeader_MalformedJSON(t *testing.T) {
	_, err := snapshot.ReadHeader(context.Background(), strings.NewReader("not a json snapshot"))
	require.Error(t, err, "ReadHeader should error on malformed JSON")
}

func TestReadHeader_MissingYammmSnapshotKey(t *testing.T) {
	_, result := diagtest.Issues(t, func() (*snapshot.Header, error) {
		return snapshot.ReadHeader(context.Background(), strings.NewReader(`{"types":[]}`))
	})
	require.Error(t, diagtest.Err(result), "valid JSON with wrong first key should error")

	var found bool
	for issue := range result.Errors() {
		if issue.Code() == diag.E_SNAPSHOT_MALFORMED {
			found = true
		}
	}
	assert.True(t, found, "missing yammm_snapshot first key should produce E_SNAPSHOT_MALFORMED")
}

func TestHeader_SchemaHashMatches(t *testing.T) {
	s := testSchema(t)
	realHash := schema.StructuralHash(s)
	require.NotEmpty(t, realHash, "precondition: schema.StructuralHash should return non-empty")

	s2, err := schema.LoadString(t.Context(), `schema "other"

type OnlyType {
	id String primary
}
`, "other.yammm")
	require.NoError(t, err)
	otherHash := schema.StructuralHash(s2)
	require.NotEqual(t, realHash, otherHash, "precondition: different schemas should hash differently")

	t.Run("matching_hash_returns_true", func(t *testing.T) {
		h := &snapshot.Header{
			SchemaHash:          realHash,
			SchemaHashAlgorithm: schema.StructuralHashVersion,
		}
		assert.True(t, h.SchemaHashMatches(s))
	})
	t.Run("mismatched_hash_returns_false", func(t *testing.T) {
		h := &snapshot.Header{
			SchemaHash:          otherHash,
			SchemaHashAlgorithm: schema.StructuralHashVersion,
		}
		assert.False(t, h.SchemaHashMatches(s))
	})
	t.Run("nil_receiver_returns_false_without_panic", func(t *testing.T) {
		var h *snapshot.Header
		assert.False(t, h.SchemaHashMatches(s))
	})
	t.Run("nil_schema_returns_false_without_panic", func(t *testing.T) {
		h := &snapshot.Header{SchemaHash: realHash, SchemaHashAlgorithm: schema.StructuralHashVersion}
		assert.False(t, h.SchemaHashMatches(schema.Schema{}))
	})
	t.Run("empty_schema_hash_returns_false", func(t *testing.T) {
		h := &snapshot.Header{SchemaHash: "", SchemaHashAlgorithm: schema.StructuralHashVersion}
		assert.False(t, h.SchemaHashMatches(s))
	})
	t.Run("algorithm_version_mismatch_returns_false", func(t *testing.T) {
		// The hash strings match, and the algorithm versions do not.
		h := &snapshot.Header{
			SchemaHash:          realHash,
			SchemaHashAlgorithm: 99,
		}
		assert.False(t, h.SchemaHashMatches(s))
	})
}

func TestMarshal_WithIndent(t *testing.T) {
	s := testSchema(t)
	snap := buildSnapshot(t, s,
		mustValidInstance(t, s, "Company", []any{"c1"}, map[string]any{"id": "c1", "title": "Acme"}))

	ctx := context.Background()
	data, readErr := snapshot.Marshal(ctx, snap, snapshot.WithIndent("\t"))
	if err := readErr; err != nil {
		t.Fatalf("Marshal with indent: %v", err)
	}

	if !strings.Contains(string(data), "\n") {
		t.Error("indented output should contain newlines")
	}

	loaded, readErr := snapshot.Unmarshal(ctx, data, s)
	if err := readErr; err != nil {
		t.Fatalf("Load indented: %v", err)
	}
	if loaded.IsZero() {
		t.Fatal("Load returned nil")
	}
}

func TestMarshal_WithMetadata(t *testing.T) {
	s := testSchema(t)
	snap := buildSnapshot(t, s,
		mustValidInstance(t, s, "Company", []any{"c1"}, map[string]any{"id": "c1", "title": "Acme"}))

	ctx := context.Background()
	data, _ := snapshot.Marshal(ctx, snap, snapshot.WithMetadata(map[string]string{
		"pipeline": "test-pipeline",
		"env":      "staging",
	}))

	info, _ := snapshot.Stat(ctx, data)
	if info.Metadata == nil {
		t.Fatal("metadata should be present")
	}
	if info.Metadata["pipeline"] != "test-pipeline" {
		t.Errorf("metadata pipeline: got %q, want %q", info.Metadata["pipeline"], "test-pipeline")
	}
}

func TestMarshalLoad_ContextCancellation(t *testing.T) {
	s := testSchema(t)
	snap := buildSnapshot(t, s,
		mustValidInstance(t, s, "Company", []any{"c1"}, map[string]any{"id": "c1", "title": "Acme"}))

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := snapshot.Marshal(ctx, snap)
	if err == nil {
		t.Error("expected cancellation error from Marshal")
	}
}

func TestConstructionPathEquivalence(t *testing.T) {
	s := testSchema(t)
	company := mustValidInstance(t, s, "Company", []any{"c1"}, map[string]any{"id": "c1", "title": "Acme"})
	person := mustValidInstanceWithEdge(t, s, "Person", []any{"p1"}, map[string]any{"id": "p1", "name": "Alice"}, "EMPLOYER", [][]any{{"c1"}})
	constructed := buildSnapshot(t, s, company, person)

	ctx := context.Background()
	data, readErr := snapshot.Marshal(ctx, constructed)
	if err := readErr; err != nil {
		t.Fatalf("Marshal: %v", err)
	}

	loaded, readErr := snapshot.Unmarshal(ctx, data, s)
	if err := readErr; err != nil {
		t.Fatalf("Load: %v", err)
	}

	snapshottest.DiffSnapshots(t, constructed, loaded)
}

func TestLoad_TypeIDReconstruction(t *testing.T) {
	s := testSchema(t)
	snap := buildSnapshot(t, s,
		mustValidInstance(t, s, "Company", []any{"c1"}, map[string]any{"id": "c1", "title": "Acme"}))

	ctx := context.Background()
	data, _ := snapshot.Marshal(ctx, snap)
	loaded, _ := snapshot.Unmarshal(ctx, data, s)

	companies := slices.Collect(loaded.InstancesOf(tidOf(t, s, "Company")))
	if len(companies) != 1 {
		t.Fatalf("expected 1 Company, got %d", len(companies))
	}

	origType, _ := s.Type("Company")
	if companies[0].TypeID() != origType.ID() {
		t.Error("TypeID should be reconstructed from provided schema")
	}
}

func TestLoad_NullProvenanceRoundTrip(t *testing.T) {
	s := testSchema(t)
	snap := buildSnapshot(t, s,
		mustValidInstance(t, s, "Company", []any{"c1"}, map[string]any{"id": "c1", "title": "Acme"}))

	ctx := context.Background()
	data, _ := snapshot.Marshal(ctx, snap)
	loaded, readErr := snapshot.Unmarshal(ctx, data, s)
	if err := readErr; err != nil {
		t.Fatalf("Load: %v", err)
	}

	companies := slices.Collect(loaded.InstancesOf(tidOf(t, s, "Company")))
	if len(companies) != 1 {
		t.Fatalf("expected 1 Company, got %d", len(companies))
	}

	if !companies[0].Provenance().IsZero() {
		t.Error("expected nil provenance for instance without provenance")
	}
}

func TestMarshalLoad_DuplicateRoundTrip(t *testing.T) {
	s := testSchema(t)
	c1 := mustValidInstance(t, s, "Company", []any{"c1"}, map[string]any{"id": "c1", "title": "Acme"})
	c1dup := mustValidInstance(t, s, "Company", []any{"c1"}, map[string]any{"id": "c1", "title": "Acme Corp"})
	snap := buildSnapshot(t, s, c1, c1dup)

	if len(slices.Collect(snap.Duplicates())) != 1 {
		t.Fatalf("expected 1 duplicate, got %d", len(slices.Collect(snap.Duplicates())))
	}

	ctx := context.Background()
	data, _ := snapshot.Marshal(ctx, snap)
	loaded, readErr := snapshot.Unmarshal(ctx, data, s)
	if err := readErr; err != nil {
		t.Fatalf("Load: %v", err)
	}

	if len(slices.Collect(loaded.Duplicates())) != 1 {
		t.Fatalf("loaded duplicates: expected 1, got %d", len(slices.Collect(loaded.Duplicates())))
	}

	dup := slices.Collect(loaded.Duplicates())[0]
	if dup.Instance().TypeName() != "Company" {
		t.Errorf("duplicate type: got %q, want %q", dup.Instance().TypeName(), "Company")
	}
}

func TestMarshalLoad_UnresolvedRoundTrip(t *testing.T) {
	s := testSchema(t)
	person := mustValidInstanceWithEdge(t, s, "Person", []any{"p1"}, map[string]any{"id": "p1", "name": "Alice"}, "EMPLOYER", [][]any{{"c99"}})
	snap := buildSnapshot(t, s, person)

	if len(slices.Collect(snap.Unresolved())) == 0 {
		t.Fatal("expected unresolved edges")
	}

	ctx := context.Background()
	data, _ := snapshot.Marshal(ctx, snap)
	loaded, readErr := snapshot.Unmarshal(ctx, data, s)
	if err := readErr; err != nil {
		t.Fatalf("Load: %v", err)
	}

	if len(slices.Collect(loaded.Unresolved())) != len(slices.Collect(snap.Unresolved())) {
		t.Errorf("unresolved count: got %d, want %d", len(slices.Collect(loaded.Unresolved())), len(slices.Collect(snap.Unresolved())))
	}
}

func TestMarshalLoad_UnresolvedEdgePropertiesRoundTrip(t *testing.T) {
	s := testSchemaWithEdgeProps(t)
	person := mustValidInstanceWithEdgeProps(t, s, "Person",
		[]any{"p1"}, map[string]any{"id": "p1", "name": "Alice"},
		"EMPLOYER", []any{"c99"},
		map[string]any{"role": "Engineer", "since": int64(2020)})

	snap := buildSnapshot(t, s, person)
	if len(slices.Collect(snap.Unresolved())) != 1 {
		t.Fatalf("expected 1 unresolved edge, got %d", len(slices.Collect(snap.Unresolved())))
	}

	ctx := context.Background()
	data, err := snapshot.Marshal(ctx, snap)
	require.NoError(t, err, "Marshal")
	loaded, err := snapshot.Unmarshal(ctx, data, s)
	require.NoError(t, err, "Load")

	require.Len(t, slices.Collect(loaded.Unresolved()), 1)
	u := slices.Collect(loaded.Unresolved())[0]
	require.Equal(t, graph.ReasonTargetMissing, u.Reason())

	role, ok := u.Property("role")
	require.True(t, ok, "Property(role) should round-trip")
	roleStr, _ := role.AsString()
	require.Equal(t, "Engineer", roleStr)

	since, ok := u.Property("since")
	require.True(t, ok, "Property(since) should round-trip")
	sinceInt, _ := since.AsInt()
	require.Equal(t, int64(2020), sinceInt)

	snapshottest.AssertRoundTrip(t, snap)
}

// [TestMarshalLoad_UnresolvedEdgePropertiesGoldenBytes] holds the same rule over the bytes.
func TestMarshalLoad_MixedResolvedAndUnresolvedEdgeProperties(t *testing.T) {
	s := testSchemaWithEdgeProps(t)

	resolvedCompany := mustValidInstance(t, s, "Company",
		[]any{"c1"}, map[string]any{"id": "c1", "title": "Acme"})

	edgeProps := map[string]any{"role": "Engineer", "since": int64(2020)}

	// personA's EMPLOYER target exists, and personB's does not.
	personA := mustValidInstanceWithEdgeProps(t, s, "Person",
		[]any{"pA"}, map[string]any{"id": "pA", "name": "Alice"},
		"EMPLOYER", []any{"c1"}, edgeProps)
	personB := mustValidInstanceWithEdgeProps(t, s, "Person",
		[]any{"pB"}, map[string]any{"id": "pB", "name": "Bob"},
		"EMPLOYER", []any{"missing"}, edgeProps)

	snap := buildSnapshot(t, s, resolvedCompany, personA, personB)
	require.Len(t, slices.Collect(snap.Edges()), 1, "expected one resolved edge")
	require.Len(t, slices.Collect(snap.Unresolved()), 1, "expected one unresolved edge")

	ctx := context.Background()
	data, err := snapshot.Marshal(ctx, snap)
	require.NoError(t, err)
	loaded, readErr := snapshot.Unmarshal(ctx, data, s)
	require.NoError(t, readErr)

	resolvedProps := slices.Collect(loaded.Edges())[0].Properties().Clone()
	unresolvedProps := slices.Collect(loaded.Unresolved())[0].Properties().Clone()
	require.Equal(t, edgeProps, resolvedProps,
		"resolved edge properties must survive round-trip")
	require.Equal(t, edgeProps, unresolvedProps,
		"unresolved edge properties must survive round-trip and match the resolved shape")
}

func TestLoad_V1Rejected(t *testing.T) {
	s := testSchema(t)
	// The schema hash matches, and the integrity hash is a placeholder the read skips.
	schemaHash := schema.StructuralHash(s)
	doc := fmt.Sprintf(`{"yammm_snapshot":{"version":1,"schema_name":"test","schema_source":"test://test.yammm","schema_hash":%q,"schema_hash_algorithm":1,"integrity_hash":"","features":[]},"types":["Person"],"instances":{"Person":[{"key":["p1"],"properties":{"id":"p1","name":"Alice"},"provenance":null}]},"diagnostics":{"duplicates":[],"unresolved":[{"source_type":"Person","source_key":["p1"],"relation":"EMPLOYER","target_type":"Company","target_key":["c99"],"required":true,"reason":"target_missing"}]}}`, schemaHash)

	ctx := context.Background()
	loaded, result := diagtest.Capture(t, func(warn func(diag.Issue)) (graph.Snapshot, error) {
		return snapshot.Unmarshal(ctx, []byte(doc), s, snapshot.WithIntegrityCheck(false), snapshot.WithWarnings(warn))
	})
	require.True(t, loaded.IsZero(), "a refused document yields no snapshot")
	require.True(t, hasCode(result, diag.E_SNAPSHOT_UNSUPPORTED_VERSION),
		"v1 must be refused with the supported version named: %v", result)
	require.Contains(t, diagtest.Err(result).Error(), "supported: 4")
}

func TestLoad_UnsupportedVersion(t *testing.T) {
	s := testSchema(t)
	schemaHash := schema.StructuralHash(s)
	for _, v := range []int{0, 1, 2, 99} {
		t.Run(fmt.Sprintf("v%d", v), func(t *testing.T) {
			doc := fmt.Sprintf(`{"yammm_snapshot":{"version":%d,"schema_name":"test","schema_source":"test://test.yammm","schema_hash":%q,"schema_hash_algorithm":1,"integrity_hash":"","features":[]},"types":[],"instances":{},"diagnostics":{"duplicates":[],"unresolved":[]}}`, v, schemaHash)

			_, result := diagtest.Capture(t, func(warn func(diag.Issue)) (graph.Snapshot, error) {
				return snapshot.Unmarshal(context.Background(), []byte(doc), s,
					snapshot.WithIntegrityCheck(false), snapshot.WithWarnings(warn))
			})
			require.Error(t, diagtest.Err(result), "version %d must be rejected", v)

			found := false
			for issue := range result.Errors() {
				if issue.Code() == diag.E_SNAPSHOT_UNSUPPORTED_VERSION {
					found = true
					require.Contains(t, issue.Message(), "supported: 4",
						"reject message names the supported version")
				}
			}
			require.True(t, found, "expected E_SNAPSHOT_UNSUPPORTED_VERSION")
		})
	}
}

// fidelitySchema loads a schema with one property of the given declaration.
func fidelitySchema(t *testing.T, propDecl string) (schema.Schema, *instance.Validator) {
	t.Helper()
	src := `schema "PropTest"
type Item {
    id String primary
    val ` + propDecl + `
}`
	s, err := schema.LoadString(t.Context(), src, "proptest")
	require.NoError(t, err, "fidelitySchema: %s", err)
	return s, instance.NewValidator(s)
}

func fidelityRoundTrip(t *testing.T, s schema.Schema, v *instance.Validator, val any) map[string]any {
	t.Helper()
	raw := instance.RawInstance{Properties: map[string]any{"id": "x", "val": val}}
	valid, validateErr := v.ValidateOne(t.Context(), "Item", raw)
	require.NoError(t, validateErr, "validate: %s", validateErr)
	require.False(t, valid.IsZero())

	g := graph.New(s)
	if err := g.Add(t.Context(), valid); err != nil {
		t.Errorf("Add: %v", err)
	}
	snap := g.Snapshot()

	data, err := snapshot.Marshal(t.Context(), snap)
	require.NoError(t, err, "marshal: %s", err)

	loaded, readErr := snapshot.Unmarshal(t.Context(), data, s)
	require.NoError(t, readErr, "load: %s", readErr)

	items := slices.Collect(loaded.InstancesOf(tidOf(t, s, "Item")))
	require.Len(t, items, 1)
	return items[0].Properties().Clone()
}

func TestMarshalLoad_PropertyFidelity(t *testing.T) {
	t.Parallel()

	t.Run("int64_large_value", func(t *testing.T) {
		t.Parallel()
		s, v := fidelitySchema(t, "Integer")
		props := fidelityRoundTrip(t, s, v, int64(9007199254740993))
		assert.Equal(t, int64(9007199254740993), props["val"])
	})

	t.Run("int64_boundary", func(t *testing.T) {
		t.Parallel()
		s, v := fidelitySchema(t, "Integer")
		props := fidelityRoundTrip(t, s, v, int64(math.MaxInt64))
		assert.Equal(t, int64(math.MaxInt64), props["val"])
	})

	t.Run("float_scientific_notation", func(t *testing.T) {
		t.Parallel()
		s, v := fidelitySchema(t, "Float")
		props := fidelityRoundTrip(t, s, v, 1.5e10)
		assert.InDelta(t, 1.5e10, props["val"], 1.0)
	})

	t.Run("whole_float_stays_float", func(t *testing.T) {
		t.Parallel()
		// A whole float is written "1.0", so it reads back as a float64.
		s, v := fidelitySchema(t, "Float")
		raw := instance.RawInstance{Properties: map[string]any{"id": "x", "val": float64(1.0)}}
		valid, validateErr := v.ValidateOne(t.Context(), "Item", raw)
		require.NoError(t, validateErr)

		g := graph.New(s)
		if err := g.Add(t.Context(), valid); err != nil {
			t.Errorf("Add: %v", err)
		}
		snap := g.Snapshot()

		data, err := snapshot.Marshal(t.Context(), snap)
		require.NoError(t, err)
		if !strings.Contains(string(data), `"val":1.0`) {
			t.Fatalf("marshal output lacks %q, so the whole float did not emit in decimal form", `"val":1.0`)
		}
		loaded, readErr := snapshot.Unmarshal(t.Context(), data, s)
		require.NoError(t, readErr)

		items := slices.Collect(loaded.InstancesOf(tidOf(t, s, "Item")))
		require.Len(t, items, 1)
		val, ok := items[0].Properties().Get("val")
		require.True(t, ok)
		got, isFloat := val.Any().(float64)
		if !isFloat {
			t.Fatalf("round trip produced %T, want float64 — the whole float narrowed", val.Any())
		}
		if got != 1.0 {
			t.Errorf("round trip produced %v, want 1.0", got)
		}
	})

	t.Run("boolean_true_false", func(t *testing.T) {
		t.Parallel()
		s, v := fidelitySchema(t, "Boolean")
		props := fidelityRoundTrip(t, s, v, true)
		assert.Equal(t, true, props["val"])

		props = fidelityRoundTrip(t, s, v, false)
		assert.Equal(t, false, props["val"])
	})

	t.Run("string_unicode", func(t *testing.T) {
		t.Parallel()
		s, v := fidelitySchema(t, "String")
		props := fidelityRoundTrip(t, s, v, "café ☕ 你好")
		assert.Equal(t, "café ☕ 你好", props["val"])
	})

	t.Run("list_string", func(t *testing.T) {
		t.Parallel()
		s, v := fidelitySchema(t, "List<String>")
		props := fidelityRoundTrip(t, s, v, []any{"a", "b", "c"})
		list, ok := props["val"].([]any)
		require.True(t, ok, "val should be []any")
		assert.Equal(t, []any{"a", "b", "c"}, list)
	})

	t.Run("list_empty", func(t *testing.T) {
		t.Parallel()
		s, v := fidelitySchema(t, "List<String>")
		props := fidelityRoundTrip(t, s, v, []any{})
		list, ok := props["val"].([]any)
		require.True(t, ok, "val should be []any, not nil")
		assert.Empty(t, list)
	})

	t.Run("vector", func(t *testing.T) {
		t.Parallel()
		s, v := fidelitySchema(t, "Vector[3]")
		props := fidelityRoundTrip(t, s, v, []any{0.1, 0.2, 0.3})
		list, ok := props["val"].([]any)
		require.True(t, ok, "val should be []any")
		assert.Len(t, list, 3)
	})

	t.Run("enum", func(t *testing.T) {
		t.Parallel()
		s, v := fidelitySchema(t, `Enum["active", "inactive"]`)
		props := fidelityRoundTrip(t, s, v, "active")
		assert.Equal(t, "active", props["val"])
	})

	t.Run("date", func(t *testing.T) {
		t.Parallel()
		s, v := fidelitySchema(t, "Date")
		props := fidelityRoundTrip(t, s, v, "2026-03-15")
		assert.Equal(t, "2026-03-15", props["val"])
	})

	t.Run("timestamp", func(t *testing.T) {
		t.Parallel()
		s, v := fidelitySchema(t, "Timestamp")
		props := fidelityRoundTrip(t, s, v, "2026-01-01T00:00:00Z")
		assert.Equal(t, "2026-01-01T00:00:00Z", props["val"])
	})

	// The graph holds the canonical string whichever form the caller gave.
	t.Run("timestamp_from_time_returns_a_string", func(t *testing.T) {
		t.Parallel()
		s, v := fidelitySchema(t, "Timestamp")
		props := fidelityRoundTrip(t, s, v, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
		assert.Equal(t, "2026-01-01T00:00:00Z", props["val"],
			"a time.Time-valued Timestamp stores its canonical text")
	})

	t.Run("date_from_time_returns_a_string", func(t *testing.T) {
		t.Parallel()
		s, v := fidelitySchema(t, "Date")
		props := fidelityRoundTrip(t, s, v, time.Date(2026, 3, 15, 12, 0, 0, 0, time.UTC))
		assert.Equal(t, "2026-03-15", props["val"],
			"a time.Time-valued Date stores its calendar day")
	})

	t.Run("uuid_from_uuid_returns_a_string", func(t *testing.T) {
		t.Parallel()
		s, v := fidelitySchema(t, "UUID")
		const id = "0a35ef0f-9d40-4b6b-a0a1-0d1a5a0e1f2b"
		props := fidelityRoundTrip(t, s, v, uuid.MustParse(id))
		assert.Equal(t, id, props["val"],
			"a uuid.UUID-valued UUID stores its canonical lowercase text")
	})

	t.Run("pattern", func(t *testing.T) {
		t.Parallel()
		s, v := fidelitySchema(t, `Pattern["^[^@]+@[^@]+$"]`)
		props := fidelityRoundTrip(t, s, v, "test@example.com")
		assert.Equal(t, "test@example.com", props["val"])
	})
}

func TestWriteFile_TmpSuffixConstant(t *testing.T) {
	assert.Equal(t, ".tmp", snapshot.TmpSuffix)
}

// assertNoStagingFiles fails when a file under dir ends in TmpSuffix. A missing dir holds none.
func assertNoStagingFiles(t *testing.T, dir string) {
	t.Helper()
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(d.Name(), snapshot.TmpSuffix) {
			t.Errorf("staging file left behind: %s", p)
		}
		return nil
	})
	require.NoError(t, err)
}

func TestWriteFile_HappyPath(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "snap.ys")
	data := []byte("hello-world-payload")

	require.NoError(t, snapshot.WriteFile(path, data))

	got, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, data, got)
	assertNoStagingFiles(t, dir)
}

func TestWriteFile_OverwriteExisting(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "snap.ys")

	first := []byte("first-content")
	require.NoError(t, snapshot.WriteFile(path, first))

	second := []byte("second-content-different-length")
	require.NoError(t, snapshot.WriteFile(path, second))

	got, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, second, got, "second WriteFile should fully overwrite the first content via rename semantics")
	assertNoStagingFiles(t, dir)
}

func TestWriteFile_CreateFailsOnNonexistentDirectory(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "no-such-dir", "snap.ys")

	err := snapshot.WriteFile(path, []byte("payload"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "create temp", "error should be tagged with the failing step")
	require.ErrorIs(t, err, fs.ErrNotExist, "wrapped cause should be fs.ErrNotExist")
	assertNoStagingFiles(t, dir)
}

func TestWriteFile_RenameFailsCleansUpTmp(t *testing.T) {
	dir := t.TempDir()
	// A non-empty directory at path makes the rename fail on every host.
	path := filepath.Join(dir, "occupied")
	require.NoError(t, os.Mkdir(path, 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(path, "sentinel"), []byte("x"), 0o600))

	err := snapshot.WriteFile(path, []byte("payload"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "rename temp to final", "error should surface the rename step")
	assertNoStagingFiles(t, dir)
}

func TestWriteFile_EmptyData(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "empty.ys")

	require.NoError(t, snapshot.WriteFile(path, []byte{}))

	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, int64(0), info.Size(), "zero-length data should produce a zero-byte file, not a special case")
	assertNoStagingFiles(t, dir)
}

func TestWriteFile_ConcurrentDistinctPaths(t *testing.T) {
	dir := t.TempDir()

	letters := []byte{'A', 'B', 'C', 'D', 'E', 'F', 'G', 'H'}
	const n = 8
	var wg sync.WaitGroup
	writeErrs := make([]error, n)
	for i := range n {
		wg.Go(func() {
			path := filepath.Join(dir, fmt.Sprintf("snap-%d.ys", i))
			payload := bytes.Repeat([]byte{letters[i]}, 32)
			writeErrs[i] = snapshot.WriteFile(path, payload)
		})
	}
	wg.Wait()
	for i, err := range writeErrs {
		require.NoError(t, err, "goroutine %d write", i)
	}

	for i := range n {
		path := filepath.Join(dir, fmt.Sprintf("snap-%d.ys", i))
		got, err := os.ReadFile(path)
		require.NoError(t, err)
		expected := bytes.Repeat([]byte{letters[i]}, 32)
		assert.Equal(t, expected, got, "goroutine %d's write should not be corrupted by a sibling", i)
	}
	assertNoStagingFiles(t, dir)
}

// The contenders differ in length, so a write that reaches the committed file after its rename shows as a
// mix.
func TestWriteFile_ConcurrentSamePath(t *testing.T) {
	letters := []byte("ABCDEFGH")
	contenders := make([][]byte, len(letters))
	for i, l := range letters {
		contenders[i] = bytes.Repeat([]byte{l}, 16<<i)
	}
	for round := range 200 {
		dir := t.TempDir()
		path := filepath.Join(dir, "racy.ys")
		errs := make([]error, len(contenders))
		var wg sync.WaitGroup
		for i := range contenders {
			wg.Go(func() { errs[i] = snapshot.WriteFile(path, contenders[i]) })
		}
		wg.Wait()

		var successes int
		for i, err := range errs {
			if err == nil {
				successes++
				continue
			}
			assert.Contains(t, err.Error(), "rename temp to final", "round %d: writer %d failed before its rename", round, i)
		}
		require.GreaterOrEqual(t, successes, 1, "round %d: no writer committed", round)

		got, err := os.ReadFile(path)
		require.NoError(t, err)
		if !slices.ContainsFunc(contenders, func(c []byte) bool { return bytes.Equal(got, c) }) {
			t.Fatalf("round %d: the committed file (%d bytes) matches no writer", round, len(got))
		}
		assertNoStagingFiles(t, dir)
	}
}

// The test holds path+TmpSuffix open, as a concurrent writer could, and writes through it after WriteFile
// returns.
func TestWriteFile_HeldStagingFileLeavesTheCommitUnchanged(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "snap.ys")
	held, err := os.OpenFile(path+snapshot.TmpSuffix, os.O_RDWR|os.O_CREATE, 0o600)
	require.NoError(t, err)
	defer held.Close()

	data := []byte("committed-payload")
	require.NoError(t, snapshot.WriteFile(path, data))

	_, err = held.Write([]byte("sibling"))
	require.NoError(t, err)

	got, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, data, got)
}

// The file can belong to a live writer.
func TestWriteFile_LeavesAnotherWritersStagingFileAlone(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "snap.ys")
	residue := path + snapshot.TmpSuffix
	require.NoError(t, os.WriteFile(residue, []byte("residue"), 0o600))

	fresh := []byte("fresh-content")
	require.NoError(t, snapshot.WriteFile(path, fresh))

	got, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, fresh, got)

	kept, err := os.ReadFile(residue)
	require.NoError(t, err, "WriteFile removed a staging file it did not create")
	assert.Equal(t, []byte("residue"), kept)
}

func TestMarshal_GoldenBytes(t *testing.T) {
	s := testSchema(t)
	snap := buildSnapshot(
		t, s,
		mustValidInstance(t, s, "Person", []any{"p1"}, map[string]any{"name": "Alice"}),
		mustValidInstance(t, s, "Company", []any{"c1"}, map[string]any{"title": "Acme"}),
		mustValidInstanceWithEdge(t, s, "Person", []any{"p2"}, map[string]any{"name": "Bob"},
			"EMPLOYER", [][]any{{"c1"}}),
		mustValidInstanceWithEdge(t, s, "Person", []any{"p3"}, map[string]any{"name": "Cara"},
			"EMPLOYER", [][]any{{"c-missing"}}),
	)

	data, err := snapshot.Marshal(t.Context(), snap, snapshot.WithIndent("\t"))
	require.NoError(t, err)
	yammmtest.Golden(t, "marshal_representative.ys", data)
}
