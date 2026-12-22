package snapshot_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/graph/snapshot"
	"github.com/simon-lentz/yammm/internal/diagnostictest"
	"github.com/simon-lentz/yammm/internal/raceskip"
	"github.com/simon-lentz/yammm/internal/schematest"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/schema"
)

// headerDoc returns a signed document whose header carries the given version and features literal.
func headerDoc(t *testing.T, s schema.Schema, version int, featuresJSON string) []byte {
	t.Helper()
	return rehashDocument(t, fmt.Appendf(nil,
		`{"yammm_snapshot":{"version":%d,"schema_name":"test","schema_hash":%q,"schema_hash_algorithm":%d,"integrity_hash":"","features":%s},"types":[{"schema":"test","name":"Person"}],"instances":[{"type":0,"items":[{"key":["p1"],"properties":{"id":"p1","name":"Alice"},"provenance":null}]}],"diagnostics":{"duplicates":[],"unresolved":[]}}`,
		version, schema.StructuralHash(s), schema.StructuralHashVersion, featuresJSON))
}

// headerSpan returns the bytes of data before and after the header value.
func headerSpan(t *testing.T, data []byte) (before, after []byte) {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(data))
	for range 2 {
		_, err := dec.Token()
		require.NoError(t, err)
	}
	var header json.RawMessage
	require.NoError(t, dec.Decode(&header))
	end := dec.InputOffset()
	return data[:end-int64(len(header))], data[end:]
}

// noEdit fails the test when UpdateMetadata runs the edit.
func noEdit(t *testing.T) func(map[string]string) error {
	t.Helper()
	return func(map[string]string) error {
		assert.Fail(t, "the edit ran on a document UpdateMetadata refuses")
		return nil
	}
}

// The update equals Marshal(Unmarshal(x)) with the new metadata, so it keeps the indent, the created_at and the
// body as Marshal writes them. Writing a document's own metadata returns the document.
func TestUpdateMetadata_WritesWhatMarshalWrites(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "test")
	stamped := time.Date(2026, 4, 17, 12, 0, 0, 0, time.UTC)
	snaps := map[string]graph.Snapshot{
		"empty": buildSnapshot(t, s),
		"populated": buildSnapshot(t, s,
			mustValidInstance(t, s, "Person", []any{"p1"}, map[string]any{"name": "Alice"}),
			mustValidInstance(t, s, "Person", []any{"p2"}, map[string]any{"name": "Bob"}),
			mustValidInstance(t, s, "Company", []any{"c1"}, map[string]any{"title": "Acme"})),
	}
	formats := map[string][]snapshot.Option{
		"compact":             nil,
		"two spaces":          {snapshot.WithIndent("  ")},
		"a tab":               {snapshot.WithIndent("\t")},
		"compact, stamped":    {snapshot.WithCreatedAt(stamped)},
		"two spaces, stamped": {snapshot.WithIndent("  "), snapshot.WithCreatedAt(stamped)},
	}
	seeds := map[string]map[string]string{"no metadata": nil, "metadata": {"seed": "value"}}
	metas := map[string]map[string]string{
		"two keys":  {"phase": "link", "pipeline_completed": "true"},
		"nil":       nil,
		"empty map": {},
		"its own":   nil, // the seed, set per case
	}
	for snapName, snap := range snaps {
		for formatName, format := range formats {
			for seedName, seed := range seeds {
				for metaName, meta := range metas {
					if metaName == "its own" {
						meta = seed
					}
					t.Run(strings.Join([]string{snapName, formatName, seedName, metaName}, "/"), func(t *testing.T) {
						t.Parallel()
						data := mustMarshal(t, snap, append(slices.Clip(format), snapshot.WithMetadata(seed))...)
						out, err := snapshot.UpdateMetadata(t.Context(), data, yammmtest.ReplaceMetadata(meta))
						require.NoError(t, err)

						loaded, err := snapshot.Unmarshal(t.Context(), data, s)
						require.NoError(t, err)
						want := mustMarshal(t, loaded, append(slices.Clip(format), snapshot.WithMetadata(meta))...)
						require.Equal(t, string(want), string(out))
						if metaName == "its own" {
							assert.Equal(t, string(data), string(out), "an update to the document's own metadata")
						}

						_, err = snapshot.Unmarshal(t.Context(), out, s)
						require.NoError(t, err, "Unmarshal of the update")
						header, err := snapshot.ReadHeader(t.Context(), bytes.NewReader(out))
						require.NoError(t, err)
						assert.True(t, maps.Equal(meta, header.Metadata), "metadata %v, want %v", header.Metadata, meta)
					})
				}
			}
		}
	}
}

