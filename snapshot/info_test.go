package snapshot_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/raceskip"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/snapshot"
)

func TestStat_InstanceCountsKeyedByIdentity(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s := loadSources(t, "identity")
	built, localBeacon, importedBeacon := sameNameBeacons(t, s)

	data := mustMarshal(t, built)
	info, readErr2 := snapshot.Stat(ctx, data)
	require.NoError(t, readErr2)

	localRef := snapshot.TypeRef{Schema: schemaNameOf(t, s, localBeacon), Name: localBeacon.Name()}
	baseRef := snapshot.TypeRef{Schema: schemaNameOf(t, s, importedBeacon), Name: importedBeacon.Name()}
	require.NotEqual(t, baseRef, localRef, "fixture is vacuous: the two Beacons share one TypeRef")
	assert.Equal(t, 1, info.InstanceCounts[localRef])
	assert.Equal(t, 1, info.InstanceCounts[baseRef])
	assert.Equal(t, 2, info.TotalInstances)
	sum := 0
	for _, c := range info.InstanceCounts {
		sum += c
	}
	assert.Equal(t, info.TotalInstances, sum)
}

const typeRefRendered = "a#Person"

func sampleTypeRef() snapshot.TypeRef {
	return snapshot.TypeRef{Schema: "a", Name: "Person"}
}

// schema.TypeID renders "path:name", and TypeRef "schema#name".
func TestTypeRef_RendersSchemaHashName(t *testing.T) {
	t.Parallel()
	ref := sampleTypeRef()

	assert.Equal(t, typeRefRendered, ref.String())
	text, err := ref.MarshalText()
	require.NoError(t, err)
	assert.Equal(t, typeRefRendered, string(text))
}

// A map[TypeRef]int has no JSON encoding without a text marshaler for its key.
func TestTypeRef_SerializesAsAStringKey(t *testing.T) {
	t.Parallel()

	enc, err := json.Marshal(map[snapshot.TypeRef]int{sampleTypeRef(): 2})
	require.NoError(t, err)
	assert.Equal(t, `{"`+typeRefRendered+`":2}`, string(enc))

	list, err := json.Marshal([]snapshot.TypeRef{sampleTypeRef()})
	require.NoError(t, err)
	assert.Equal(t, `["`+typeRefRendered+`"]`, string(list))
}

// A type name holds no '#', so the rendering is injective over the values yammm produces, but not over an
// arbitrary TypeRef. docs/API.md states that TypeRef is write-only.
func TestTypeRef_IsWriteOnly(t *testing.T) {
	t.Parallel()

	var ref snapshot.TypeRef
	require.Error(t, json.Unmarshal([]byte(`"`+typeRefRendered+`"`), &ref))

	var info snapshot.Header
	assert.Error(t, json.Unmarshal([]byte(`{"Types":["`+typeRefRendered+`"]}`), &info))
}

// schemaNameOf returns the declared name of the closure member that declares id.
func schemaNameOf(t *testing.T, s schema.Schema, id schema.TypeID) string {
	t.Helper()
	for cs := range s.Closure() {
		if cs.SourceID() == id.SchemaPath() {
			return cs.Name()
		}
	}
	require.Fail(t, "no closure member declares the type", id.String())
	return ""
}

func TestStat_ReportsAnUnresolvableInstancesEntry(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s := loadSchema(t, "test_comp")
	data := v3Doc(t)

	rows := len(wireTypeTable(t, data))
	edited := editOnce(t, data, fmt.Sprintf(`{"type":%d,"items":`, tableRow(t, string(data), "Parent")), fmt.Sprintf(`{"type":%d,"items":`, rows+3))

	// The clean document is the control.
	clean, err := snapshot.Stat(ctx, data)
	require.NoError(t, err)
	require.NotZero(t, clean.TotalInstances, "fixture is vacuous: Info counts no instances in the unedited document")

	_, err = snapshot.Unmarshal(ctx, edited, s, snapshot.WithIntegrityCheck(false))
	require.Error(t, err)

	info, infoRes := statIssues(t, edited)
	assert.True(t, infoRes.HasCode(snapshot.E_SNAPSHOT_MALFORMED), "Info summarized an out-of-range instances row without %s: %v", snapshot.E_SNAPSHOT_MALFORMED, infoRes)
	if info != nil {
		assert.Less(t, info.TotalInstances, clean.TotalInstances, "the document misses a group")
	}
}

