package snapshot_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/simon-lentz/yammm/internal/yammmtest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/snapshot"
)

//nolint:contextcheck // buildSnapshot is a shared test helper that uses context.Background() internally; threading ctx through would cascade to every snapshot test.
func makeSnapshotBytes(ctx context.Context, t *testing.T, opts ...snapshot.Option) []byte {
	t.Helper()
	s := testSchema(t)
	snap := buildSnapshot(
		t, s,
		mustValidInstance(t, s, "Person", []any{"p1"}, map[string]any{"name": "Alice"}),
		mustValidInstance(t, s, "Company", []any{"c1"}, map[string]any{"title": "Acme"}),
	)
	data, err := snapshot.Marshal(ctx, snap, opts...)
	require.NoError(t, err, "Marshal")
	return data
}

func TestUpdateMetadata_HappyPath(t *testing.T) {
	ctx := context.Background()
	data := makeSnapshotBytes(ctx, t, snapshot.WithMetadata(map[string]string{"pre": "existing"}))

	out, err := snapshot.UpdateMetadata(ctx, data, yammmtest.ReplaceMetadata(map[string]string{"phase": "link", "pre": "existing"}))
	require.NoError(t, err)

	loaded, readErr := snapshot.ReadHeader(ctx, bytes.NewReader(out))
	require.NoError(t, readErr)
	assert.Equal(t, "link", loaded.Metadata["phase"])
	assert.Equal(t, "existing", loaded.Metadata["pre"])
}

func TestUpdateMetadata_Idempotence(t *testing.T) {
	ctx := context.Background()
	data := makeSnapshotBytes(ctx, t, snapshot.WithMetadata(map[string]string{"k": "v", "phase": "link"}))
	header, err := snapshot.ReadHeader(ctx, bytes.NewReader(data))
	require.NoError(t, err)

	out, readErr := snapshot.UpdateMetadata(ctx, data, yammmtest.ReplaceMetadata(header.Metadata))
	require.NoError(t, readErr)
	assert.True(t, bytes.Equal(data, out),
		"idempotent UpdateMetadata should produce byte-identical output")
}

func TestUpdateMetadata_CrossCheckVsLoadMarshal(t *testing.T) {
	ctx := context.Background()
	s := testSchema(t)
	fixedTime := time.Date(2026, 4, 17, 12, 0, 0, 0, time.UTC)

	variants := []struct {
		name string
		opts []snapshot.Option
	}{
		{"compact", nil},
		{"indent2sp", []snapshot.Option{snapshot.WithIndent("  ")}},
		{"indentTab", []snapshot.Option{snapshot.WithIndent("\t")}},
		{"compact+createdAt", []snapshot.Option{snapshot.WithCreatedAt(fixedTime)}},
		{"indent2sp+createdAt", []snapshot.Option{snapshot.WithIndent("  "), snapshot.WithCreatedAt(fixedTime)}},
	}

	newMeta := map[string]string{"phase": "link", "pipeline_completed": "true"}

	for _, v := range variants {
		t.Run(v.name, func(t *testing.T) {
			original := makeSnapshotBytes(ctx, t, v.opts...)
			fast, err := snapshot.UpdateMetadata(ctx, original, yammmtest.ReplaceMetadata(newMeta))
			require.NoError(t, err)

			loaded, readErr := snapshot.Unmarshal(ctx, original, s)
			require.NoError(t, readErr)
			marshalOpts := append([]snapshot.Option{}, v.opts...)
			marshalOpts = append(marshalOpts, snapshot.WithMetadata(newMeta))
			slow, readErr2 := snapshot.Marshal(ctx, loaded, marshalOpts...)
			require.NoError(t, readErr2)

			assert.True(t, bytes.Equal(fast, slow),
				"fast/slow divergence for %s:\n  fast len=%d\n  slow len=%d",
				v.name, len(fast), len(slow))
		})
	}
}