func TestUpdateMetadata_TheNewHashSealsTheBody(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s := loadSchema(t, "test")
	out, err := snapshot.UpdateMetadata(ctx, makeSnapshotBytes(t, snapshot.WithMetadata(map[string]string{"k": "v"})),
		yammmtest.ReplaceMetadata(map[string]string{"phase": "link"}))
	require.NoError(t, err)
	_, err = snapshot.Unmarshal(ctx, out, s)
	require.NoError(t, err)

	tampered := editOnce(t, out, `"Alice"`, `"Alicf"`)
	_, err = snapshot.Unmarshal(ctx, tampered, s)
	require.ErrorIs(t, err, snapshot.E_SNAPSHOT_INTEGRITY_MISMATCH, "a body changed after the update")
}

func TestUpdateMetadata_RefusesMalformedInput(t *testing.T) {
	t.Parallel()
	endsAtTheHeader := fmt.Sprintf(`{"yammm_snapshot":{"version":4,"schema_name":"x","schema_hash":"h","schema_hash_algorithm":%d,"integrity_hash":"","features":[]}}`, schema.StructuralHashVersion)
	for name, data := range map[string]string{
		"empty":                      "",
		"an opening brace":           "{",
		"not JSON":                   "not a json document at all",
		"no yammm_snapshot member":   `{"types":["Person"]}`,
		"another first member":       `{"types":["Person"],"yammm_snapshot":{}}`,
		"no member after the header": endsAtTheHeader,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			out, err := snapshot.UpdateMetadata(t.Context(), []byte(data), noEdit(t))
			require.ErrorIs(t, err, snapshot.E_SNAPSHOT_MALFORMED)
			assert.Nil(t, out)
		})
	}
}

// UpdateMetadata signs a body it does not read, so it refuses a header it cannot judge the body by.
func TestUpdateMetadata_RefusesAHeaderItCannotSign(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "test")
	unknownAlgorithm := fmt.Appendf(nil,
		`{"yammm_snapshot":{"version":4,"schema_name":"test","schema_hash":%q,"schema_hash_algorithm":99,"integrity_hash":"","features":[]},"types":[{"schema":"test","name":"Person"}],"instances":[{"type":0,"items":[{"key":["p1"],"properties":{"id":"p1","name":"Alice"},"provenance":null}]}],"diagnostics":{"duplicates":[],"unresolved":[]}}`,
		schema.StructuralHash(s))
	for name, c := range map[string]struct {
		doc  []byte
		want diagnostic.Code
	}{
		"an unknown version":        {headerDoc(t, s, 5, `[]`), snapshot.E_SNAPSHOT_UNSUPPORTED_VERSION},
		"null features":             {headerDoc(t, s, 4, `null`), snapshot.E_SNAPSHOT_MALFORMED},
		"an unrecognized feature":   {headerDoc(t, s, 4, `["nonexistent_feature"]`), snapshot.E_SNAPSHOT_UNSUPPORTED_FEATURE},
		"an unknown hash algorithm": {unknownAlgorithm, snapshot.E_SNAPSHOT_UNSUPPORTED_HASH_ALGORITHM},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			out, res := updateIssues(t, c.doc, noEdit(t))
			assert.Nil(t, out)
			require.Error(t, diagnostictest.Err(res))
			assert.True(t, res.HasCode(c.want), "%s, want %s", res, c.want)
		})
	}
}

