package snapshot_test

import (
	"bytes"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/snapshot"
)

// edited applies each pair of edits once, failing when the document lacks one.
func edited(t *testing.T, doc []byte, edits ...[2]string) []byte {
	t.Helper()
	for _, e := range edits {
		if !bytes.Contains(doc, []byte(e[0])) {
			t.Fatalf("the document holds no %s", e[0])
		}
		doc = bytes.Replace(doc, []byte(e[0]), []byte(e[1]), 1)
	}
	return doc
}

// Each edge's reference issue stands for the repeat.
func TestRead_RevalidationRaisesNoSecondIssueForATargetNoRootHolds(t *testing.T) {
	t.Parallel()
	s, doc := duplicateEdgeDoc(t)
	for name, c := range map[string]struct {
		edits    [][2]string
		dangling int
	}{
		"two edges": {
			edits:    [][2]string{{`"target_key":["u1"],"properties":{"w":1}`, `"target_key":["zz"],"properties":{"w":1}`}, {`"target_key":["u3"]`, `"target_key":["zz"]`}},
			dangling: 2,
		},
		"an edge and a record": {
			edits:    [][2]string{{`"target_key":["u3"]`, `"target_key":["zz"]`}, {`"target_key":["u8"]`, `"target_key":["zz"]`}},
			dangling: 1,
		},
	} {
		data := edited(t, doc, c.edits...)
		for _, sev := range []diag.Severity{diag.Error, diag.Warning} {
			_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (graph.Snapshot, error) {
				return snapshot.Unmarshal(t.Context(), data, s, snapshot.WithIntegrityCheck(false), snapshot.WithRevalidation(sev), snapshot.WithWarnings(warn))
			})
			dangling := 0
			for issue := range res.Issues() {
				switch issue.Code() {
				case diag.E_DUPLICATE_EDGE:
					t.Errorf("%s at %s: %s", name, sev, issue.Message())
				case diag.E_SNAPSHOT_DANGLING_REFERENCE:
					dangling++
				}
			}
			if dangling != c.dangling {
				t.Errorf("%s at %s: %d reference issues, want %d: %s", name, sev, dangling, c.dangling, res)
			}
		}
	}
}

// The refused repeat is no record there, so revalidation warns once, for the record the read keeps.
func TestRead_ARefusedRepeatUnderARequiredAssociationDrawsNoWarning(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadString(ctx, "schema \"rq\"\ntype U {\n id String primary\n}\ntype T {\n id String primary\n --> TO_U (one:many) U\n}\n", "rq.yammm", schema.WithWarnings(warn))
	})
	if diagtest.Err(res) != nil {
		t.Fatal(res)
	}
	g := graph.New(s)
	vi, validateErr := instance.NewValidator(s).ValidateOne(ctx, "T", instance.RawInstance{Properties: map[string]any{
		"id": "t1", "to_u": []any{map[string]any{"_target_id": "u8"}, map[string]any{"_target_id": "u9"}},
	}})
	if validateErr != nil {
		t.Fatal(validateErr)
	}
	if err := g.Add(ctx, vi); err != nil {
		t.Fatal(err)
	}
	doc, err := snapshot.Marshal(ctx, g.Snapshot())
	if err != nil {
		t.Fatal(err)
	}
	data := edited(t, doc, [2]string{`"target_key":["u8"]`, `"target_key":["u9"]`})
	_, res = diagtest.Capture(t, func(warn func(diag.Issue)) (graph.Snapshot, error) {
		return snapshot.Unmarshal(ctx, data, s, snapshot.WithIntegrityCheck(false), snapshot.WithRevalidation(diag.Error), snapshot.WithWarnings(warn))
	})
	matchIssues(t, readIssues(res), []string{
		diag.E_SNAPSHOT_MALFORMED.String() + `: unresolved record 1 names target rq#U[["u9"]]`,
		diag.W_SNAPSHOT_UNRESOLVED_REQUIRED.String() + `: `,
	})
}