func TestUpdateMetadata_IndentPreservation(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name   string
		indent string
	}{
		{"compact", ""},
		{"2-space", "  "},
		{"tab", "\t"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var opts []snapshot.Option
			if tc.indent != "" {
				opts = []snapshot.Option{snapshot.WithIndent(tc.indent)}
			}
			data := makeSnapshotBytes(ctx, t, opts...)
			out, err := snapshot.UpdateMetadata(ctx, data, yammmtest.ReplaceMetadata(map[string]string{"phase": "link"}))
			require.NoError(t, err)

			if tc.indent == "" {
				assert.False(t, bytes.Contains(out, []byte("\n")),
					"compact input must round-trip as compact output")
			} else {
				assert.True(t, bytes.Contains(out, []byte("\n"+tc.indent)),
					"indented output must preserve indent unit %q", tc.indent)
			}
		})
	}
}

func TestUpdateMetadata_RoundTripBodyBytesVerbatim(t *testing.T) {
	ctx := context.Background()
	data := makeSnapshotBytes(ctx, t)

	origOffset := bodyOffsetOf(t, data)
	origSuffix := data[origOffset:]

	out, err := snapshot.UpdateMetadata(ctx, data, yammmtest.ReplaceMetadata(map[string]string{"phase": "link"}))
	require.NoError(t, err)

	outOffset := bodyOffsetOf(t, out)
	outSuffix := out[outOffset:]
	assert.True(t, bytes.Equal(origSuffix, outSuffix),
		"body suffix must be preserved byte-for-byte")
}

func TestUpdateMetadata_HashEquivalence(t *testing.T) {
	ctx := context.Background()
	s := testSchema(t)
	data := makeSnapshotBytes(ctx, t)

	out, err := snapshot.UpdateMetadata(ctx, data, yammmtest.ReplaceMetadata(map[string]string{"phase": "link"}))
	require.NoError(t, err)

	_, readErr := snapshot.Unmarshal(ctx, out, s)
	require.NoError(t, readErr, "Load must accept UpdateMetadata output")
}

func TestUpdateMetadata_CreatedAtPreserved(t *testing.T) {
	ctx := context.Background()
	fixedTime := time.Date(2026, 4, 17, 12, 0, 0, 0, time.UTC)
	data := makeSnapshotBytes(ctx, t, snapshot.WithCreatedAt(fixedTime))
	origHeader, err := snapshot.ReadHeader(ctx, bytes.NewReader(data))
	require.NoError(t, err)
	require.NotEmpty(t, origHeader.CreatedAt)

	out, readErr := snapshot.UpdateMetadata(ctx, data, yammmtest.ReplaceMetadata(map[string]string{"phase": "link"}))
	require.NoError(t, readErr)

	outHeader, err := snapshot.ReadHeader(ctx, bytes.NewReader(out))
	require.NoError(t, err)
	assert.Equal(t, origHeader.CreatedAt, outHeader.CreatedAt,
		"CreatedAt must be preserved byte-for-byte when no override is provided")
}

func TestUpdateMetadata_EmptyMetadata(t *testing.T) {
	ctx := context.Background()

	t.Run("populated->nil", func(t *testing.T) {
		data := makeSnapshotBytes(ctx, t, snapshot.WithMetadata(map[string]string{"k": "v"}))
		out, err := snapshot.UpdateMetadata(ctx, data, yammmtest.ReplaceMetadata(nil))
		require.NoError(t, err)
		header, readErr := snapshot.ReadHeader(ctx, bytes.NewReader(out))
		require.NoError(t, readErr)
		assert.Empty(t, header.Metadata, "nil newMeta must clear metadata (omitempty)")
	})

	t.Run("nil->populated", func(t *testing.T) {
		data := makeSnapshotBytes(ctx, t)
		out, err := snapshot.UpdateMetadata(ctx, data, yammmtest.ReplaceMetadata(map[string]string{"phase": "link"}))
		require.NoError(t, err)
		header, readErr := snapshot.ReadHeader(ctx, bytes.NewReader(out))
		require.NoError(t, readErr)
		assert.Equal(t, "link", header.Metadata["phase"])
	})

	t.Run("emptyMap->omitted", func(t *testing.T) {
		data := makeSnapshotBytes(ctx, t, snapshot.WithMetadata(map[string]string{"k": "v"}))
		out, err := snapshot.UpdateMetadata(ctx, data, yammmtest.ReplaceMetadata(map[string]string{}))
		require.NoError(t, err)
		header, readErr := snapshot.ReadHeader(ctx, bytes.NewReader(out))
		require.NoError(t, readErr)
		assert.Empty(t, header.Metadata, "empty map must clear metadata (omitempty)")
	})
}