// UpdateMetadata seals the document under a new hash, so it first checks the stored one.
func TestUpdateMetadata_RefusesADocumentWhoseHashDoesNotVerify(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "test")
	data := makeSnapshotBytes(t)
	member := regexp.MustCompile(`"integrity_hash":"sha256:[0-9a-f]{64}"`)
	require.Len(t, member.FindAll(data, -1), 1, "the fixture holds no one signed integrity_hash: %s", data)
	for name, doc := range map[string][]byte{
		"a body edited after it was sealed": editOnce(t, data, `"Alice"`, `"Alicf"`),
		"an empty hash":                     member.ReplaceAll(data, []byte(`"integrity_hash":""`)),
		"a null hash":                       member.ReplaceAll(data, []byte(`"integrity_hash":null`)),
		"no hash":                           editOnce(t, member.ReplaceAll(data, nil), ",,", ","),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			require.NotEqual(t, data, doc, "the edit changed nothing")
			want := map[diagnostic.Code]int{snapshot.E_SNAPSHOT_INTEGRITY_MISMATCH: 1}
			vres := verifyIssues(t, doc, s)
			require.Equal(t, want, errorCodes(vres), "Verify; the fixture holds another fault")

			out, res := updateIssues(t, doc, noEdit(t))
			assert.Nil(t, out)
			require.Equal(t, 1, res.Len(), res.String())
			require.Equal(t, want, errorCodes(res))
			got, verified := slices.Collect(res.Issues())[0], slices.Collect(vres.Errors())[0]
			assert.Equal(t, verified.Message(), got.Message(), "UpdateMetadata and Verify report one message")
			assert.Equal(t, verified.Details(), got.Details(), "UpdateMetadata and Verify report one set of details")
		})
	}
}

func TestUpdateMetadata_UpdatesASealedBodyItDoesNotDecode(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s := loadSchema(t, "test")
	data := makeSnapshotBytes(t)
	edited := editOnce(t, data, `"name":"Alice"`, `"nickname":"Alice"`)
	sealed := rehashDocument(t, edited)
	_, before := loadIssues(t, sealed, s)
	require.Error(t, diagnostictest.Err(before), "Unmarshal accepted the fixture; it tests nothing")

	out, err := snapshot.UpdateMetadata(ctx, sealed, yammmtest.ReplaceMetadata(map[string]string{"k": "v"}))
	require.NoError(t, err)
	_, after := loadIssues(t, out, s)
	assert.Equal(t, errorCodes(before), errorCodes(after), "Unmarshal of the update")
}

// The schema name is null, the key of an undeclared member is escaped, and no value is in canonical form.
func TestUpdateMetadata_KeepsEveryOtherHeaderMemberAsWritten(t *testing.T) {
	t.Parallel()
	hash := schema.StructuralHash(loadSchema(t, "test"))
	const body = `"types":[{"schema":"test","name":"Person"}],"instances":[],"diagnostics":{"duplicates":[],"unresolved":[]}}`
	stated := strings.NewReplacer("HASH", hash, "ALGORITHM", strconv.Itoa(schema.StructuralHashVersion))
	for name, c := range map[string]struct {
		in, want  string
		createdAt time.Time
	}{
		"compact": {
			createdAt: time.Date(2026, 1, 1, 10, 0, 0, 120000000, time.UTC),
			in: `{"yammm_snapshot":{"b\u002d1" : {"x": 1.50, "y":[ ]},"attestation":{"values": false,"associations":null},"features":[ ],` +
				`"metadata":{"old":"x"},"a":"<>","integrity_hash":"","schema_hash_algorithm":ALGORITHM,"schema_hash":"HASH","created_at":"2026-01-01T12:00:00.120\u002b02:00","schema_name":null,"version":4},` + body,
			want: `{"yammm_snapshot":{"version":4,"schema_name":null,"schema_hash":"HASH","schema_hash_algorithm":ALGORITHM,"integrity_hash":"","features":[ ],` +
				`"created_at":"2026-01-01T12:00:00.120\u002b02:00","metadata":{"k":"v"},"attestation":{"values": false,"associations":null},"b\u002d1":{"x": 1.50, "y":[ ]},"a":"<>"},` + body,
		},
		"indented": {
			in: "{\n \"yammm_snapshot\": {\n  \"later\": {\n   \"x\": 1\n  },\n  \"version\": 4,\n  \"schema_hash\": \"HASH\",\n  \"schema_hash_algorithm\": ALGORITHM,\n  \"integrity_hash\": \"\",\n  \"features\": []\n }," + body,
			want: "{\n \"yammm_snapshot\": {\n  \"version\": 4,\n  \"schema_hash\": \"HASH\",\n  \"schema_hash_algorithm\": ALGORITHM,\n  \"integrity_hash\": \"\",\n  \"features\": [],\n  \"metadata\": {\n   \"k\": \"v\"\n  }," +
				"\n  \"later\": {\n   \"x\": 1\n  }\n }," + body,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			doc := rehashDocument(t, []byte(stated.Replace(c.in)))
			want := rehashDocument(t, []byte(stated.Replace(c.want)))
			out, err := snapshot.UpdateMetadata(t.Context(), doc, yammmtest.ReplaceMetadata(map[string]string{"k": "v"}))
			require.NoError(t, err)
			assert.Equal(t, string(want), string(out))
			header, err := snapshot.ReadHeader(t.Context(), bytes.NewReader(out))
			require.NoError(t, err)
			assert.True(t, c.createdAt.Equal(header.CreatedAt), "created_at reads as %s", header.CreatedAt)
		})
	}
}

