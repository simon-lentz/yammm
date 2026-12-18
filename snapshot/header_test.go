package snapshot_test

import (
	"bytes"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/snapshot"
)

// everyRead returns what each reader of the package draws for doc.
func everyRead(t *testing.T, doc []byte, s schema.Schema) map[string]diag.Result {
	t.Helper()
	out := make(map[string]diag.Result)
	for _, r := range wholeDocumentReaders {
		out[r.name] = r.read(t, doc, s)
	}
	for _, r := range headerReaders {
		_, out[r.name] = r.read(t, doc)
	}
	return out
}

// A whole-document reader holds the document to its four top-level keys first, and a reader of the header
// alone meets the fault in the header's own decode.
func TestReaders_RefuseADocumentThatIsNoSnapshot(t *testing.T) {
	t.Parallel()
	s := testSchema(t)
	data := makeSnapshotBytes(t.Context(), t)
	cut := bytes.Index(data, []byte(`,"types"`))
	require.Positive(t, cut, "the fixture holds no types member")
	head := data[:cut]
	after := func(text string) []byte { return slices.Concat(head, []byte(text)) }
	for _, row := range []struct {
		name          string
		doc           []byte
		whole, header string
	}{
		{"not JSON", []byte("not json"), "expected JSON object: invalid character 'o' in literal null (expecting 'u')", "expected JSON object: invalid character 'o' in literal null (expecting 'u')"},
		{"an array", []byte("[1]"), "expected JSON object, got [", "expected JSON object, got ["},
		{"an open brace", []byte("{"), "expected top-level key: unexpected end of JSON input", "expected first key: EOF"},
		{"no header", []byte(`{"types":[]}`), `top-level key 0 is "types", expected "yammm_snapshot"`, `yammm_snapshot must be the first key in the top-level object; got "types"`},
		{"no types", after(`,"instances":[]}`), `top-level key 1 is "instances", expected "types"`, "types key not found in document"},
		{"cut after the header", after(","), "expected top-level key: unexpected end of JSON input", "expected key: unexpected end of JSON input"},
		{"cut in a member before the types", after(`,"instances":[`), `top-level key 1 is "instances", expected "types"`, `failed to skip key "instances": unexpected EOF`},
	} {
		for _, r := range wholeDocumentReaders {
			res := r.read(t, row.doc, s)
			assert.Equal(t, map[diag.Code]int{diag.E_SNAPSHOT_MALFORMED: 1}, errorCodes(res), "%s, %s", row.name, r.name)
			assert.Equal(t, []string{row.whole}, malformedMessages(res), "%s, %s", row.name, r.name)
			assert.Equal(t, 1, res.Len(), "%s, %s: %s", row.name, r.name, res)
		}
		for _, r := range headerReaders {
			header, res := r.read(t, row.doc)
			assert.Nil(t, header, "%s, %s", row.name, r.name)
			assert.Equal(t, []string{row.header}, malformedMessages(res), "%s, %s", row.name, r.name)
			assert.Equal(t, 1, res.Len(), "%s, %s: %s", row.name, r.name, res)
		}
	}
}

func TestReaders_RefuseADocumentOfAnotherSchema(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	data := makeSnapshotBytes(ctx, t)
	other, err := schema.LoadString(ctx, "schema \"other\"\n\ntype Widget {\n\tid String primary\n}\n", "other.yammm")
	require.NoError(t, err)
	header, err := snapshot.ReadHeader(ctx, bytes.NewReader(data))
	require.NoError(t, err)
	wantDetails := []diag.Detail{
		{Key: diag.DetailKeyExpectedHash, Value: schema.StructuralHash(other)},
		{Key: diag.DetailKeyGotHash, Value: header.SchemaHash},
		{Key: diag.DetailKeySchemaName, Value: "test"},
	}
	for _, r := range wholeDocumentReaders[:2] {
		res := r.read(t, data, other)
		i := slices.IndexFunc(slices.Collect(res.Errors()), func(issue diag.Issue) bool {
			return issue.Code() == diag.E_SNAPSHOT_INCOMPATIBLE_SCHEMA
		})
		require.GreaterOrEqual(t, i, 0, "%s: %s", r.name, res)
		issue := slices.Collect(res.Errors())[i]
		assert.Equal(t, `schema structural hash mismatch for "test"`, issue.Message(), r.name)
		assert.Equal(t, wantDetails, issue.Details(), r.name)
	}
}

