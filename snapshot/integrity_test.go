package snapshot_test

import (
	"bytes"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/schematest"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/snapshot"
)

func TestReaders_RefuseABodyEditedAfterItWasSealed(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s := testSchema(t)
	data := makeSnapshotBytes(ctx, t)
	edited := bytes.Replace(data, []byte(`"Acme"`), []byte(`"Xcme"`), 1)
	require.NotEqual(t, data, edited, "the edit changed nothing")
	wantDetails := []diag.Detail{
		{Key: diag.DetailKeyExpectedHash, Value: string(integrityHashValue.FindSubmatch(data)[1])},
		{Key: diag.DetailKeyGotHash, Value: string(integrityHashValue.FindSubmatch(rehashDocument(t, edited))[1])},
	}
	assertTheMismatch := func(res diag.Result, where string) {
		t.Helper()
		require.Equal(t, 1, res.Len(), "%s: %s", where, res)
		issue := slices.Collect(res.Issues())[0]
		assert.Equal(t, diag.E_SNAPSHOT_INTEGRITY_MISMATCH, issue.Code(), where)
		assert.Equal(t, diag.Error, issue.Severity(), where)
		assert.Equal(t, "integrity hash does not match document content", issue.Message(), where)
		assert.Equal(t, "the file may be corrupted, truncated, or modified", issue.Hint(), where)
		assert.Equal(t, wantDetails, issue.Details(), where)
	}

	reads := map[string]func(opts ...snapshot.Option) diag.Result{
		"Unmarshal": func(opts ...snapshot.Option) diag.Result {
			_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (graph.Snapshot, error) {
				return snapshot.Unmarshal(ctx, edited, s, append(opts, snapshot.WithWarnings(warn))...)
			})
			return res
		},
		"Verify": func(opts ...snapshot.Option) diag.Result {
			return diagtest.CaptureErr(t, func(warn func(diag.Issue)) error {
				return snapshot.Verify(ctx, edited, s, append(opts, snapshot.WithWarnings(warn))...)
			})
		},
	}
	for name, read := range reads {
		assertTheMismatch(read(), name)
		assertTheMismatch(read(snapshot.WithIntegrityCheck(true)), name+" checking the hash")
		require.NoError(t, diagtest.Err(read(snapshot.WithIntegrityCheck(false))), "%s skipping the check", name)
	}
	info, res := diagtest.Issues(t, func() (*snapshot.Info, error) { return snapshot.Stat(ctx, edited) })
	assertTheMismatch(res, "Stat")
	require.NotNil(t, info)
	assert.Equal(t, snapshot.IntegrityMismatch, info.IntegrityStatus)
}

func TestReaders_AHeaderThatHoldsNoHashIsAMismatch(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s, err := schema.LoadString(ctx, "schema \"unsigned\"\n\ntype T {\n\tid String primary\n}\n", "unsigned.yammm")
	require.NoError(t, err)
	g := graph.New(s)
	require.NoError(t, g.Add(ctx, schematest.Valid(t, s, "T", map[string]any{"id": "t1"})))
	signed := regexp.MustCompile(`(,\s*)"integrity_hash":( ?)"(sha256:[0-9a-f]{64})"`)
	for layout, opts := range map[string][]snapshot.Option{
		"compact":  nil,
		"indented": {snapshot.WithIndent("  ")},
	} {
		data, err := snapshot.Marshal(ctx, g.Snapshot(), opts...)
		require.NoError(t, err)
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
				want := map[diag.Code]int{diag.E_SNAPSHOT_INTEGRITY_MISMATCH: 1}
				_, lres := diagtest.Capture(t, func(warn func(diag.Issue)) (graph.Snapshot, error) {
					return snapshot.Unmarshal(ctx, unsigned, s, snapshot.WithWarnings(warn))
				})
				assert.Equal(t, want, errorCodes(lres), "Unmarshal: %s", lres)
				// An empty or a null hash leaves the document Marshal hashed, so the actual hash is the one
				// Marshal wrote; an absent one has none.
				wantDetails := []diag.Detail{{Key: diag.DetailKeyExpectedHash, Value: ""}}
				if form != "absent" {
					wantDetails = append(wantDetails, diag.Detail{Key: diag.DetailKeyGotHash, Value: hash})
				}
				for issue := range lres.Errors() {
					assert.Contains(t, issue.Message(), "holds no hash")
					assert.Contains(t, issue.Hint(), "skip the check")
					assert.Equal(t, wantDetails, issue.Details())
				}
				vres := diagtest.CaptureErr(t, func(warn func(diag.Issue)) error {
					return snapshot.Verify(ctx, unsigned, s, snapshot.WithWarnings(warn))
				})
				assert.Equal(t, want, errorCodes(vres), "Verify: %s", vres)
				info, ires := diagtest.Issues(t, func() (*snapshot.Info, error) {
					return snapshot.Stat(ctx, unsigned)
				})
				assert.Equal(t, want, errorCodes(ires), "Stat: %s", ires)
				if assert.NotNil(t, info, "Stat") {
					assert.Equal(t, snapshot.IntegrityMismatch, info.IntegrityStatus)
				}

				skip := snapshot.WithIntegrityCheck(false)
				_, err := snapshot.Unmarshal(ctx, unsigned, s, skip)
				require.NoError(t, err, "Unmarshal skipping the check")
				require.NoError(t, snapshot.Verify(ctx, unsigned, s, skip), "Verify skipping the check")
			})
		}
	}
}

// A schema name and a metadata key here spell "integrity_hash".
func TestReaders_HashTheHeadersOwnIntegrityHashMember(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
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
			s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
				return schema.LoadString(ctx, `schema "`+c.schemaName+`"

type T {
	id String primary
}
`, c.schemaName+".yammm", schema.WithWarnings(warn))
			})
			require.NoError(t, diagtest.Err(res), "schema")
			g := graph.New(s)
			require.NoError(t, g.Add(ctx, schematest.Valid(t, s, "T", map[string]any{"id": "written"})))
			data, res := diagtest.Issues(t, func() ([]byte, error) {
				return snapshot.Marshal(ctx, g.Snapshot(), c.opts...)
			})
			require.NoError(t, diagtest.Err(res), "Marshal")
			_, err := snapshot.Unmarshal(ctx, data, s)
			require.NoError(t, err, "Unmarshal")
			require.NoError(t, snapshot.Verify(ctx, data, s), "Verify")
			_, err = snapshot.Stat(ctx, data)
			require.NoError(t, err, "Stat")
			edited := []byte(strings.ReplaceAll(string(data), `"written"`, `"changed"`))
			require.ErrorIs(t, snapshot.Verify(ctx, edited, s), diag.E_SNAPSHOT_INTEGRITY_MISMATCH, "Verify of an edited document")
			updated, res := diagtest.Issues(t, func() ([]byte, error) {
				return snapshot.UpdateMetadata(ctx, data, yammmtest.ReplaceMetadata(map[string]string{"integrity_hash": "y"}))
			})
			require.NoError(t, diagtest.Err(res), "UpdateMetadata")
			require.NoError(t, snapshot.Verify(ctx, updated, s), "Verify after UpdateMetadata")
		})
	}
}