func TestUpdateMetadata_GivesTheEditTheMetadataTheHeaderHolds(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	bare := makeSnapshotBytes(t)
	null := rehashDocument(t, editOnce(t, bare, `"features":[]`, `"features":[],"metadata":null`))
	for name, c := range map[string]struct {
		doc  []byte
		want map[string]string
	}{
		"no metadata":   {bare, map[string]string{}},
		"null metadata": {null, map[string]string{}},
		"two keys":      {makeSnapshotBytes(t, snapshot.WithMetadata(map[string]string{"a": "1", "b": "2"})), map[string]string{"a": "1", "b": "2"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var got map[string]string
			out, err := snapshot.UpdateMetadata(ctx, c.doc, func(meta map[string]string) error {
				got = maps.Clone(meta)
				meta["added"] = "yes"
				delete(meta, "a")
				return nil
			})
			require.NoError(t, err)
			require.NotNil(t, got, "the edit received a nil map")
			assert.Equal(t, c.want, got, "the metadata the edit received")
			header, err := snapshot.ReadHeader(ctx, bytes.NewReader(out))
			require.NoError(t, err)
			want := maps.Clone(c.want)
			delete(want, "a")
			want["added"] = "yes"
			assert.Equal(t, want, header.Metadata, "the metadata the update holds")
		})
	}
}

func TestUpdateMetadata_ReturnsTheEditsError(t *testing.T) {
	t.Parallel()
	refusal := errors.New("no such phase")
	out, err := snapshot.UpdateMetadata(t.Context(), makeSnapshotBytes(t), func(map[string]string) error { return refusal })
	assert.Nil(t, out)
	assert.True(t, err == refusal, "UpdateMetadata returned %v, want the edit's error unwrapped", err) //nolint:errorlint,testifylint // the edit's error is returned unwrapped
}

func TestUpdateMetadata_UpdatesEveryShapeTheReadersAccept(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s := loadSchema(t, "test")
	compact := string(makeSnapshotBytes(t, snapshot.WithMetadata(map[string]string{"old": "x"})))
	indented := string(makeSnapshotBytes(t, snapshot.WithIndent("  "), snapshot.WithMetadata(map[string]string{"old": "x"})))
	for name, edited := range map[string]string{
		"whitespace before the document": " \n\t" + compact,
		"whitespace around the header": editOnce(t, editOnce(t, compact, `{"yammm_snapshot":{`, "{ \"yammm_snapshot\" :\n {"),
			`},"types":`, "} ,\"types\":"),
		"whitespace inside the header":                       editOnce(t, compact, `"version":4,`, `"version" : 4 , `),
		"whitespace after the document":                      compact + "\n ",
		"an indented header that starts on the brace's line": editOnce(t, indented, "{\n  \"yammm_snapshot\": ", "{ \"yammm_snapshot\": "),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			doc := rehashDocument(t, edited)
			_, err := snapshot.Unmarshal(ctx, doc, s)
			require.NoError(t, err, "the readers refuse the fixture")

			out, err := snapshot.UpdateMetadata(ctx, doc, yammmtest.ReplaceMetadata(map[string]string{"stage": "done"}))
			require.NoError(t, err)
			_, err = snapshot.Unmarshal(ctx, out, s)
			require.NoError(t, err, "Unmarshal of the update")
			header, err := snapshot.ReadHeader(ctx, bytes.NewReader(out))
			require.NoError(t, err)
			assert.Equal(t, map[string]string{"stage": "done"}, header.Metadata)
			before, after := headerSpan(t, doc)
			outBefore, outAfter := headerSpan(t, out)
			assert.Equal(t, string(before), string(outBefore), "the bytes before the header")
			assert.Equal(t, string(after), string(outAfter), "the bytes after the header")
		})
	}
}