// The old algorithm is the current one minus one, so the test follows every bump. The document draws this
// code and not E_SNAPSHOT_INCOMPATIBLE_SCHEMA, and a consumer routes on the difference.
func TestReaders_RefuseAnOldHashAlgorithm(t *testing.T) {
	t.Parallel()
	s, data := attWireFixture(t)
	current := fmt.Appendf(nil, `"schema_hash_algorithm":%d`, schema.StructuralHashVersion)
	previous := fmt.Appendf(nil, `"schema_hash_algorithm":%d`, schema.StructuralHashVersion-1)
	relabelled := bytes.Replace(data, current, previous, 1)
	require.NotEqual(t, data, relabelled, "the fixture does not carry algorithm %d", schema.StructuralHashVersion)
	// The old algorithm hashed the schema to other bytes.
	stored := regexp.MustCompile(`"schema_hash":"sha256:[0-9a-f]{64}"`)
	require.Len(t, stored.FindAll(relabelled, -1), 1, "the fixture holds no one schema_hash")
	old := stored.ReplaceAll(relabelled, []byte(`"schema_hash":"sha256:`+strings.Repeat("0", 64)+`"`))

	_, err := snapshot.Unmarshal(t.Context(), old, s, snapshot.WithIntegrityCheck(false))
	require.ErrorIs(t, err, diag.E_SNAPSHOT_UNSUPPORTED_HASH_ALGORITHM, "Unmarshal")
	require.NotErrorIs(t, err, diag.E_SNAPSHOT_INCOMPATIBLE_SCHEMA, "an old algorithm skips the hash comparison")
	require.ErrorIs(t, snapshot.Verify(t.Context(), old, s, snapshot.WithIntegrityCheck(false)), diag.E_SNAPSHOT_UNSUPPORTED_HASH_ALGORITHM, "Verify")

	// The relabelled document keeps the hash of s, so the algorithm alone refuses the match.
	header, err := snapshot.ReadHeader(t.Context(), bytes.NewReader(relabelled))
	require.NoError(t, err, "a header-only read stays classifiable")
	assert.Equal(t, schema.StructuralHashVersion-1, header.SchemaHashAlgorithm)
	assert.False(t, header.SchemaHashMatches(s), "a header under an old algorithm matches no schema")
}

// time.Parse accepts the one-digit hour, the comma and the offsets of 24 hours and of 60 minutes.
func TestReaders_RefuseACreatedAtThatIsNotRFC3339(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s := testSchema(t)
	for name, member := range map[string]string{
		"words":                  `"yesterday"`,
		"empty text":             `""`,
		"a 13th month":           `"2026-13-01T00:00:00Z"`,
		"a 30th of February":     `"2026-02-30T00:00:00Z"`,
		"no offset":              `"2026-01-01T00:00:00"`,
		"a date alone":           `"2026-01-01"`,
		"a number":               `20260101`,
		"an object":              `{}`,
		"a one-digit hour":       `"2024-01-02T3:04:05Z"`,
		"an hour of 24":          `"2024-01-02T24:00:00Z"`,
		"a comma fraction":       `"2024-01-02T03:04:05,5Z"`,
		"a dot and no digit":     `"2024-01-02T03:04:05.Z"`,
		"an offset of 24 hours":  `"2024-01-02T03:04:05+24:00"`,
		"an offset of 60 minute": `"2024-01-02T03:04:05+23:60"`,
		"a space for T":          `"2024-01-02 03:04:05Z"`,
		"a leap second":          `"2016-12-31T23:59:60Z"`,
		"a 60th second at noon":  `"2016-12-31T12:34:60Z"`,
		"the zero instant":       `"0001-01-01T00:00:00Z"`,
		"the zero instant east":  `"0001-01-01T01:00:00+01:00"`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			doc := stampedDoc(ctx, t, member)
			for surface, res := range everyRead(t, doc, s) {
				assert.Equal(t, map[diag.Code]int{diag.E_SNAPSHOT_MALFORMED: 1}, errorCodes(res), "%s: %s", surface, res)
			}
			out, err := snapshot.UpdateMetadata(ctx, doc, yammmtest.ReplaceMetadata(map[string]string{"k": "v"}))
			require.Error(t, err)
			assert.Nil(t, out, "UpdateMetadata returned bytes beside its refusal")
		})
	}

	// A 60th second at 23:59 UTC is a leap second in any offset, and at another time it is none.
	for member, leap := range map[string]bool{
		`"2016-12-31T23:59:60Z"`:      true,
		`"2017-01-01T00:59:60+01:00"`: true,
		`"2016-12-31T12:34:60Z"`:      false,
	} {
		_, res := diagtest.Issues(t, func() (*snapshot.Header, error) {
			return snapshot.ReadHeader(ctx, bytes.NewReader(stampedDoc(ctx, t, member)))
		})
		want := "created_at " + member + " is not an RFC 3339 time"
		if leap {
			want = "created_at " + member + " states a leap second, which a time.Time cannot hold"
		}
		assert.Equal(t, []string{want}, malformedMessages(res), "created_at %s", member)
	}

	for _, member := range []string{`20260101`, `{}`} {
		_, res := diagtest.Issues(t, func() (*snapshot.Header, error) {
			return snapshot.ReadHeader(ctx, bytes.NewReader(stampedDoc(ctx, t, member)))
		})
		assert.Equal(t, []string{"created_at " + member + " is not a string"}, malformedMessages(res))
	}

	doc := stampedDoc(ctx, t, `null`)
	header, err := snapshot.ReadHeader(ctx, bytes.NewReader(doc))
	require.NoError(t, err)
	assert.True(t, header.CreatedAt.IsZero(), "a null created_at reads as %v, want none", header.CreatedAt)
	out, err := snapshot.UpdateMetadata(ctx, doc, yammmtest.ReplaceMetadata(nil))
	require.NoError(t, err)
	assert.Contains(t, string(out), `"created_at":null`, "UpdateMetadata keeps a null created_at as written")
}

