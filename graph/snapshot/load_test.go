package snapshot_test

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/graph/snapshot"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/schematest"
	"github.com/simon-lentz/yammm/internal/snapread"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/schema"
)

// One case cancels a capped revalidation whose store is full of Fatal findings.
func TestSnapshot_ACancelledCallReadsAsTheContextsError(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "reval")
	data := revalCleanDocument(t, s)
	snap, err := snapshot.Unmarshal(t.Context(), data, s)
	require.NoError(t, err)
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a.ys"), data, 0o600))
	failing := func(id string) instance.ValidInstance {
		props := revalThing()
		props["id"] = id
		return schematest.Valid(t, s, "Thing", props)
	}
	fatal := revalDocumentOf(t, s, []instance.ValidInstance{failing("t1"), failing("t2"), failing("t3")},
		revalEdit{`"count":5`, `"count":99`})
	for name, call := range map[string]func(ctx context.Context) error{
		"Unmarshal past a store its Fatal findings fill": func(ctx context.Context) error {
			_, err := snapshot.Unmarshal(ctx, fatal, s, snapshot.WithRevalidation(diagnostic.Fatal), snapshot.WithIssueLimit(1))
			return err
		},
		"Marshal": func(ctx context.Context) error {
			_, err := snapshot.Marshal(ctx, snap)
			return err
		},
		"Unmarshal": func(ctx context.Context) error {
			_, err := snapshot.Unmarshal(ctx, data, s, snapshot.WithRevalidation(diagnostic.Warning))
			return err
		},
		"Verify": func(ctx context.Context) error {
			return snapshot.Verify(ctx, data, s, snapshot.WithRevalidation(diagnostic.Error))
		},
		"Stat": func(ctx context.Context) error {
			_, err := snapshot.Stat(ctx, data)
			return err
		},
		"ReadHeader": func(ctx context.Context) error {
			_, err := snapshot.ReadHeader(ctx, bytes.NewReader(data))
			return err
		},
		"UpdateMetadata": func(ctx context.Context) error {
			_, err := snapshot.UpdateMetadata(ctx, data, yammmtest.ReplaceMetadata(map[string]string{"k": "v"}))
			return err
		},
		"ScanDir": func(ctx context.Context) error {
			for entry, err := range snapshot.ScanDir(ctx, dir) {
				if err := cmp.Or(err, entry.Err); err != nil {
					return err
				}
			}
			return nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			yammmtest.AssertCancelledCallsUnwrap(t, call)
		})
	}
}

func TestUnmarshalWithHeader_ReturnsTheHeaderOfAnAcceptedDocumentAlone(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "test")
	data := makeSnapshotBytes(t, snapshot.WithMetadata(map[string]string{"k": "v"}))
	want, err := snapshot.ReadHeader(t.Context(), bytes.NewReader(data))
	require.NoError(t, err)
	snap, h, err := snapread.UnmarshalWithHeader(t.Context(), data, s)
	require.NoError(t, err)
	assert.Equal(t, want, h)
	assert.Len(t, slices.Collect(snap.Instances()), 2)

	snap, h, err = snapread.UnmarshalWithHeader(t.Context(), data[:40], s)
	require.Error(t, err)
	assert.Nil(t, h)
	assert.True(t, snap.IsZero())
}

// revalDocumentWithFailures is a document of n Things that each violate the count bound.
func revalDocumentWithFailures(t *testing.T, s schema.Schema, n int) []byte {
	t.Helper()
	insts := make([]instance.ValidInstance, 0, n)
	for i := range n {
		id := fmt.Sprintf("t%d", i)
		insts = append(insts, schematest.Valid(t, s, "Thing", map[string]any{
			"id": id, "count": int64(5),
			"items": []any{map[string]any{"sku": "sku-" + id}},
		}))
	}
	return revalDocumentOf(t, s, insts, revalEdit{`"count":5`, `"count":99`})
}

// Stored plus dropped equals the unlimited total, so the walk does not stop when the collector fills.
func TestRead_TheIssueLimitBoundsTheStoredIssuesAlone(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "reval")
	// Each Thing breaks a bound and holds no OWNER, which is required.
	const things, total = 60, 120
	data := revalDocumentWithFailures(t, s, things)
	for name, c := range map[string]struct {
		opts []snapshot.Option
		want int
	}{
		"the default": {nil, 100},
		"no limit":    {[]snapshot.Option{snapshot.WithIssueLimit(0)}, total},
		"a limit":     {[]snapshot.Option{snapshot.WithIssueLimit(3)}, 3},
	} {
		opts := append([]snapshot.Option{snapshot.WithRevalidation(diagnostic.Error)}, c.opts...)
		for surface, res := range map[string]diagnostic.Result{"Load": refusedLoad(t, s, data, c.opts...), "Verify": verifyIssues(t, data, s, opts...)} {
			assert.Equal(t, c.want, res.Len(), "%s, %s", name, surface)
			assert.Equal(t, total-c.want, res.DroppedCount(), "%s, %s", name, surface)
			assert.Equal(t, c.want < total, res.LimitReached(), "%s, %s", name, surface)
			assert.Equal(t, total, res.SeverityCounts().Errors, "%s, %s", name, surface)
		}
	}
}

