package snapshot_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/schema"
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

// issueCodes counts the issues of every severity.
func issueCodes(res diag.Result) map[diag.Code]int {
	out := map[diag.Code]int{}
	for issue := range res.Issues() {
		out[issue.Code()]++
	}
	return out
}

func errorCodes(res diag.Result) map[diag.Code]int {
	out := res.CodeCounts(diag.Error)
	for code, n := range res.CodeCounts(diag.Fatal) {
		out[code] += n
	}
	return out
}

const readerSchema = `schema "rd"

type Company {
	id String primary
}

type Office {
	id String primary
}

type Event {
	at Timestamp primary
	--> HOST (_:one) Company
}

abstract type Base {
	id String primary
}

part type Tag {
	label String
}

type Person {
	id String primary
	--> WORKS_AT (_:one) Company
	--> BOSS (one:one) Person
	--> KNOWS (_:many) Person
	--> FRIENDS (one:many) Person
	*-> TAGS (many) Tag
}
`

func loadReaderSchema(t *testing.T) schema.Schema {
	t.Helper()
	s, err := schema.LoadString(t.Context(), readerSchema, "rd.yammm")
	require.NoError(t, err)
	return s
}

func readerDoc(t *testing.T, s schema.Schema, rows ...map[string]any) string {
	t.Helper()
	v := instance.NewValidator(s)
	g := graph.New(s)
	for _, row := range rows {
		typ := row["$type"].(string)
		props := map[string]any{}
		for k, val := range row {
			if k != "$type" {
				props[k] = val
			}
		}
		vi, err := v.ValidateOne(t.Context(), typ, instance.RawInstance{Properties: props})
		require.NoError(t, err, typ)
		if err := g.Add(t.Context(), vi); !errors.Is(err, diag.E_DUPLICATE_PK) {
			require.NoError(t, err, typ)
		}
	}
	data, err := snapshot.Marshal(t.Context(), g.Snapshot())
	require.NoError(t, err)
	return string(data)
}

func editOnce(t *testing.T, doc, from, to string) string {
	t.Helper()
	require.Equal(t, 1, strings.Count(doc, from), "anchor %q in %s", from, doc)
	return strings.Replace(doc, from, to, 1)
}

func tableRow(t *testing.T, doc, name string) int {
	t.Helper()
	i := strings.Index(doc, `"types":[`)
	j := strings.Index(doc[i:], `]`)
	for k, r := range strings.Split(doc[i+len(`"types":[`):i+j], "},{") {
		if strings.Contains(r, `"name":"`+name+`"`) {
			return k
		}
	}
	require.Fail(t, "no types row", "%s in %s", name, doc)
	return -1
}

// readBoth returns what Unmarshal and Verify draw, by name, with the integrity check off.
func readBoth(t *testing.T, s schema.Schema, doc string) map[string]diag.Result {
	t.Helper()
	_, l := diagtest.Capture(t, func(warn func(diag.Issue)) (graph.Snapshot, error) {
		return snapshot.Unmarshal(t.Context(), []byte(doc), s, snapshot.WithIntegrityCheck(false), snapshot.WithWarnings(warn))
	})
	return map[string]diag.Result{"Verify": diagtest.CaptureErr(t, func(warn func(diag.Issue)) error {
		return snapshot.Verify(t.Context(), []byte(doc), s, snapshot.WithIntegrityCheck(false), snapshot.WithWarnings(warn))
	}), "Load": l}
}

func requireReaderRule(t *testing.T, name string, got map[string]diag.Result, code diag.Code, phrase string) {
	t.Helper()
	for surface, res := range got {
		assert.True(t, slices.ContainsFunc(slices.Collect(res.Errors()), func(issue diag.Issue) bool {
			return issue.Code() == code && strings.Contains(issue.Message(), phrase)
		}), "%s, %s: no refusal %s naming %q: %s", name, surface, code, phrase, res)
	}
}

func editEach(t *testing.T, doc string, edits [][2]string) string {
	t.Helper()
	for _, e := range edits {
		doc = editOnce(t, doc, e[0], e[1])
	}
	return doc
}

// verifyEvery returns every issue Verify draws from a hand-edited document, with no issue limit.
func verifyEvery(t *testing.T, s schema.Schema, doc string) diag.Result {
	t.Helper()
	return diagtest.CaptureErr(t, func(warn func(diag.Issue)) error {
		return snapshot.Verify(t.Context(), rehashDocument(t, []byte(doc)), s, snapshot.WithIssueLimit(0), snapshot.WithWarnings(warn))
	})
}

func readIssues(res diag.Result) []string {
	var got []string
	for issue := range res.Issues() {
		got = append(got, issue.Code().String()+": "+issue.Message())
	}
	return got
}

// matchIssues fails t unless got holds one issue per prefix in want, in order.
func matchIssues(t *testing.T, got, want []string) {
	t.Helper()
	require.Len(t, got, len(want), "want %q", want)
	for i, w := range want {
		require.True(t, strings.HasPrefix(got[i], w), "issues = %q; want issue %d to start %q", got, i, w)
	}
}