// The production allows a lower-case "t" and "z", any number of fraction digits and the offset "-00:00".
func TestReaders_AcceptEveryRFC3339FormOfATime(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s := testSchema(t)
	for member, want := range map[string]time.Time{
		`"2024-01-02t03:04:05z"`:               time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC),
		`"2024-01-02T03:04:05.1234567891234Z"`: time.Date(2024, 1, 2, 3, 4, 5, 123456789, time.UTC),
		`"2024-01-02T03:04:05-00:00"`:          time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC),
		`"2024-01-02T03:04:05+00:00"`:          time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC),
		`"0000-01-01T00:00:00Z"`:               time.Date(0, 1, 1, 0, 0, 0, 0, time.UTC),
	} {
		doc := stampedDoc(ctx, t, member)
		_, err := snapshot.Unmarshal(ctx, doc, s)
		require.NoError(t, err, "Unmarshal of %s", member)
		info, err := snapshot.Stat(ctx, doc)
		require.NoError(t, err, "Stat of %s", member)
		assert.True(t, info.CreatedAt.Equal(want), "Stat of %s: %v, want %v", member, info.CreatedAt, want)
		header, err := snapshot.ReadHeader(ctx, bytes.NewReader(doc))
		require.NoError(t, err, "ReadHeader of %s", member)
		assert.True(t, header.CreatedAt.Equal(want), "ReadHeader of %s: %v, want %v", member, header.CreatedAt, want)
		assert.Same(t, want.Location(), header.CreatedAt.Location(), "ReadHeader of %s", member)
	}
}

func TestReaders_RefuseAnUnknownVersionBeforeItsCreatedAt(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s := testSchema(t)
	doc := stampedDoc(ctx, t, `"yesterday"`)
	doc = rehashDocument(t, bytes.Replace(doc, []byte(`"version":4`), []byte(`"version":5`), 1))
	for surface, res := range everyRead(t, doc, s) {
		assert.Equal(t, map[diag.Code]int{diag.E_SNAPSHOT_UNSUPPORTED_VERSION: 1}, errorCodes(res), "%s: %s", surface, res)
	}
}

func TestReaders_ReportACreatedAtFaultBesideTheHeadersOthers(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s := testSchema(t)
	doc := stampedDoc(ctx, t, `"nope"`)
	doc = rehashDocument(t, bytes.Replace(doc, []byte(`"features":[]`), []byte(`"features":["x"]`), 1))
	for surface, res := range everyRead(t, doc, s) {
		assert.Equal(t, map[diag.Code]int{diag.E_SNAPSHOT_MALFORMED: 1, diag.E_SNAPSHOT_UNSUPPORTED_FEATURE: 1}, errorCodes(res), "%s: %s", surface, res)
	}
}