func findingProperties(res diagnostic.Result) []string {
	var props []string
	for issue := range res.Issues() {
		if issue.Code() != instance.E_CONSTRAINT_FAIL {
			continue
		}
		for _, d := range issue.Details() {
			if d.Key == diagnostic.DetailKeyProperty {
				props = append(props, d.Value)
			}
		}
	}
	return props
}

// The validator raises count, state and code in declaration order, and a result sorts code first. The
// document draws no other finding.
func TestLoad_WithIssueLimit_KeepsTheFindingsRaisedFirst(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "reval")
	data := revalThreeFindings(t, s)

	require.Equal(t, []string{"code", "count", "state"}, findingProperties(refusedLoad(t, s, data, snapshot.WithIssueLimit(0))))

	cases := []struct {
		limit int
		want  []string
	}{
		{limit: 1, want: []string{"count"}},
		{limit: 2, want: []string{"count", "state"}},
	}
	for _, tc := range cases {
		t.Run(fmt.Sprintf("limit_%d", tc.limit), func(t *testing.T) {
			t.Parallel()
			res := refusedLoad(t, s, data, snapshot.WithIssueLimit(tc.limit))
			assert.Equal(t, tc.want, findingProperties(res))
			assert.True(t, res.LimitReached(), "LimitReached() = false, want true")
			assert.Equal(t, 3-tc.limit, res.DroppedCount())
			assert.Equal(t, 3, res.SeverityCounts().Errors)
		})
	}
}

// revalThreeFindings is a document of one Thing that violates count, state and code, and nothing else.
func revalThreeFindings(t *testing.T, s schema.Schema) []byte {
	t.Helper()
	owned := revalThing()
	owned["owner"] = map[string]any{"_target_id": "x1"}
	return revalDocument(t, s, owned,
		revalEdit{`"count":5`, `"count":99`},
		revalEdit{`"state":"on"`, `"state":"neither"`},
		revalEdit{`"code":"c-9"`, `"code":"bad"`},
	)
}

// The callback holds no lock, so a concurrent delivery fails under -race.
func TestLoad_WarningsArriveInTheOrderFound(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "reval")
	data := revalThreeFindings(t, s)

	var order []string
	inCall := true
	_, err := snapshot.Unmarshal(t.Context(), data, s,
		snapshot.WithRevalidation(diagnostic.Warning), snapshot.WithIssueLimit(1),
		snapshot.WithWarnings(func(issue diagnostic.Issue) {
			assert.True(t, inCall, "a warning arrived after Unmarshal returned")
			for _, d := range issue.Details() {
				if issue.Code() == instance.E_CONSTRAINT_FAIL && d.Key == diagnostic.DetailKeyProperty {
					order = append(order, d.Value)
				}
			}
		}))
	inCall = false
	require.NoError(t, err)
	assert.Equal(t, []string{"count", "state", "code"}, order)
}

// ScanDir panics when called, before its sequence runs.
func TestCalls_NameTheNilOrZeroArgumentTheyPanicOn(t *testing.T) {
	t.Parallel()
	s, doc := duplicateEdgeDoc(t)
	loaded, err := snapshot.Unmarshal(t.Context(), doc, s)
	require.NoError(t, err)
	var nilCtx context.Context
	dir := t.TempDir()
	for want, call := range map[string]func(){
		"snapshot.Unmarshal: nil context":      func() { _, _ = snapshot.Unmarshal(nilCtx, doc, s) },
		"snapshot.Verify: nil context":         func() { _ = snapshot.Verify(nilCtx, doc, s) },
		"snapshot.Marshal: nil context":        func() { _, _ = snapshot.Marshal(nilCtx, loaded) },
		"snapshot.UpdateMetadata: nil context": func() { _, _ = snapshot.UpdateMetadata(nilCtx, doc, yammmtest.ReplaceMetadata(nil)) },
		"snapshot.UpdateMetadata: nil edit":    func() { _, _ = snapshot.UpdateMetadata(t.Context(), nil, nil) },
		"snapshot.Stat: nil context":           func() { _, _ = snapshot.Stat(nilCtx, doc) },
		"snapshot.ReadHeader: nil context":     func() { _, _ = snapshot.ReadHeader(nilCtx, bytes.NewReader(doc)) },
		"snapshot.ScanDir: nil context":        func() { _ = snapshot.ScanDir(nilCtx, dir) },
		"snapshot.Marshal: zero Snapshot":      func() { _, _ = snapshot.Marshal(t.Context(), graph.Snapshot{}) },
		"snapshot.Unmarshal: zero Schema":      func() { _, _ = snapshot.Unmarshal(t.Context(), doc, schema.Schema{}) },
		"snapshot.Verify: zero Schema":         func() { _ = snapshot.Verify(t.Context(), doc, schema.Schema{}) },
	} {
		assert.PanicsWithValue(t, want, call)
	}
}

func TestUnmarshal_RefusesADocumentCutAnywhere(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "test")
	data := makeSnapshotBytes(t)
	for n := range data {
		loaded, res := loadIssues(t, data[:n], s)
		require.True(t, loaded.IsZero(), "cut at %d", n)
		require.True(t, res.HasCode(snapshot.E_SNAPSHOT_MALFORMED), "cut at %d: %s", n, res)
	}
}
