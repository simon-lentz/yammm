package snapshot_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/snapshot"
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

//nolint:contextcheck // buildSnapshot uses context.Background() internally.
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

// integrityHashValue matches the first integrity_hash member, compact or indented, and holds its value's
// text.
var integrityHashValue = regexp.MustCompile(`"integrity_hash":\s*"([^"]*)"`)

// rehashDocument recomputes a hand-edited document's integrity hash so every read path accepts the edited
// bytes.
func rehashDocument(t *testing.T, data []byte) []byte {
	t.Helper()
	at := integrityHashValue.FindSubmatchIndex(data)
	require.NotNil(t, at, "rehashDocument: no integrity_hash value found")
	start, end := at[2], at[3]
	sum := sha256.Sum256(slices.Concat(data[:start], data[end:]))
	return slices.Concat(data[:start], []byte(fmt.Sprintf("sha256:%x", sum)), data[end:])
}

func wrapKey(parts ...any) immutable.Key { return immutable.WrapKey(parts) }

func wrapProps(m map[string]any) immutable.Properties { return immutable.WrapProperties(m) }

func stampedDoc(ctx context.Context, t *testing.T, member string) []byte {
	t.Helper()
	data := makeSnapshotBytes(ctx, t)
	stamped := bytes.Replace(data, []byte(`"features":[]`), []byte(`"features":[],"created_at":`+member), 1)
	require.NotEqual(t, data, stamped, "fixture shape changed; features not found")
	return rehashDocument(t, stamped)
}

func errorCodes(res diag.Result) map[diag.Code]int {
	out := res.CodeCounts(diag.Error)
	for code, n := range res.CodeCounts(diag.Fatal) {
		out[code] += n
	}
	return out
}