// A header past [snapshot.MaxHeaderSize], which ReadHeader refuses, is updated and keeps its created_at. An
// indent may hold a line feed of its own.
func TestUpdateMetadata_IndentsAsMarshalWrote(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "test")
	// A lead byte is hashed, so the hash alone may differ from Marshal's.
	header := func(doc []byte) string {
		header, _, _ := bytes.Cut(doc, []byte(`"types"`))
		return string(integrityHashValue.ReplaceAll(header, nil))
	}
	for _, indent := range []string{"\t", "  ", "\n", "\n\t", "\t\n", "\r\n", " \n "} {
		t.Run(strconv.Quote(indent), func(t *testing.T) {
			t.Parallel()
			data := makeSnapshotBytes(t, snapshot.WithIndent(indent))
			loaded, err := snapshot.Unmarshal(t.Context(), data, s)
			require.NoError(t, err)
			want := mustMarshal(t, loaded, snapshot.WithIndent(indent))
			for _, lead := range []string{"", " ", "\n"} {
				got, err := snapshot.UpdateMetadata(t.Context(), rehashDocument(t, append([]byte(lead), data...)), yammmtest.ReplaceMetadata(nil))
				require.NoError(t, err, "lead %q", lead)
				if lead == "" {
					assert.Equal(t, string(want), string(got), "UpdateMetadata differs from Marshal(Unmarshal(x))")
				}
				assert.Equal(t, header(want), header(got[len(lead):]), "lead %q: the header Marshal writes", lead)
			}
		})
	}
}

func TestUpdateMetadata_UpdatesAHeaderPastMaxHeaderSize(t *testing.T) {
	t.Parallel()
	// The race detector multiplies the cost of scanning the 16 MiB header.
	raceskip.Skip(t)
	ctx := t.Context()
	stamped := time.Date(2026, 8, 17, 14, 0, 0, 123456789, time.FixedZone("", 2*60*60))
	big := strings.Repeat("x", snapshot.MaxHeaderSize)
	data := makeSnapshotBytes(t, snapshot.WithCreatedAt(stamped), snapshot.WithMetadata(map[string]string{"big": big}))
	spaced := editOnce(t, data, `},"types":`, `} ,"types":`)
	spaced = rehashDocument(t, spaced)
	_, err := snapshot.ReadHeader(ctx, bytes.NewReader(spaced))
	require.Error(t, err, "ReadHeader accepted a header past MaxHeaderSize; the fixture tests nothing")

	out, err := snapshot.UpdateMetadata(ctx, spaced, yammmtest.ReplaceMetadata(map[string]string{"big": big, "stage": "done"}))
	require.NoError(t, err)
	info, err := snapshot.Stat(ctx, out)
	require.NoError(t, err)
	assert.True(t, info.CreatedAt.Equal(stamped), "created_at %s, want %s", info.CreatedAt, stamped)
	assert.Equal(t, []string{"big", "stage"}, slices.Sorted(maps.Keys(info.Metadata)))
	assert.Equal(t, sha256.Sum256([]byte(big)), sha256.Sum256([]byte(info.Metadata["big"])), "the big value is not whole")
	assert.Contains(t, string(out), `"created_at":"2026-08-17T14:00:00.123456789+02:00"`)
}