func TestUpdateMetadata_TamperingDetected(t *testing.T) {
	ctx := context.Background()
	s := testSchema(t)
	data := makeSnapshotBytes(ctx, t, snapshot.WithMetadata(map[string]string{"k": "v"}))

	out, err := snapshot.UpdateMetadata(ctx, data, yammmtest.ReplaceMetadata(map[string]string{"phase": "link"}))
	require.NoError(t, err)

	offset := bodyOffsetOf(t, out) + 10
	require.Less(t, offset, int64(len(out)), "offset in bounds")
	out[offset] ^= 0x01

	_, readErr := snapshot.Unmarshal(ctx, out, s)
	require.Error(t, readErr, "tampered body should fail Load")
}

func TestUpdateMetadata_MalformedInput(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name string
		data []byte
	}{
		{"empty", []byte{}},
		{"just opening brace", []byte("{")},
		{"not json", []byte("not a json document at all")},
		{"missing yammm_snapshot key", []byte(`{"types":["Person"]}`)},
		{"wrong first key", []byte(`{"types":["Person"],"yammm_snapshot":{}}`)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := snapshot.UpdateMetadata(ctx, tc.data, yammmtest.ReplaceMetadata(map[string]string{"k": "v"}))
			require.Error(t, err, "malformed input must produce diagnostics")
			require.ErrorIs(t, err, diag.E_SNAPSHOT_MALFORMED,
				"expected E_SNAPSHOT_MALFORMED, got: %v", err)
		})
	}
}

func TestUpdateMetadata_Cancellation(t *testing.T) {
	data := makeSnapshotBytes(context.Background(), t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := snapshot.UpdateMetadata(ctx, data, yammmtest.ReplaceMetadata(map[string]string{"phase": "link"}))
	require.Error(t, err)
	require.ErrorIs(t, err, diag.E_CONTEXT_CANCELLED)
}

func TestUpdateMetadata_ConcurrentAccess(t *testing.T) {
	ctx := context.Background()
	data := makeSnapshotBytes(ctx, t, snapshot.WithMetadata(map[string]string{"k": "v"}))

	// A byte array avoids gosec's G115 on an int-to-rune conversion.
	workerLabels := []byte{'A', 'B', 'C', 'D', 'E', 'F', 'G', 'H'}
	const N = 8
	var wg sync.WaitGroup
	wg.Add(N)
	errCh := make(chan error, N)
	for i := range N {
		go func(idx int) {
			defer wg.Done()
			meta := map[string]string{"worker": string(workerLabels[idx : idx+1])}
			out, err := snapshot.UpdateMetadata(ctx, data, yammmtest.ReplaceMetadata(meta))
			if err != nil {
				errCh <- err
				return
			}
			if len(out) == 0 {
				errCh <- assert.AnError
				return
			}
		}(i)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Errorf("concurrent worker error: %v", err)
	}
}

// The header decode refuses it before any offset is read.
func TestUpdateMetadata_RefusesADocumentThatEndsAtTheHeader(t *testing.T) {
	ctx := context.Background()
	header := fmt.Sprintf(`{"yammm_snapshot":{"version":4,"schema_name":"x","schema_hash":"h","schema_hash_algorithm":%d,"integrity_hash":"","features":[]}`, schema.StructuralHashVersion)
	_, err := snapshot.UpdateMetadata(ctx, []byte(header+`}`), yammmtest.ReplaceMetadata(map[string]string{"k": "v"}))
	if !errors.Is(err, diag.E_SNAPSHOT_MALFORMED) {
		t.Errorf("a document with no types key drew %v, want %s", err, diag.E_SNAPSHOT_MALFORMED)
	}
}

func TestUpdateMetadata_GoldenCorpus(t *testing.T) {
	ctx := context.Background()
	s := testSchema(t)

	dir := goldenDir(t)
	entries, err := os.ReadDir(dir)
	require.NoError(t, err, "golden dir must exist")
	require.NotEmpty(t, entries, "golden corpus must have at least one fixture")

	newMeta := map[string]string{"phase": "link"}

	foundAny := false
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".ys") {
			continue
		}
		foundAny = true
		t.Run(e.Name(), func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join(dir, e.Name()))
			require.NoError(t, err)

			out, readErr := snapshot.UpdateMetadata(ctx, data, yammmtest.ReplaceMetadata(newMeta))
			require.NoError(t, readErr, "UpdateMetadata on %s", e.Name())

			_, readErr2 := snapshot.Unmarshal(ctx, out, s)
			require.NoError(t, readErr2, "Load of UpdateMetadata output for %s", e.Name())

			header, headerRes := snapshot.ReadHeader(ctx, bytes.NewReader(out))
			require.NoError(t, headerRes)
			assert.Equal(t, "link", header.Metadata["phase"])
		})
	}
	require.True(t, foundAny, "corpus dir must contain at least one .ys fixture")
}

