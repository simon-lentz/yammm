package snapshot_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/schematest"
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
	return schematest.Valid(t, s, typeName, keyedProps(t, s, typeName, pk, props))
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
	return schematest.Valid(t, s, typeName, data)
}

func mustValidInstanceWithEdgeProps(t *testing.T, s schema.Schema, typeName string, pk []any, props map[string]any, relName string, targetKey []any, edgeProps map[string]any) instance.ValidInstance {
	t.Helper()
	data := keyedProps(t, s, typeName, pk, props)
	field, obj := edgeInput(t, s, typeName, relName, targetKey, edgeProps)
	data[field] = obj
	return schematest.Valid(t, s, typeName, data)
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