// Under the race detector the calls also prove that they share the input without a write to it.
func TestUpdateMetadata_ConcurrentCallsShareTheirInput(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	data := makeSnapshotBytes(t, snapshot.WithMetadata(map[string]string{"k": "v"}))
	kept := bytes.Clone(data)
	const n = 8
	outs, errs := make([][]byte, n), make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			outs[i], errs[i] = snapshot.UpdateMetadata(ctx, data, yammmtest.ReplaceMetadata(map[string]string{"worker": strconv.Itoa(i)}))
		})
	}
	wg.Wait()
	assert.Equal(t, kept, data, "a call wrote to its input")
	for i := range n {
		require.NoError(t, errs[i], "worker %d", i)
		header, err := snapshot.ReadHeader(ctx, bytes.NewReader(outs[i]))
		require.NoError(t, err)
		assert.Equal(t, map[string]string{"worker": strconv.Itoa(i)}, header.Metadata, "worker %d", i)
	}
}

// On success the output must read as a header.
func FuzzUpdateMetadata(f *testing.F) {
	for _, opts := range [][]snapshot.Option{
		nil,
		{snapshot.WithMetadata(map[string]string{"k": "v"})},
		{snapshot.WithIndent("  ")},
		{snapshot.WithIndent("  "), snapshot.WithMetadata(map[string]string{"k": "v", "phase": "link"})},
	} {
		f.Add(fuzzSeed(f, opts...), "phase", "link")
	}
	f.Fuzz(func(t *testing.T, data []byte, metaKey, metaVal string) {
		out, err := snapshot.UpdateMetadata(t.Context(), data, yammmtest.ReplaceMetadata(map[string]string{metaKey: metaVal}))
		if err != nil {
			return
		}
		header, err := snapshot.ReadHeader(t.Context(), bytes.NewReader(out))
		require.NoError(t, err, "the update does not read")
		require.NotNil(t, header)
	})
}

func fuzzSeed(tb testing.TB, opts ...snapshot.Option) []byte {
	tb.Helper()
	s, err := schema.LoadString(tb.Context(), `schema "test"

type Person {
	id String primary
	name String required
}
`, "test.yammm")
	require.NoError(tb, err)
	g := graph.New(s)
	require.NoError(tb, g.Add(tb.Context(), schematest.Valid(tb, s, "Person", map[string]any{"id": "p1", "name": "Alice"})))
	data, err := snapshot.Marshal(tb.Context(), g.Snapshot(), opts...)
	require.NoError(tb, err)
	return data
}

// With the check off, UpdateMetadata seals a body it did not verify under a new hash.
func TestUpdateMetadata_WithIntegrityCheckFalseSealsAnUnverifiedBody(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s := loadSchema(t, "test")
	edited := editOnce(t, makeSnapshotBytes(t), `"Alice"`, `"Alicf"`)
	_, err := snapshot.UpdateMetadata(ctx, edited, yammmtest.ReplaceMetadata(map[string]string{"k": "v"}))
	require.ErrorIs(t, err, snapshot.E_SNAPSHOT_INTEGRITY_MISMATCH, "UpdateMetadata checking the hash")

	out, err := snapshot.UpdateMetadata(ctx, edited, yammmtest.ReplaceMetadata(map[string]string{"k": "v"}), snapshot.WithIntegrityCheck(false))
	require.NoError(t, err)
	assert.NoError(t, snapshot.Verify(ctx, out, s), "the new hash seals the edited body")
}