func TestUpdateMetadata_BestEffortIndent(t *testing.T) {
	ctx := context.Background()
	data := makeSnapshotBytes(ctx, t, snapshot.WithIndent("  "))
	mutated := bytes.Replace(data, []byte("{\n  \"yammm_snapshot\": "), []byte("{ \"yammm_snapshot\": "), 1)
	require.NotEqual(t, string(data), string(mutated), "mutation must have landed")
	mutated = rehashDocument(t, mutated)

	out, err := snapshot.UpdateMetadata(ctx, mutated, yammmtest.ReplaceMetadata(map[string]string{"phase": "link"}))
	require.NoError(t, err, "best-effort should not fail")
	_, readErr := snapshot.ReadHeader(ctx, bytes.NewReader(out))
	require.NoError(t, readErr)
}

func TestUpdateMetadata_CrossMarshalParityProperty(t *testing.T) {
	ctx := context.Background()
	s := testSchema(t)
	fixedTime := time.Date(2026, 4, 17, 12, 0, 0, 0, time.UTC)

	snaps := []struct {
		name string
		snap graph.Snapshot
	}{
		{"empty", buildSnapshot(t, s)},
		{"populated", buildSnapshot(
			t, s,
			mustValidInstance(t, s, "Person", []any{"p1"}, map[string]any{"name": "Alice"}),
			mustValidInstance(t, s, "Person", []any{"p2"}, map[string]any{"name": "Bob"}),
			mustValidInstance(t, s, "Company", []any{"c1"}, map[string]any{"title": "Acme"}),
		)},
	}

	optionVariants := [][]snapshot.Option{
		nil,
		{snapshot.WithIndent("  ")},
		{snapshot.WithIndent("\t")},
		{snapshot.WithCreatedAt(fixedTime)},
		{snapshot.WithIndent("  "), snapshot.WithCreatedAt(fixedTime)},
		{snapshot.WithMetadata(map[string]string{"seed": "value"})},
		{snapshot.WithIndent("\t"), snapshot.WithMetadata(map[string]string{"seed": "value"})},
	}

	newMeta := map[string]string{"phase": "link", "pipeline_completed": "true"}

	for _, sn := range snaps {
		for optIdx, opts := range optionVariants {
			label := sn.name + "/opts" + string(rune('0'+optIdx))
			t.Run(label, func(t *testing.T) {
				data, err := snapshot.Marshal(ctx, sn.snap, opts...)
				require.NoError(t, err)

				out, readErr := snapshot.UpdateMetadata(ctx, data, yammmtest.ReplaceMetadata(newMeta))
				require.NoError(t, readErr)

				_, readErr2 := snapshot.Unmarshal(ctx, out, s)
				require.NoError(t, readErr2)

				header, headerRes := snapshot.ReadHeader(ctx, bytes.NewReader(out))
				require.NoError(t, headerRes)
				assert.Equal(t, "link", header.Metadata["phase"])
				assert.Equal(t, "true", header.Metadata["pipeline_completed"])
			})
		}
	}
}

