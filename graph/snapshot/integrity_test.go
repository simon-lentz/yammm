package snapshot_test

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/graph/snapshot"
	"github.com/simon-lentz/yammm/internal/diagnostictest"
	"github.com/simon-lentz/yammm/internal/schematest"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/schema"
)

func TestReaders_RefuseABodyEditedAfterItWasSealed(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s := loadSchema(t, "test")
	data := makeSnapshotBytes(t)
	edited := editOnce(t, data, `"Acme"`, `"Xcme"`)
	wantDetails := []diagnostic.Detail{
		{Key: diagnostic.DetailKeyExpectedHash, Value: string(integrityHashValue.FindSubmatch(data)[1])},
		{Key: diagnostic.DetailKeyGotHash, Value: string(integrityHashValue.FindSubmatch(rehashDocument(t, edited))[1])},
	}
	assertTheMismatch := func(res diagnostic.Result, where string) {
		t.Helper()
		require.Equal(t, 1, res.Len(), "%s: %s", where, res)
		issue := slices.Collect(res.Issues())[0]
		assert.Equal(t, snapshot.E_SNAPSHOT_INTEGRITY_MISMATCH, issue.Code(), where)
		assert.Equal(t, diagnostic.Error, issue.Severity(), where)
		assert.Equal(t, "integrity hash does not match document content", issue.Message(), where)
		assert.Equal(t, "the file may be corrupted, truncated, or modified", issue.Hint(), where)
		assert.Equal(t, wantDetails, issue.Details(), where)
	}

	reads := map[string]func(opts ...snapshot.Option) diagnostic.Result{
		"Unmarshal": func(opts ...snapshot.Option) diagnostic.Result {
			_, res := loadIssues(t, edited, s, opts...)
			return res
		},
		"Verify": func(opts ...snapshot.Option) diagnostic.Result {
			return verifyIssues(t, edited, s, opts...)
		},
	}
	for name, read := range reads {
		assertTheMismatch(read(), name)
		assertTheMismatch(read(snapshot.WithIntegrityCheck(true)), name+" checking the hash")
		require.NoError(t, diagnostictest.Err(read(snapshot.WithIntegrityCheck(false))), "%s skipping the check", name)
	}
	info, res := diagnostictest.Issues(t, func() (*snapshot.Info, error) { return snapshot.Stat(ctx, edited) })
	assertTheMismatch(res, "Stat")
	require.NotNil(t, info)
	assert.Equal(t, snapshot.IntegrityMismatch, info.IntegrityStatus)
}

func TestReaders_AHeaderThatHoldsNoHashIsAMismatch(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "attwire")
	snap := buildSnapshot(t, s, schematest.Valid(t, s, "Thing", map[string]any{"id": "t1"}))
	signed := regexp.MustCompile(`(,\s*)"integrity_hash":( ?)"(sha256:[0-9a-f]{64})"`)
	for layout, opts := range map[string][]snapshot.Option{
		"compact":  nil,
		"indented": {snapshot.WithIndent("  ")},
	} {
		data := mustMarshal(t, snap, opts...)
		require.Len(t, signed.FindAll(data, -1), 1, "%s: want exactly one signed integrity_hash member:\n%s", layout, data)
		hash := string(signed.FindSubmatch(data)[3])
		for form, member := range map[string]string{
			"empty":  `${1}"integrity_hash":${2}""`,
			"null":   `${1}"integrity_hash":${2}null`,
			"absent": ``,
		} {
			unsigned := signed.ReplaceAll(data, []byte(member))
			t.Run(layout+"/"+form, func(t *testing.T) {
				t.Parallel()
				want := map[diagnostic.Code]int{snapshot.E_SNAPSHOT_INTEGRITY_MISMATCH: 1}
				_, lres := loadIssues(t, unsigned, s)
				assert.Equal(t, want, errorCodes(lres), "Unmarshal: %s", lres)
				// An empty or a null hash leaves the document Marshal hashed, so the actual hash is the one
				// Marshal wrote; an absent one has none.
				wantDetails := []diagnostic.Detail{{Key: diagnostic.DetailKeyExpectedHash, Value: ""}}
				if form != "absent" {
					wantDetails = append(wantDetails, diagnostic.Detail{Key: diagnostic.DetailKeyGotHash, Value: hash})
				}
				for issue := range lres.Errors() {
					assert.Contains(t, issue.Message(), "holds no hash")
					assert.Contains(t, issue.Hint(), "skip the check")
					assert.Equal(t, wantDetails, issue.Details())
				}
				vres := verifyIssues(t, unsigned, s)
				assert.Equal(t, want, errorCodes(vres), "Verify: %s", vres)
				info, ires := statIssues(t, unsigned)
				assert.Equal(t, want, errorCodes(ires), "Stat: %s", ires)
				if assert.NotNil(t, info, "Stat") {
					assert.Equal(t, snapshot.IntegrityMismatch, info.IntegrityStatus)
				}

				skip := snapshot.WithIntegrityCheck(false)
				_, err := snapshot.Unmarshal(t.Context(), unsigned, s, skip)
				require.NoError(t, err, "Unmarshal skipping the check")
				require.NoError(t, snapshot.Verify(t.Context(), unsigned, s, skip), "Verify skipping the check")
			})
		}
	}
}

// A schema name and a metadata key here spell "integrity_hash".
func TestReaders_HashTheHeadersOwnIntegrityHashMember(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		schemaName string
		opts       []snapshot.Option
	}{
		"a schema of that name":            {schemaName: "integrity_hash"},
		"a metadata key of that name":      {schemaName: "plain", opts: []snapshot.Option{snapshot.WithMetadata(map[string]string{"integrity_hash": "x"})}},
		"a schema of that name, indented":  {schemaName: "integrity_hash", opts: []snapshot.Option{snapshot.WithIndent("  ")}},
		"a metadata key of that name, tab": {schemaName: "plain", opts: []snapshot.Option{snapshot.WithIndent("\t"), snapshot.WithMetadata(map[string]string{"integrity_hash": "x"})}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
				return schema.LoadString(t.Context(), `schema "`+c.schemaName+`"

type T {
	id String primary
}
`, c.schemaName+".yammm", schema.WithWarnings(warn))
			})
			require.NoError(t, diagnostictest.Err(res), "schema")
			g := graph.New(s)
			require.NoError(t, g.Add(t.Context(), schematest.Valid(t, s, "T", map[string]any{"id": "written"})))
			data := mustMarshal(t, g.Snapshot(), c.opts...)
			_, err := snapshot.Unmarshal(t.Context(), data, s)
			require.NoError(t, err, "Unmarshal")
			require.NoError(t, snapshot.Verify(t.Context(), data, s), "Verify")
			_, err = snapshot.Stat(t.Context(), data)
			require.NoError(t, err, "Stat")
			edited := []byte(strings.ReplaceAll(string(data), `"written"`, `"changed"`))
			require.ErrorIs(t, snapshot.Verify(t.Context(), edited, s), snapshot.E_SNAPSHOT_INTEGRITY_MISMATCH, "Verify of an edited document")
			updated, res := updateIssues(t, data, yammmtest.ReplaceMetadata(map[string]string{"integrity_hash": "y"}))
			require.NoError(t, diagnostictest.Err(res), "UpdateMetadata")
			require.NoError(t, snapshot.Verify(t.Context(), updated, s), "Verify after UpdateMetadata")
		})
	}
}