// created_at is kept from the document, and metadata comes from the call and replaces what the document held.
func TestWireContract_UpdateMetadataMatchesReMarshal(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "test")
	snap := buildSnapshot(t, s,
		mustValidInstance(t, s, "Person", []any{"p1"}, map[string]any{"name": "Alice"}))

	t.Run("holds with neither created_at nor metadata", func(t *testing.T) {
		t.Parallel()
		data := mustMarshal(t, snap)

		updated, readErr := snapshot.UpdateMetadata(t.Context(), data, yammmtest.ReplaceMetadata(nil))
		require.NoError(t, readErr)

		loaded, readErr := snapshot.Unmarshal(t.Context(), data, s)
		require.NoError(t, readErr)
		remarshalled := mustMarshal(t, loaded)

		assert.Equal(t, remarshalled, updated)
	})

	t.Run("diverges once the document carries created_at", func(t *testing.T) {
		t.Parallel()
		stamped, readErr := snapshot.Marshal(t.Context(), snap,
			snapshot.WithCreatedAt(time.Date(2026, 4, 17, 12, 0, 0, 0, time.UTC)))
		require.NoError(t, readErr)

		updated, readErr := snapshot.UpdateMetadata(t.Context(), stamped, yammmtest.ReplaceMetadata(nil))
		require.NoError(t, readErr)

		loaded, readErr := snapshot.Unmarshal(t.Context(), stamped, s)
		require.NoError(t, readErr)
		remarshalled := mustMarshal(t, loaded)

		assert.False(t, bytes.Equal(updated, remarshalled), "the two agreed on a document carrying created_at — the "+
			"contract's stated condition is stricter than it needs to be")
		assert.Contains(t, string(updated), "created_at")
		assert.False(t, bytes.Contains(remarshalled, []byte("created_at")), "Marshal reproduced created_at without WithCreatedAt")
	})

	// The document's own metadata is not the condition: UpdateMetadata replaces it with newMeta either way.
	t.Run("holds on a document carrying metadata when newMeta is empty", func(t *testing.T) {
		t.Parallel()
		withMeta, readErr := snapshot.Marshal(t.Context(), snap,
			snapshot.WithMetadata(map[string]string{"pipeline": "done"}))
		require.NoError(t, readErr)

		updated, readErr := snapshot.UpdateMetadata(t.Context(), withMeta, yammmtest.ReplaceMetadata(nil))
		require.NoError(t, readErr)
		assert.False(t, bytes.Contains(updated, []byte("metadata")), "UpdateMetadata kept the input's metadata; it replaces the map wholesale")

		loaded, readErr := snapshot.Unmarshal(t.Context(), withMeta, s)
		require.NoError(t, readErr)
		remarshalled := mustMarshal(t, loaded)

		assert.Equal(t, remarshalled, updated)
	})

	// The subtests above hold the compact shape alone, and a separate mechanism reuses the indent.
	t.Run("holds at every supported indent", func(t *testing.T) {
		t.Parallel()
		for _, indent := range []string{"  ", "\t", "    "} {
			data := mustMarshal(t, snap, snapshot.WithIndent(indent))
			updated, readErr := snapshot.UpdateMetadata(t.Context(), data, yammmtest.ReplaceMetadata(nil))
			require.NoError(t, readErr, indent)
			loaded, readErr := snapshot.Unmarshal(t.Context(), data, s)
			require.NoError(t, readErr, indent)
			remarshalled := mustMarshal(t, loaded, snapshot.WithIndent(indent))
			assert.Equal(t, remarshalled, updated, indent)
		}
	})

	// The call is the condition: a document carrying no metadata diverges too.
	t.Run("diverges once newMeta is non-empty", func(t *testing.T) {
		t.Parallel()
		data := mustMarshal(t, snap)

		updated, readErr := snapshot.UpdateMetadata(t.Context(), data, yammmtest.ReplaceMetadata(map[string]string{"pipeline": "done"}))
		require.NoError(t, readErr)
		assert.Contains(t, string(updated), "metadata")

		loaded, readErr := snapshot.Unmarshal(t.Context(), data, s)
		require.NoError(t, readErr)
		remarshalled := mustMarshal(t, loaded)

		assert.False(t, bytes.Equal(updated, remarshalled), "the two agreed although the call wrote metadata a re-marshal cannot reproduce")
	})
}

func TestUpdateMetadata_PreservesAnIntShapedBodyThatReMarshalHeals(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s := loadSchema(t, "wiretest")
	snap := buildWireTestSnapshot(t, s, float64(2), []any{float64(1)})

	// Marshal writes the healed form, so the int shape is put back by hand and the document sealed again.
	written := mustMarshal(t, snap)
	require.Contains(t, string(written), `"reading":2.0`)
	intShaped := rehashDocument(t, editOnce(t, written, `"reading":2.0`, `"reading":2`))
	require.Contains(t, string(intShaped), `"reading":2,`)

	updated, readErr := snapshot.UpdateMetadata(ctx, intShaped, yammmtest.ReplaceMetadata(map[string]string{"stage": "done"}))
	require.NoError(t, readErr)

	loaded, readErr := snapshot.Unmarshal(ctx, intShaped, s)
	require.NoError(t, readErr)
	healed := mustMarshal(t, loaded)

	assert.Contains(t, string(updated), `"reading":2,`)
	assert.Contains(t, string(healed), `"reading":2.0`)
}