// A copy of the header's bytes costs one more header, which a metadata value of 1 MiB makes the bulk of the
// cost.
func TestReadHeader_AllocatesNoCopyOfTheHeader(t *testing.T) {
	// The race detector changes what the runtime allocates.
	raceskip.Skip(t)
	ctx := t.Context()
	const size = 1 << 20
	data := makeSnapshotBytes(t, snapshot.WithMetadata(map[string]string{"big": strings.Repeat("x", size)}))

	read := func() uint64 {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_, err := snapshot.ReadHeader(ctx, bytes.NewReader(data))
		require.NoError(t, err)
		runtime.ReadMemStats(&after)
		return after.TotalAlloc - before.TotalAlloc
	}
	read()
	assert.LessOrEqual(t, float64(read())/size, 9.5)
}

func TestStat_AnEdgeListUnderAnUndeclaredRelationDoesNotPanic(t *testing.T) {
	_, g := copiesGraph(t)
	data := mustMarshal(t, g.Snapshot())
	const anchor = `"key":["o2"],`
	require.Contains(t, string(data), anchor)
	edited := editOnce(t, string(data), anchor, anchor+`"edges":{"NOPE":[]},`)
	info, res := statIssues(t, edited)
	assert.NotNil(t, info)
	assert.Equal(t, 1, res.Len(), "%s", res)
}

func TestReadHeader_ReturnsTheHeaderMarshalWrote(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	at := time.Date(2026, 4, 16, 14, 30, 0, 0, time.UTC)
	metadata := map[string]string{"pipeline": "catalog.book_ingest", "extraction_complete": "true"}
	for name, c := range map[string]struct {
		opts      []snapshot.Option
		metadata  map[string]string
		createdAt time.Time
	}{
		"no option":           {},
		"metadata and a time": {[]snapshot.Option{snapshot.WithMetadata(metadata), snapshot.WithCreatedAt(at)}, metadata, at},
	} {
		data := makeSnapshotBytes(t, c.opts...)
		header, err := snapshot.ReadHeader(ctx, bytes.NewReader(data))
		require.NoError(t, err, name)
		assert.Equal(t, 4, header.Version, name)
		assert.Equal(t, "test", header.SchemaName, name)
		assert.Equal(t, schema.StructuralHash(loadSchema(t, "test")), header.SchemaHash, name)
		assert.Equal(t, string(integrityHashValue.FindSubmatch(data)[1]), header.IntegrityHash, name)
		assert.Equal(t, []snapshot.TypeRef{{Schema: "test", Name: "Company"}, {Schema: "test", Name: "Person"}}, header.Types, name)
		assert.Equal(t, c.metadata, header.Metadata, name)
		assert.True(t, c.createdAt.Equal(header.CreatedAt), "%s: %s", name, header.CreatedAt)
		info, err := snapshot.Stat(ctx, data)
		require.NoError(t, err, name)
		assert.Equal(t, info.Header, *header, name)
	}
}

func TestReadHeader_DoesNotVerifyTheIntegrityHash(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	data := makeSnapshotBytes(t)
	header, err := snapshot.ReadHeader(ctx, bytes.NewReader(editOnce(t, data, `"Acme"`, `"Acmf"`)))
	require.NoError(t, err)
	assert.Equal(t, string(integrityHashValue.FindSubmatch(data)[1]), header.IntegrityHash)
}