// bodyOffsetOf returns the offset of the first byte after the yammm_snapshot header value.
func bodyOffsetOf(t *testing.T, data []byte) int64 {
	t.Helper()
	require.GreaterOrEqual(t, len(data), 2)
	require.Equal(t, byte('{'), data[0])
	dec := json.NewDecoder(bytes.NewReader(data))
	_, err := dec.Token() // '{'
	require.NoError(t, err)
	tok, err := dec.Token() // first key
	require.NoError(t, err)
	require.Equal(t, "yammm_snapshot", tok.(string))
	var headerRaw json.RawMessage
	require.NoError(t, dec.Decode(&headerRaw))
	return dec.InputOffset()
}

func goldenDir(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	require.NoError(t, err)
	return filepath.Join(wd, "testdata", "updatemetadata")
}

// A silent drift of the committed fixtures would let TestUpdateMetadata_GoldenCorpus validate stale bytes.
func TestMain(m *testing.M) {
	wd, _ := os.Getwd()
	corpusDir := filepath.Join(wd, "testdata", "updatemetadata")
	if err := seedCorpus(corpusDir); err != nil {
		_, _ = os.Stderr.WriteString("seedCorpus: " + err.Error() + "\n")
		os.Exit(1)
	}
	os.Exit(m.Run())
}

// seedCorpus writes each missing golden fixture and returns an error for one that differs from the
// generator's output.
func seedCorpus(dir string) error {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	ctx := context.Background()

	// No *testing.T is available here. The text must match testSchema, or Load refuses the fixtures by schema
	// hash.
	s, loadErr := schema.LoadString(context.Background(), `schema "test"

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
	if loadErr != nil {
		return loadErr
	}

	valid, validateErr := instance.NewValidator(s).ValidateOne(ctx, "Person", instance.RawInstance{
		Properties: map[string]any{"id": "p1", "name": "Alice"},
	})
	if validateErr != nil {
		return validateErr
	}
	g := graph.New(s)
	if err := g.Add(ctx, valid); err != nil {
		return err
	}
	snap := g.Snapshot()

	fixtures := []struct {
		name string
		opts []snapshot.Option
	}{
		{"compact.ys", nil},
		{"indent2sp.ys", []snapshot.Option{snapshot.WithIndent("  ")}},
		{"indentTab.ys", []snapshot.Option{snapshot.WithIndent("\t")}},
		{"metadata.ys", []snapshot.Option{snapshot.WithMetadata(map[string]string{"seed": "corpus"})}},
	}
	for _, f := range fixtures {
		data, readErr := snapshot.Marshal(ctx, snap, f.opts...)
		if readErr != nil {
			return readErr
		}
		path := filepath.Join(dir, f.name)
		committed, err := os.ReadFile(path)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			if err := os.WriteFile(path, data, 0o600); err != nil {
				return err
			}
		case err != nil:
			return err
		case !bytes.Equal(committed, data):
			return fmt.Errorf("fixture drift: %s no longer matches the generator output; delete the file to regenerate or fix the generator", path)
		}
	}
	return nil
}

// integrityHashValue matches the first integrity_hash member, compact or indented, and holds its value's
// text.
var integrityHashValue = regexp.MustCompile(`"integrity_hash":\s*"([^"]*)"`)

// rehashDocument recomputes a hand-edited document's integrity hash so every read path accepts the edited
// bytes.
func rehashDocument(t *testing.T, data []byte) []byte {
	t.Helper()
	at := integrityHashValue.FindSubmatchIndex(data)
	if at == nil {
		t.Fatal("rehashDocument: no integrity_hash value found")
	}
	start, end := at[2], at[3]

	canon := append(append([]byte{}, data[:start]...), data[end:]...)
	sum := sha256.Sum256(canon)
	newVal := fmt.Sprintf("sha256:%x", sum)

	out := append(append(append([]byte{}, data[:start]...), newVal...), data[end:]...)
	return out
}