// The reference issues stand for the repeat.
func TestRead_RevalidationRunsTheInvariantOfARootBesideARepeatNoRootHolds(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s, err := schema.LoadString(ctx, "schema \"ri\"\ntype U {\n id String primary\n}\ntype T {\n id String primary\n name String\n --> TO_U (_:many) U\n ! \"name is not bad\" name != \"bad\"\n}\n", "ri.yammm")
	if err != nil {
		t.Fatal(err)
	}
	g := graph.New(s)
	v := instance.NewValidator(s)
	for _, raw := range []struct {
		typ   string
		props map[string]any
	}{
		{"U", map[string]any{"id": "u1"}},
		{"U", map[string]any{"id": "u2"}},
		{"T", map[string]any{"id": "t1", "name": "good", "to_u": []any{map[string]any{"_target_id": "u1"}, map[string]any{"_target_id": "u2"}}}},
	} {
		vi, err := v.ValidateOne(ctx, raw.typ, instance.RawInstance{Properties: raw.props})
		if err != nil {
			t.Fatal(err)
		}
		if err := g.Add(ctx, vi); err != nil {
			t.Fatal(err)
		}
	}
	doc, readErr := snapshot.Marshal(ctx, g.Snapshot())
	if readErr != nil {
		t.Fatal(readErr)
	}
	data := edited(t, doc,
		[2]string{`"name":"good"`, `"name":"bad"`},
		[2]string{`"target_key":["u1"]`, `"target_key":["u7"]`},
		[2]string{`"target_key":["u2"]`, `"target_key":["u7"]`})
	for _, sev := range []diag.Severity{diag.Error, diag.Warning} {
		_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (graph.Snapshot, error) {
			return snapshot.Unmarshal(ctx, data, s, snapshot.WithIntegrityCheck(false), snapshot.WithRevalidation(sev), snapshot.WithWarnings(warn))
		})
		matchIssues(t, readIssues(res), []string{
			diag.E_SNAPSHOT_DANGLING_REFERENCE.String() + `: edge target ri#U[["u7"]]`,
			diag.E_SNAPSHOT_DANGLING_REFERENCE.String() + `: edge target ri#U[["u7"]]`,
			diag.E_INVARIANT_FAIL.String() + `: `,
		})
	}
}

// Only the listing the validator refused as a repeat leaves the second judgement.
func TestRead_RevalidationJudgesTheValuesOfARepeatNoRootHolds(t *testing.T) {
	t.Parallel()
	s, doc := duplicateEdgeDoc(t)
	data := edited(t, doc,
		[2]string{`"target_key":["u1"],"properties":{"w":1}`, `"target_key":["zz"],"properties":{"w":1}`},
		[2]string{`"target_key":["u3"],"properties":{"w":3}`, `"target_key":["zz"],"properties":{"w":"x"}`},
		[2]string{`"target_key":["u8"]`, `"target_key":["zz"]`})
	_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (graph.Snapshot, error) {
		return snapshot.Unmarshal(t.Context(), data, s, snapshot.WithIntegrityCheck(false), snapshot.WithRevalidation(diag.Warning), snapshot.WithWarnings(warn))
	})
	matchIssues(t, readIssues(res), []string{
		diag.E_SNAPSHOT_DANGLING_REFERENCE.String() + `: edge target de#U[["zz"]]`,
		diag.E_SNAPSHOT_DANGLING_REFERENCE.String() + `: edge target de#U[["zz"]]`,
		diag.E_TYPE_MISMATCH.String() + `: revalidation of de#T[["t1"]]`,
	})
}

// A repeat the limit dropped would leave the second judgement and draw a finding of its own.
func TestRead_RevalidationNamesARepeatTheIssueLimitDropped(t *testing.T) {
	t.Parallel()
	s, doc := duplicateEdgeDoc(t)
	data := edited(t, doc,
		[2]string{`"target_key":["u1"],"properties":{"w":1}`, `"target_key":["zz"],"properties":{"w":1}`},
		[2]string{`"target_key":["u3"],"properties":{"w":3}`, `"target_key":["zz"],"properties":{"w":"x"}`},
		[2]string{`"target_key":["u8"]`, `"target_key":["zz"]`})
	for _, sev := range []diag.Severity{diag.Fatal, diag.Error, diag.Warning} {
		t.Run(sev.String(), func(t *testing.T) {
			t.Parallel()
			_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (graph.Snapshot, error) {
				return snapshot.Unmarshal(t.Context(), data, s, snapshot.WithIntegrityCheck(false),
					snapshot.WithRevalidation(sev), snapshot.WithIssueLimit(1), snapshot.WithWarnings(warn))
			})
			if got := res.CodeCounts(sev); got[diag.E_DUPLICATE_EDGE] != 0 || got[diag.E_TYPE_MISMATCH] != 1 {
				t.Errorf("revalidation findings %v, want one E_TYPE_MISMATCH and no E_DUPLICATE_EDGE: %s", got, res)
			}
			if got := res.CodeCounts(diag.Error)[diag.E_SNAPSHOT_DANGLING_REFERENCE]; got != 2 {
				t.Errorf("E_SNAPSHOT_DANGLING_REFERENCE seen %d times, want 2: %s", got, res)
			}
		})
	}
}