func TestReadHeader_ReportsACancellationAsFatal(t *testing.T) {
	t.Parallel()
	data := makeSnapshotBytes(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := snapshot.ReadHeader(ctx, bytes.NewReader(data))
	require.Error(t, err)
	res := diagtest.Failures(t, err)
	assert.Equal(t, map[diag.Code]int{diag.E_CONTEXT_CANCELLED: 1}, res.CodeCounts(diag.Fatal), "%s", res)
}

func TestHeader_SchemaHashMatches(t *testing.T) {
	s := loadSchema(t, "test")
	realHash := schema.StructuralHash(s)
	require.NotEmpty(t, realHash, "precondition: schema.StructuralHash should return non-empty")

	otherHash := schema.StructuralHash(loadSchema(t, "attwire"))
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

func TestStat_CountsEachSectionAndStatesTheSchemaName(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "rd")
	doc := readerDoc(t, s,
		map[string]any{
			"$type": "Person", "id": "p1", "boss": map[string]any{"_target_id": "p1"},
			"friends": []any{map[string]any{"_target_id": "p8"}, map[string]any{"_target_id": "p9"}},
		},
		map[string]any{"$type": "Person", "id": "p1", "boss": map[string]any{"_target_id": "p1"}, "friends": []any{map[string]any{"_target_id": "p1"}}},
	)
	snap, readErr := snapshot.Unmarshal(t.Context(), []byte(doc), s)
	require.NoError(t, readErr)
	dups, unresolved := len(slices.Collect(snap.Duplicates())), len(slices.Collect(snap.Unresolved()))
	require.Equal(t, 1, dups)
	require.Equal(t, 2, unresolved)

	info, readErr := snapshot.Stat(t.Context(), []byte(doc))
	require.NoError(t, readErr)
	assert.Equal(t, dups, info.DuplicateCount)
	assert.Equal(t, unresolved, info.UnresolvedCount)
	assert.Equal(t, map[snapshot.TypeRef]int{{Schema: "rd", Name: "Person"}: 1}, info.InstanceCounts)
	assert.Equal(t, 1, info.TotalInstances)
	assert.Equal(t, 1, info.TotalEdges)
	assert.Equal(t, snapshot.IntegrityOK, info.IntegrityStatus)

	var wire struct {
		Header struct {
			SchemaName string `json:"schema_name"`
		} `json:"yammm_snapshot"`
	}
	require.NoError(t, json.Unmarshal([]byte(doc), &wire))
	require.NotEmpty(t, wire.Header.SchemaName)
	hdr, readErr2 := snapshot.ReadHeader(t.Context(), strings.NewReader(doc))
	require.NoError(t, readErr2)
	assert.Equal(t, wire.Header.SchemaName, info.SchemaName)
	assert.Equal(t, wire.Header.SchemaName, hdr.SchemaName)
}

func TestIntegrityStatus_NamesEachStatusAndNotTheZero(t *testing.T) {
	t.Parallel()
	for status, want := range map[snapshot.IntegrityStatus]string{
		0: "IntegrityStatus(0)", snapshot.IntegrityOK: "ok", snapshot.IntegrityMismatch: "mismatch",
	} {
		assert.Equal(t, want, status.String())
	}
}

func TestStat_StoresAtMostOneHundredIssues(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "rd")
	friends := make([]any, 150)
	for i := range friends {
		friends[i] = map[string]any{"_target_id": "missing" + strings.Repeat("x", i)}
	}
	doc := readerDoc(t, s,
		map[string]any{"$type": "Person", "id": "p1", "boss": map[string]any{"_target_id": "p1"}, "friends": friends})
	require.Equal(t, 150, strings.Count(doc, `"reason":"target_missing"`))
	bogus := rehashDocument(t, []byte(strings.ReplaceAll(doc, `"reason":"target_missing"`, `"reason":"bogus"`)))

	_, res := statIssues(t, bogus)
	assert.Equal(t, 100, res.Len())
	assert.Equal(t, 50, res.DroppedCount())
}

func TestStat_ReturnsAnInfoBesideABodyFailure(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	data := makeSnapshotBytes(t)

	info, err := snapshot.Stat(ctx, editOnce(t, data, `"Alice"`, `"Alicf"`))
	require.ErrorIs(t, err, snapshot.E_SNAPSHOT_INTEGRITY_MISMATCH)
	require.NotNil(t, info, "Stat of an edited body")
	assert.Equal(t, snapshot.IntegrityMismatch, info.IntegrityStatus)
	assert.Equal(t, 2, info.TotalInstances)

	info, err = snapshot.Stat(ctx, editOnce(t, data, `"version":`, `"versiom":`))
	require.Error(t, err, "Stat of a refused header")
	assert.Nil(t, info, "Stat of a refused header")
}
