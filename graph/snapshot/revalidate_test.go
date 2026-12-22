package snapshot_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/graph/snapshot"
	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/instance/path"
	"github.com/simon-lentz/yammm/internal/diagnostictest"
	"github.com/simon-lentz/yammm/internal/schematest"
	"github.com/simon-lentz/yammm/internal/snapparts"
	"github.com/simon-lentz/yammm/internal/snappartstest"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

// placedRow is the provenance of the row at index i of people.json.
func placedRow(i int) instance.Provenance {
	at := location.Position{Line: i + 1, Column: 1, Offset: i}
	return instance.NewProvenance("people.json", path.Root.Key("Person").Index(i), location.Span{Start: at, End: at})
}

func placedRoot(t *testing.T, s schema.Schema, i int, props map[string]any) instance.ValidInstance {
	t.Helper()
	vi, err := instance.NewValidator(s).ValidateOne(t.Context(), "Person", instance.RawInstance{Properties: props, Provenance: placedRow(i)})
	require.NoError(t, err)
	return vi
}

func fan(id string, w int64) map[string]any { return map[string]any{"_target_id": id, "w": w} }

// placedGraph holds teams a to d and a Person p at row 0 with fans a and b.
func placedGraph(t *testing.T) (schema.Schema, *graph.Graph) {
	t.Helper()
	ctx := t.Context()
	s := loadSchema(t, "placed")
	g := graph.New(s)
	v := instance.NewValidator(s)
	for _, id := range []string{"a", "b", "c", "d"} {
		vi, err := v.ValidateOne(ctx, "Team", instance.RawInstance{Properties: map[string]any{"id": id}})
		require.NoError(t, err)
		require.NoError(t, g.Add(ctx, vi))
	}
	p := placedRoot(t, s, 0, map[string]any{"id": "p", "age": int64(30), "fans": []any{fan("a", 1), fan("b", 2)}})
	require.NoError(t, g.Add(ctx, p))
	return s, g
}

// One merged root's breach, judged by graph.Graph.Check and by a revalidating read of the graph's snapshot.
func TestUnmarshal_RevalidationPlacesABreachWhereCheckDoes(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s, g := placedGraph(t)
	_, err := g.AddOrMerge(ctx, placedRoot(t, s, 1, map[string]any{"id": "p", "fans": []any{fan("c", 3), fan("d", 4)}}))
	require.NoError(t, err)
	data := mustMarshal(t, g.Snapshot())
	breach := func(err error) diagnostic.Issue {
		t.Helper()
		for is := range diagnostictest.Failures(t, err).Issues() {
			if is.Code() == instance.E_INVARIANT_FAIL {
				return is
			}
		}
		require.Fail(t, "no E_INVARIANT_FAIL", "%v", err)
		return diagnostic.Issue{}
	}
	checked := breach(g.Check(ctx))
	_, readErr := snapshot.Unmarshal(ctx, data, s, snapshot.WithRevalidation(diagnostic.Error))
	read := breach(readErr)
	require.Equal(t, "people.json", checked.SourceName())
	require.Equal(t, "$.Person[0]", checked.Path())
	assert.Equal(t, checked.SourceName(), read.SourceName())
	assert.Equal(t, checked.Path(), read.Path())
}

// The fans a to c become three listings of zz, which no root holds. The second also holds a w the type
// refuses, so the third is the repeat, which leaves the second judgement.
func TestRead_RevalidationPlacesEachFindingUnderTheRootsProvenance(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s, g := placedGraph(t)
	_, err := g.AddOrMerge(ctx, placedRoot(t, s, 0, map[string]any{"id": "p", "fans": []any{fan("c", 3)}}))
	require.NoError(t, err)
	doc := mustMarshal(t, g.Snapshot())
	require.Contains(t, string(doc), `"provenance":{"source_name":"people.json","path":"$.Person[0]"}`)
	for _, c := range []struct {
		name  string
		edits [][2]string
		want  map[string]diagnostic.Code
	}{
		{
			name:  "a property",
			edits: [][2]string{{`"age":30`, `"age":200`}},
			want:  map[string]diagnostic.Code{"$.Person[0].age": instance.E_CONSTRAINT_FAIL},
		},
		{
			name: "an edge property beside a repeat",
			edits: [][2]string{
				{`"target_key":["a"],"properties":{"w":1}`, `"target_key":["zz"],"properties":{"w":1}`},
				{`"target_key":["b"],"properties":{"w":2}`, `"target_key":["zz"],"properties":{"w":"x"}`},
				{`"target_key":["c"],"properties":{"w":3}`, `"target_key":["zz"],"properties":{"w":3}`},
			},
			want: map[string]diagnostic.Code{"$.Person[0].fans[1].w": instance.E_TYPE_MISMATCH},
		},
	} {
		data := edited(t, doc, c.edits...)
		check := func(t *testing.T, res diagnostic.Result) {
			t.Helper()
			got := make(map[string]diagnostic.Code)
			for is := range res.Issues() {
				if is.Code() == snapshot.E_SNAPSHOT_DANGLING_REFERENCE {
					continue
				}
				assert.Equal(t, "people.json", is.SourceName(), "%s %s", is.Code(), is.Message())
				got[is.Path()] = is.Code()
			}
			assert.Equal(t, c.want, got)
		}
		opts := []snapshot.Option{snapshot.WithIntegrityCheck(false), snapshot.WithRevalidation(diagnostic.Warning)}
		t.Run(c.name+"/Unmarshal", func(t *testing.T) {
			t.Parallel()
			_, res := loadIssues(t, data, s, opts...)
			check(t, res)
		})
		t.Run(c.name+"/Verify", func(t *testing.T) {
			t.Parallel()
			check(t, verifyIssues(t, data, s, opts...))
		})
	}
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
		for _, sev := range []diagnostic.Severity{diagnostic.Error, diagnostic.Warning} {
			_, res := loadIssues(t, data, s, snapshot.WithIntegrityCheck(false), snapshot.WithRevalidation(sev))
			assert.False(t, res.HasCode(instance.E_DUPLICATE_EDGE), "%s at %s: %s", name, sev, res)
			assert.Equal(t, c.dangling, issueCodes(res)[snapshot.E_SNAPSHOT_DANGLING_REFERENCE], "%s at %s: %s", name, sev, res)
		}
	}
}

// The refused repeat is no record there, so revalidation warns once, for the record the read keeps.
func TestRead_ARefusedRepeatUnderARequiredAssociationDrawsNoWarning(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.LoadString(ctx, "schema \"rq\"\ntype U {\n id String primary\n}\ntype T {\n id String primary\n --> TO_U (one:many) U\n}\n", "rq.yammm", schema.WithWarnings(warn))
	})
	require.NoError(t, diagnostictest.Err(res))
	g := graph.New(s)
	vi, validateErr := instance.NewValidator(s).ValidateOne(ctx, "T", instance.RawInstance{Properties: map[string]any{
		"id": "t1", "to_u": []any{map[string]any{"_target_id": "u8"}, map[string]any{"_target_id": "u9"}},
	}})
	require.NoError(t, validateErr)
	require.NoError(t, g.Add(ctx, vi))
	doc := mustMarshal(t, g.Snapshot())
	data := edited(t, doc, [2]string{`"target_key":["u8"]`, `"target_key":["u9"]`})
	_, res = loadIssues(t, data, s, snapshot.WithIntegrityCheck(false), snapshot.WithRevalidation(diagnostic.Error))
	matchIssues(t, readIssues(res), []string{
		snapshot.E_SNAPSHOT_MALFORMED.String() + `: unresolved record 1 names target rq#U[["u9"]]`,
		snapshot.W_SNAPSHOT_UNRESOLVED_REQUIRED.String() + `: `,
	})
}

// The reference issues stand for the repeat.
func TestRead_RevalidationRunsTheInvariantOfARootBesideARepeatNoRootHolds(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s, err := schema.LoadString(ctx, "schema \"ri\"\ntype U {\n id String primary\n}\ntype T {\n id String primary\n name String\n --> TO_U (_:many) U\n ! \"name is not bad\" name != \"bad\"\n}\n", "ri.yammm")
	require.NoError(t, err)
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
		require.NoError(t, err)
		require.NoError(t, g.Add(ctx, vi))
	}
	doc := mustMarshal(t, g.Snapshot())
	data := edited(t, doc,
		[2]string{`"name":"good"`, `"name":"bad"`},
		[2]string{`"target_key":["u1"]`, `"target_key":["u7"]`},
		[2]string{`"target_key":["u2"]`, `"target_key":["u7"]`})
	for _, sev := range []diagnostic.Severity{diagnostic.Error, diagnostic.Warning} {
		_, res := loadIssues(t, data, s, snapshot.WithIntegrityCheck(false), snapshot.WithRevalidation(sev))
		matchIssues(t, readIssues(res), []string{
			snapshot.E_SNAPSHOT_DANGLING_REFERENCE.String() + `: edge target ri#U[["u7"]]`,
			snapshot.E_SNAPSHOT_DANGLING_REFERENCE.String() + `: edge target ri#U[["u7"]]`,
			instance.E_INVARIANT_FAIL.String() + `: `,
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
	_, res := loadIssues(t, data, s, snapshot.WithIntegrityCheck(false), snapshot.WithRevalidation(diagnostic.Warning))
	matchIssues(t, readIssues(res), []string{
		snapshot.E_SNAPSHOT_DANGLING_REFERENCE.String() + `: edge target de#U[["zz"]]`,
		snapshot.E_SNAPSHOT_DANGLING_REFERENCE.String() + `: edge target de#U[["zz"]]`,
		instance.E_TYPE_MISMATCH.String() + `: revalidation of de#T[["t1"]]`,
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
	for _, sev := range []diagnostic.Severity{diagnostic.Fatal, diagnostic.Error, diagnostic.Warning} {
		t.Run(sev.String(), func(t *testing.T) {
			t.Parallel()
			_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (graph.Snapshot, error) {
				return snapshot.Unmarshal(t.Context(), data, s, snapshot.WithIntegrityCheck(false),
					snapshot.WithRevalidation(sev), snapshot.WithIssueLimit(1), snapshot.WithWarnings(warn))
			})
			got := res.CodeCounts(sev)
			assert.Zero(t, got[instance.E_DUPLICATE_EDGE], "%s", res)
			assert.Equal(t, 1, got[instance.E_TYPE_MISMATCH], "%s", res)
			assert.Equal(t, 2, res.CodeCounts(diagnostic.Error)[snapshot.E_SNAPSHOT_DANGLING_REFERENCE], "%s", res)
		})
	}
}

// revalItemsDocument draws 102 findings in one row: 101 Items that violate the sku pattern, and one
// unresolved association.
func revalItemsDocument(t *testing.T, s schema.Schema) []byte {
	t.Helper()
	items := make([]any, 0, 101)
	for i := range 101 {
		items = append(items, map[string]any{"sku": fmt.Sprintf("sku-%d", i)})
	}
	return revalDocumentOf(t, s, []instance.ValidInstance{
		schematest.Valid(t, s, "Thing", map[string]any{"id": "t1", "count": int64(5), "items": items}),
	}, revalEdit{`"sku":"sku-`, `"sku":"bad-`})
}

func TestLoad_RevalidationSharesTheLoadsIssueLimit(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "reval")
	data := revalItemsDocument(t, s)

	tests := []struct {
		name        string
		limit       int
		wantLen     int
		wantReached bool
		wantDropped int
	}{
		{name: "unlimited", limit: 0, wantLen: 102, wantReached: false, wantDropped: 0},
		{name: "limit 50", limit: 50, wantLen: 50, wantReached: true, wantDropped: 52},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			res := refusedLoad(t, s, data, snapshot.WithIssueLimit(tt.limit))
			assert.Equal(t, tt.wantLen, res.Len())
			assert.Equal(t, tt.wantReached, res.LimitReached())
			assert.Equal(t, tt.wantDropped, res.DroppedCount())
			assert.Equal(t, 102, res.SeverityCounts().Errors)
		})
	}
}

func TestLoad_RevalidatorTakesNoCapBelowFailure(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "reval")
	data := revalItemsDocument(t, s)
	for _, limit := range []int{0, 1, 50} {
		delivered := 0
		_, err := snapshot.Unmarshal(t.Context(), data, s,
			snapshot.WithRevalidation(diagnostic.Warning), snapshot.WithIssueLimit(limit),
			snapshot.WithWarnings(func(diagnostic.Issue) { delivered++ }))
		require.NoError(t, err, "limit %d", limit)
		assert.Equal(t, 102, delivered, "limit %d", limit)
	}
}

func TestLoad_RevalidationRefusesAnIntegerPastInt64AtAnInteger(t *testing.T) {
	t.Parallel()
	s, gauge := loadNumberRuleSchema(t)
	for prop, refused := range map[string]bool{"count": true, "level": false} {
		doc := numberRuleDoc(t, s, gauge, prop, json.Number("9223372036854775808"))
		_, res := loadIssues(t, rehashDocument(t, doc), s, snapshot.WithRevalidation(diagnostic.Error))
		assert.Equal(t, refused, res.HasCode(instance.E_TYPE_MISMATCH), "%s %s", prop, res)
	}
}

// revalidationFindings returns the code and message of each issue the revalidation of the root named by
// prefix drew.
func revalidationFindings(res diagnostic.Result, prefix string) []string {
	var out []string
	for issue := range res.Issues() {
		if msg, ok := strings.CutPrefix(issue.Message(), prefix); ok {
			out = append(out, issue.Code().String()+": "+msg)
		}
	}
	return out
}

// A refused root is no refused record: a sound record there is still reported.
func TestLoad_ARefusedRecordDrawsNoRequiredWarning(t *testing.T) {
	t.Parallel()
	s, doc := singleBreakDoc(t)
	withKey := editOnce(t, sbAbsent, `"target_key":null`, `"target_key":["c1"]`)
	two := sbLost("p2", "EMPLOYER", 1, `["c8"]`, `{"since":8888}`) + `,` + sbLost("p2", "EMPLOYER", 1, `["c9"]`, `{"since":9999}`)
	for name, c := range map[string]struct {
		edit       func(string) string
		refused    diagnostic.Code
		wantClient int
		wantEmploy int
	}{
		"a refused record, beside a sound one at its root": {
			edit:       func(d string) string { return editOnce(t, d, sbAbsent, withKey) },
			refused:    snapshot.E_SNAPSHOT_MALFORMED,
			wantClient: 1,
		},
		"two sound records at a root their count refuses": {
			edit:       func(d string) string { return editOnce(t, d, sbAbsent, two) },
			refused:    graph.E_GRAPH_CARDINALITY,
			wantClient: 1, wantEmploy: 2,
		},
		"two sound records at a root whose stored key is refused": {
			edit: func(d string) string {
				return editOnce(t, d, sbP2, editOnce(t, sbP2, `"key":["p2"]`, `"key":["px"]`))
			},
			refused:    snapshot.E_SNAPSHOT_MALFORMED,
			wantClient: 1, wantEmploy: 1,
		},
		"two sound records in a document whose walk accepts no root": {
			edit: func(d string) string {
				return regexp.MustCompile(`"key":\[[^\]]*\],"properties":\{`).ReplaceAllString(d, `$0"ghost":1,`)
			},
			refused:    snapshot.E_SNAPSHOT_MALFORMED,
			wantClient: 1, wantEmploy: 1,
		},
	} {
		for _, sev := range []diagnostic.Severity{diagnostic.Warning, diagnostic.Error} {
			t.Run(name+"/"+sev.String(), func(t *testing.T) {
				t.Parallel()
				_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (graph.Snapshot, error) {
					return snapshot.Unmarshal(t.Context(), rehashDocument(t, []byte(c.edit(doc))), s,
						snapshot.WithIssueLimit(0), snapshot.WithRevalidation(sev), snapshot.WithWarnings(warn))
				})
				assert.True(t, res.HasCode(c.refused), "want %s: %s", c.refused, res)
				client, employ := 0, 0
				for issue := range res.Issues() {
					if issue.Code() != snapshot.W_SNAPSHOT_UNRESOLVED_REQUIRED {
						continue
					}
					switch {
					case strings.Contains(issue.Message(), `"CLIENTS"`):
						client++
					case strings.Contains(issue.Message(), `"EMPLOYER"`):
						employ++
					}
				}
				assert.Equal(t, c.wantClient, client, "%s", res)
				assert.Equal(t, c.wantEmploy, employ, "%s", res)
			})
		}
	}
}

func TestLoad_RequiredWarningsPrecedeARootsFindings(t *testing.T) {
	t.Parallel()
	s, doc := singleBreakDoc(t)
	bad := editOnce(t, doc, sbP2, strings.Replace(sbP2, `"id":"p2"`, `"age":999,"id":"p2"`, 1))
	_, res := loadIssues(t, rehashDocument(t, bad), s, snapshot.WithIssueLimit(2), snapshot.WithRevalidation(diagnostic.Warning))
	assert.Equal(t, 2, issueCodes(res)[snapshot.W_SNAPSHOT_UNRESOLVED_REQUIRED], "%s", res)
	_, whole := loadIssues(t, rehashDocument(t, bad), s, snapshot.WithIssueLimit(0), snapshot.WithRevalidation(diagnostic.Warning))
	assert.True(t, whole.HasCode(instance.E_CONSTRAINT_FAIL), "no finding for the value the cap dropped:\n%s", whole)
}

func TestLoad_RequiredWarningCutsASourceKeyAndNamesItsRelation(t *testing.T) {
	t.Parallel()
	s, doc := singleBreakDoc(t)
	long := strings.Repeat("k", 80)
	_, res := loadIssues(t, rehashDocument(t, strings.ReplaceAll(doc, `"p2"`, `"`+long+`"`)), s, snapshot.WithIssueLimit(0), snapshot.WithRevalidation(diagnostic.Warning))
	relations := map[string]bool{}
	for issue := range res.Issues() {
		if issue.Code() != snapshot.W_SNAPSHOT_UNRESOLVED_REQUIRED {
			continue
		}
		assert.NotContains(t, issue.Message(), long)
		for _, d := range issue.Details() {
			if d.Key == diagnostic.DetailKeyRelation {
				relations[d.Value] = true
			}
		}
	}
	assert.True(t, relations["EMPLOYER"], "the warnings' relation details are %v, want EMPLOYER and CLIENTS:\n%s", relations, res)
	assert.True(t, relations["CLIENTS"], "the warnings' relation details are %v, want EMPLOYER and CLIENTS:\n%s", relations, res)
}

// The validator is the oracle: it judges the raw edge the record states.
func TestLoad_RevalidationJudgesARecordAsTheValidatorJudgesItsEdge(t *testing.T) {
	t.Parallel()
	s, doc := singleBreakDoc(t)
	v := instance.NewValidator(s)
	for name, c := range map[string]struct {
		from, to string
		root     string
		raw      map[string]any
	}{
		"under a (one) association": {
			from: sbAbsent, to: sbLost("p2", "EMPLOYER", 1, `["c9"]`, `{"since":9999}`), root: "p2",
			raw: map[string]any{"id": "p2", "clients": []any{}, "employer": map[string]any{"_target_id": "c9", "since": json.Number("9999")}},
		},
		"under a (many) association": {
			from: sbKnowsLost, to: strings.Replace(sbKnowsLost, `{"note":"m"}`, `{"note":7}`, 1), root: "p2",
			raw: map[string]any{"id": "p2", "clients": []any{}, "knows": []any{map[string]any{"_target_id": "p8", "note": json.Number("7")}}},
		},
		"the second of two records under a (many) association": {
			from: sbKnowsLost, to: sbKnowsLost + `,` + sbLost("p2", "KNOWS", 4, `["p7"]`, `{"note":7}`), root: "p2",
			raw: map[string]any{"id": "p2", "clients": []any{}, "knows": []any{
				map[string]any{"_target_id": "p8", "note": "m"},
				map[string]any{"_target_id": "p7", "note": json.Number("7")},
			}},
		},
		"beside an edge of the association": {
			from: sbUnresolved, to: sbUnresolved + sbLost("p1", "KNOWS", 4, `["p8"]`, `{"note":7}`) + `,`, root: "p1",
			raw: map[string]any{"id": "p1", "knows": []any{
				map[string]any{"_target_id": "p2", "note": "n"},
				map[string]any{"_target_id": "p8", "note": json.Number("7")},
			}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, vres := diagnostictest.Issues(t, func() (instance.ValidInstance, error) {
				return v.ValidateOne(t.Context(), "Person", instance.RawInstance{Properties: c.raw})
			})
			var want []string
			for issue := range vres.Issues() {
				want = append(want, issue.Code().String()+": "+issue.Message())
			}
			require.Len(t, want, 1, "%s", vres)
			edited := []byte(editOnce(t, doc, c.from, c.to))
			prefix := `revalidation of sb#Person[["` + c.root + `"]]: `
			for _, sev := range []diagnostic.Severity{diagnostic.Warning, diagnostic.Error} {
				_, res := loadIssues(t, rehashDocument(t, edited), s, snapshot.WithIssueLimit(0), snapshot.WithRevalidation(sev))
				got := revalidationFindings(res, prefix)
				if assert.Len(t, got, 1, "%s %s", sev, res) {
					assert.Equal(t, want[0], got[0], "%s %s", sev, res)
				}
				assert.Equal(t, sev == diagnostic.Error, diagnostictest.Err(res) != nil, "%s %s", sev, res)
			}
			_, err := snapshot.Unmarshal(t.Context(), rehashDocument(t, edited), s, snapshot.WithIssueLimit(0))
			assert.NoError(t, err)
		})
	}
}

func TestLoad_RevalidationJudgesNoRecordACheckRefuses(t *testing.T) {
	t.Parallel()
	s, doc := singleBreakDoc(t)
	for name, c := range map[string]struct{ from, to string }{
		"under a (one) association": {from: sbAbsent, to: sbLost("p2", "EMPLOYER", 1, `["c1"]`, `{"since":9999}`)},
		"under a (many) association": {
			from: sbKnowsLost, to: strings.Replace(strings.Replace(sbKnowsLost, `{"note":"m"}`, `{"note":7}`, 1), `["p8"]`, `["p1"]`, 1),
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			edited := []byte(editOnce(t, doc, c.from, c.to))
			for _, sev := range []diagnostic.Severity{diagnostic.Warning, diagnostic.Error} {
				_, res := loadIssues(t, rehashDocument(t, edited), s, snapshot.WithIssueLimit(0), snapshot.WithRevalidation(sev))
				assert.Empty(t, revalidationFindings(res, `revalidation of sb#Person[["p2"]]: `), "%s %s", sev, res)
				assert.True(t, drew(res, snapshot.E_SNAPSHOT_MALFORMED, "which a root holds"), "%s: %s", sev, res)
			}
		})
	}
}

// gatedDoc is gatedHashedDoc with its integrity hash blanked.
func gatedDoc(t *testing.T) (schema.Schema, string) {
	t.Helper()
	s, doc := gatedHashedDoc(t)
	return s, doc
}

// gatedHashedDoc is a document Graph.Add built: B b1, and A a1 whose KNOWS edge and BEST edge name b9, so
// each is a target_missing record.
func gatedHashedDoc(t *testing.T) (schema.Schema, string) {
	t.Helper()
	s := loadSchema(t, "gr")
	v := instance.NewValidator(s)
	g := graph.New(s)
	for _, c := range []struct {
		typ   string
		props map[string]any
	}{
		{"B", map[string]any{"id": "b1"}},
		{"A", map[string]any{
			"id": "a1", "knows": []any{map[string]any{"_target_id": "b9", "since": 1}},
			"best": map[string]any{"_target_id": "b9", "since": 1},
		}},
	} {
		vi, err := v.ValidateOne(t.Context(), c.typ, instance.RawInstance{Properties: c.props})
		require.NoError(t, err, c.typ)
		require.NoError(t, g.Add(t.Context(), vi), c.typ)
	}
	data := mustMarshal(t, g.Snapshot())
	return s, string(data)
}

func TestLoad_RevalidationRunsNoRootACheckRefusedAUnitOf(t *testing.T) {
	t.Parallel()
	s, doc := gatedDoc(t)
	knows := `"relation":"KNOWS","target_type":1,"target_key":["b9"],"required":true,"reason":"target_missing","properties":{"since":1}`
	best := `"relation":"BEST","target_type":1,"target_key":["b9"],"required":false,"reason":"target_missing","properties":{"since":1}`
	for name, c := range map[string]struct {
		from, to string
		code     diagnostic.Code
		phrase   string
	}{
		"a record its fact refuses, under an association an invariant reads": {
			from: knows, to: strings.Replace(knows, `["b9"]`, `["b1"]`, 1),
			code: snapshot.E_SNAPSHOT_MALFORMED, phrase: "which a root holds",
		},
		"a record its own check refuses, under an association an invariant reads": {
			from: knows, to: strings.Replace(knows, `{"since":1}`, `{"ghost":1,"since":1}`, 1),
			code: snapshot.E_SNAPSHOT_MALFORMED, phrase: `"ghost"`,
		},
		"a required association holding no record, which an invariant reads": {
			from: `,{"source_type":0,"source_key":["a1"],` + knows + `}`, to: "",
			code: snapshot.E_SNAPSHOT_MALFORMED, phrase: `under the required association "KNOWS"`,
		},
		"a record whose source row is absent, under an association an invariant reads": {
			from: `{"source_type":0,"source_key":["a1"],` + knows, to: `{"source_type":null,"source_key":["a1"],` + knows,
			code: snapshot.E_SNAPSHOT_MALFORMED, phrase: "carries no types-table row",
		},
		"a record whose source row the table does not hold, under an association an invariant reads": {
			from: `{"source_type":0,"source_key":["a1"],` + knows, to: `{"source_type":99,"source_key":["a1"],` + knows,
			code: snapshot.E_SNAPSHOT_MALFORMED, phrase: "references types table row 99",
		},
		"a (one) association holding two records, the first outside its bounds": {
			from: best, to: strings.Replace(best, `{"since":1}`, `{"since":500}`, 1) + `},{"source_type":0,"source_key":["a1"],` + best,
			code: graph.E_GRAPH_CARDINALITY, phrase: `(one) association "BEST"`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			edited := []byte(editOnce(t, doc, c.from, c.to))
			for _, sev := range []diagnostic.Severity{diagnostic.Warning, diagnostic.Error} {
				for _, read := range []struct {
					name string
					res  func() diagnostic.Result
				}{
					{"Load", func() diagnostic.Result {
						_, res := loadIssues(t, rehashDocument(t, edited), s, snapshot.WithIssueLimit(0), snapshot.WithRevalidation(sev))
						return res
					}},
					{"Verify", func() diagnostic.Result {
						return verifyIssues(t, rehashDocument(t, edited), s, snapshot.WithIssueLimit(0), snapshot.WithRevalidation(sev))
					}},
				} {
					res := read.res()
					assert.Empty(t, revalidationFindings(res, `revalidation of gr#A[["a1"]]: `), "%s %s %s", read.name, sev, res)
					assert.True(t, drew(res, c.code, c.phrase), "%s at %s: no %s naming %q:\n%s", read.name, sev, c.code, c.phrase, res)
				}
			}
		})
	}
}

// A record there names the address and not a root, so neither root's records are known.
func TestLoad_RevalidationRunsNoRootAtAnAddressAnotherRootStandsAt(t *testing.T) {
	t.Parallel()
	s, doc := gatedDoc(t)
	holder := `{"key":["a1"],"properties":{"id":"a1"},"provenance":null}`
	best := `{"target_type":1,"target_key":["b1"],"properties":{"since":1}}`
	bestRecord := `"relation":"BEST","target_type":1,"target_key":["b9"],"required":false,"reason":"target_missing","properties":{"since":1}`
	knowsRecord := `"relation":"KNOWS","target_type":1,"target_key":["b9"],"required":true,"reason":"target_missing","properties":{"since":1}`
	for name, edits := range map[string][][2]string{
		"a duplicate whose (one) association holds two edges, beside a record outside its bounds": {
			{holder, holder + `,{"key":["a1"],"properties":{"id":"a1"},"edges":{"BEST":[` + best + `,` + best + `]},"provenance":null}`},
			{knowsRecord, strings.Replace(knowsRecord, `{"since":1}`, `{"since":500}`, 1)},
		},
		"a (one) record outside its bounds at the address": {
			{holder, holder + `,` + holder},
			{bestRecord, strings.Replace(bestRecord, `{"since":1}`, `{"since":500}`, 1)},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			edited := doc
			for _, e := range edits {
				edited = editOnce(t, edited, e[0], e[1])
			}
			for _, sev := range []diagnostic.Severity{diagnostic.Warning, diagnostic.Error} {
				_, res := loadIssues(t, rehashDocument(t, edited), s, snapshot.WithIssueLimit(0), snapshot.WithRevalidation(sev))
				assert.Empty(t, revalidationFindings(res, `revalidation of gr#A[["a1"]]: `), "%s %s", sev, res)
				assert.True(t, res.HasCode(graph.E_DUPLICATE_PK), "%s: %s", sev, res)
			}
		})
	}
}

// A refusal capped at one failure holds the hash mismatch over the value's finding.
func TestLoad_RevalidationFindingsFollowTheIntegrityCheck(t *testing.T) {
	t.Parallel()
	s, doc := gatedHashedDoc(t)
	knows := `"relation":"KNOWS","target_type":1,"target_key":["b9"],"required":true,"reason":"target_missing","properties":{"since":1}`
	edited := []byte(editOnce(t, doc, knows, strings.Replace(knows, `{"since":1}`, `{"since":500}`, 1)))
	for _, sev := range []diagnostic.Severity{diagnostic.Warning, diagnostic.Error} {
		_, err := snapshot.Unmarshal(t.Context(), edited, s, snapshot.WithIssueLimit(1), snapshot.WithRevalidation(sev))
		res := diagnostictest.Failures(t, err)
		var got []diagnostic.Code
		for issue := range res.Issues() {
			got = append(got, issue.Code())
		}
		if assert.Len(t, got, 1, "%s %s", sev, res) {
			assert.Equal(t, snapshot.E_SNAPSHOT_INTEGRITY_MISMATCH, got[0], "%s %s", sev, res)
		}
	}
}

func TestLoad_RevalidationFindingsFollowEveryStructuralIssue(t *testing.T) {
	t.Parallel()
	s, doc := gatedDoc(t)
	knows := `"relation":"KNOWS","target_type":1,"target_key":["b9"]`
	edited := []byte(editOnce(t, doc, knows, strings.Replace(knows, `["b9"]`, `["b1"]`, 1)))
	for _, sev := range []diagnostic.Severity{diagnostic.Warning, diagnostic.Error} {
		_, res := loadIssues(t, rehashDocument(t, edited), s, snapshot.WithIssueLimit(1), snapshot.WithRevalidation(sev))
		var got []string
		for issue := range res.Issues() {
			got = append(got, issue.Code().String()+": "+issue.Message())
		}
		if assert.Len(t, got, 1, "%s", sev) {
			assert.True(t, strings.HasPrefix(got[0], "E_SNAPSHOT_MALFORMED: "), "a cap of 1 at %s keeps %q, want the record fact", sev, got)
			assert.Contains(t, got[0], "which a root holds", "%s", sev)
		}
	}
}

const recordSourceSchema = `schema "rs"

type Event {
	at Timestamp primary
	--> NEXT (_:one) Event {
		weight Integer[0, 10]
	}
}
`

func TestLoad_RevalidationFindsARecordAtItsSourceKey(t *testing.T) {
	t.Parallel()
	s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.LoadString(t.Context(), recordSourceSchema, "rs.yammm", schema.WithWarnings(warn))
	})
	require.NoError(t, diagnostictest.Err(res))
	vi, res := diagnostictest.Issues(t, func() (instance.ValidInstance, error) {
		return instance.NewValidator(s).ValidateOne(t.Context(), "Event", instance.RawInstance{Properties: map[string]any{
			"at":   "2024-01-01T00:00:00Z",
			"next": map[string]any{"_target_at": "2030-01-01T00:00:00Z", "weight": 5},
		}})
	})
	require.NoError(t, diagnostictest.Err(res))
	g := graph.New(s)
	require.NoError(t, g.Add(t.Context(), vi))
	data := mustMarshal(t, g.Snapshot())
	doc := editOnce(t, string(data), `"weight":5`, `"weight":50`)
	opts := []snapshot.Option{snapshot.WithIntegrityCheck(false), snapshot.WithIssueLimit(0)}
	_, err := snapshot.Unmarshal(t.Context(), rehashDocument(t, []byte(doc)), s, opts...)
	require.NoError(t, err)
	_, res = loadIssues(t, rehashDocument(t, doc), s, append(opts, snapshot.WithRevalidation(diagnostic.Error))...)
	got := revalidationFindings(res, "revalidation of rs#Event[[")
	if assert.Len(t, got, 1) {
		assert.Contains(t, got[0], "E_CONSTRAINT_FAIL: ")
		assert.Equal(t, 1, res.Len())
	}
}

func TestLoad_RevalidationJudgesAGrandchildsValues(t *testing.T) {
	t.Parallel()
	s, doc := singleBreakDoc(t)
	edited := []byte(editOnce(t, doc, sbInnerBox, strings.Replace(sbInnerBox, `"n":2`, `"n":"x"`, 1)))
	_, err := snapshot.Unmarshal(t.Context(), rehashDocument(t, edited), s, snapshot.WithIssueLimit(0))
	require.NoError(t, err)
	_, res := loadIssues(t, rehashDocument(t, edited), s, snapshot.WithIssueLimit(0), snapshot.WithRevalidation(diagnostic.Error))
	got := revalidationFindings(res, `revalidation of sb#Order[["o1"]]: `)
	if assert.Len(t, got, 1, "%s", res) {
		assert.True(t, strings.HasPrefix(got[0], "E_TYPE_MISMATCH: "), "revalidation reports %q, want one E_TYPE_MISMATCH for the inner Box's n:\n%s", got, res)
		assert.Contains(t, got[0], `"n"`, "%s", res)
	}
}

func TestLoad_RevalidationMatrix(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "reval")

	cases := []struct {
		name string
		edit revalEdit
		want diagnostic.Code
	}{
		{"bound", revalEdit{`"count":5`, `"count":99`}, instance.E_CONSTRAINT_FAIL},
		{"enum", revalEdit{`"state":"on"`, `"state":"neither"`}, instance.E_CONSTRAINT_FAIL},
		{"pattern", revalEdit{`"code":"c-9"`, `"code":"bad"`}, instance.E_CONSTRAINT_FAIL},
		{"invariant", revalEdit{`"t1"`, `"banned"`}, instance.E_INVARIANT_FAIL},
		{"required_composition", revalEdit{`,"composed":\{"ITEMS":\[.*?\]\}`, ""}, instance.E_UNRESOLVED_REQUIRED_COMPOSITION},
		{"composed_child_constraint", revalEdit{`"sku":"sku-1"`, `"sku":"bad"`}, instance.E_CONSTRAINT_FAIL},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			data := revalDocument(t, s, revalThing(), tc.edit)

			_, plain := loadIssues(t, data, s)
			require.NoError(t, diagnostictest.Err(plain), plain.String())
			require.False(t, plain.HasCode(tc.want), "plain Load already reports %s; the option gates nothing", tc.want)

			snap, res := loadIssues(t, data, s, snapshot.WithRevalidation(diagnostic.Warning))
			require.NoError(t, diagnostictest.Err(res), res.String())
			require.False(t, snap.IsZero(), "Warning-severity revalidation refused the load: %s", res.String())
			assert.True(t, res.HasCode(tc.want), "revalidation did not report %s: %s", tc.want, res.String())

			snap, res = loadIssues(t, data, s, snapshot.WithRevalidation(diagnostic.Error))
			assert.True(t, snap.IsZero(), "Error-severity revalidation returned a snapshot for a failing document")
			assert.Error(t, diagnostictest.Err(res))
		})
	}
}

func TestLoad_RevalidationCleanDataSilent(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "reval")
	data := revalCleanDocument(t, s)

	snap, lres := loadIssues(t, data, s, snapshot.WithRevalidation(diagnostic.Error))
	require.False(t, snap.IsZero(), "clean validator-built data failed revalidation: %s", lres.String())
	require.NoError(t, diagnostictest.Err(lres), lres.String())
	assert.Zero(t, lres.Len(), "%s", lres)
}

// One of the cancellations falls inside a revalidated row, which then reports the validator's Fatal
// E_CONTEXT_CANCELLED and no Warning about the data.
func TestLoad_RevalidationReportsACancelledRowAtItsOwnSeverity(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "reval")
	data := revalCleanDocument(t, s)

	sawRow := false
	for after := int64(1); ; after++ {
		ctx := yammmtest.NewCheckContext(t.Context(), after)
		snap, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (graph.Snapshot, error) {
			return snapshot.Unmarshal(ctx, data, s, snapshot.WithRevalidation(diagnostic.Warning), snapshot.WithWarnings(warn))
		})
		if ctx.Checks() < after {
			require.False(t, snap.IsZero(), "an uncancelled load failed: %s", res)
			break
		}
		require.True(t, snap.IsZero(), "poll %d: a cancelled load returned a snapshot", after)
		require.True(t, res.HasCode(diagnostic.E_CONTEXT_CANCELLED), "poll %d: a cancelled load did not report the cancellation: %s", after, res)
		assert.Equal(t, 1, res.Len(), "poll %d: %s", after, res)
		for issue := range res.Issues() {
			if !assert.Equal(t, diagnostic.E_CONTEXT_CANCELLED, issue.Code(), "poll %d: %s", after, issue.Message()) {
				continue
			}
			assert.Equal(t, diagnostic.Fatal, issue.Severity(), "poll %d: %s", after, issue.Message())
			assert.False(t, strings.HasPrefix(issue.Message(), "revalidation of"), "poll %d: the cancellation was reported as a finding about the data: %s", after, issue.Message())
			if issue.Path() == "$" {
				sawRow = true
			}
		}
	}
	require.True(t, sawRow, "no cancellation landed inside a revalidated row")
}

// A literal just below the int64 minimum would round to math.MinInt64 and pass if it were read as a float.
func TestLoad_RevalidationJudgesANumberByItsText(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s, err := schema.LoadString(ctx, `schema "num"

type T {
	id String primary
	n Integer
	f Float
	s String
}
`, "num.yammm")
	require.NoError(t, err)
	vi, validateErr := instance.NewValidator(s).ValidateOne(ctx, "T", instance.RawInstance{
		Properties: map[string]any{"id": "a", "n": int64(7), "f": 1.5, "s": "x"},
	})
	require.NoError(t, validateErr)
	g := graph.New(s)
	require.NoError(t, g.Add(ctx, vi))
	clean := mustMarshal(t, g.Snapshot())
	for _, c := range []struct {
		name, from, to string
		code           diagnostic.Code
		message        string
	}{
		{name: "untouched"},
		{name: "an Integer below int64", from: `"n":7`, to: `"n":-9223372036854775809`, code: instance.E_TYPE_MISMATCH, message: "an integer outside the int64 range: -9223372036854775809"},
		{name: "an Integer above int64", from: `"n":7`, to: `"n":9223372036854775808`, code: instance.E_TYPE_MISMATCH, message: "an integer outside the int64 range: 9223372036854775808"},
		{name: "a Float holding a wide integer", from: `"f":1.5`, to: `"f":99999999999999999999`},
		{name: "an Integer written 7.0", from: `"n":7`, to: `"n":7.0`, code: instance.E_TYPE_MISMATCH, message: "expected integer, got float 7.0"},
		{name: "an Integer written 7e0", from: `"n":7`, to: `"n":7e0`, code: instance.E_TYPE_MISMATCH, message: "expected integer, got float 7.0"},
		{name: "an Integer written 7.5", from: `"n":7`, to: `"n":7.5`, code: instance.E_TYPE_MISMATCH, message: "expected integer, got float 7.5"},
		{name: "an Integer written just below int64 with a point", from: `"n":7`, to: `"n":-9223372036854775809.0`, code: instance.E_TYPE_MISMATCH, message: "expected integer, got float -9223372036854776000.0"},
		{name: "a number at a String", from: `"s":"x"`, to: `"s":5`, code: instance.E_TYPE_MISMATCH, message: "expected string"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			data := clean
			if c.from != "" {
				require.Contains(t, string(data), c.from)
				data = editOnce(t, clean, c.from, c.to)
			}
			_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (graph.Snapshot, error) {
				return snapshot.Unmarshal(ctx, data, s,
					snapshot.WithIntegrityCheck(false), snapshot.WithRevalidation(diagnostic.Error), snapshot.WithWarnings(warn))
			})
			var got []string
			for issue := range res.Issues() {
				got = append(got, issue.Code().String()+": "+issue.Message())
			}
			if c.message == "" {
				require.Empty(t, got)
				return
			}
			require.Len(t, got, 1, "%s", c.code)
			require.True(t, strings.HasPrefix(got[0], c.code.String()+": "), "issues = %v; want one %s holding %q", got, c.code, c.message)
			require.Contains(t, got[0], c.message, "%s", c.code)
		})
	}
}

func TestLoad_RevalidationJudgesAnEdgePropertyNumberByItsText(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s, err := schema.LoadString(ctx, `schema "edgenum"

type U {
	id String primary
}

type T {
	id String primary
	--> LINKS (_:many) U { n Integer }
}
`, "edgenum.yammm")
	require.NoError(t, err)
	v := instance.NewValidator(s)
	u, validateErr := v.ValidateOne(ctx, "U", instance.RawInstance{Properties: map[string]any{"id": "u1"}})
	require.NoError(t, validateErr)
	ti, validateErr2 := v.ValidateOne(ctx, "T", instance.RawInstance{Properties: map[string]any{
		"id": "t1",
		"links": []any{
			map[string]any{"_target_id": "u1", "n": int64(7)},
			map[string]any{"_target_id": "u9", "n": int64(8)},
		},
	}})
	require.NoError(t, validateErr2)
	g := graph.New(s)
	for _, vi := range []instance.ValidInstance{u, ti} {
		require.NoError(t, g.Add(ctx, vi))
	}
	clean := mustMarshal(t, g.Snapshot())
	for _, c := range []struct {
		name, from, to string
		code           diagnostic.Code
		message        string
	}{
		{name: "untouched"},
		{name: "an edge property below int64", from: `"n":7`, to: `"n":-9223372036854775809`, code: instance.E_TYPE_MISMATCH, message: "an integer outside the int64 range: -9223372036854775809"},
		{name: "an edge property above int64", from: `"n":7`, to: `"n":9223372036854775808`, code: instance.E_TYPE_MISMATCH, message: "an integer outside the int64 range: 9223372036854775808"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			data := clean
			if c.from != "" {
				require.Contains(t, string(data), c.from)
				data = editOnce(t, clean, c.from, c.to)
			}
			_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (graph.Snapshot, error) {
				return snapshot.Unmarshal(ctx, data, s,
					snapshot.WithIntegrityCheck(false), snapshot.WithRevalidation(diagnostic.Error), snapshot.WithWarnings(warn))
			})
			var got []string
			for issue := range res.Issues() {
				got = append(got, issue.Code().String()+": "+issue.Message())
			}
			if c.message == "" {
				require.Empty(t, got)
				return
			}
			require.Len(t, got, 1, "%s", c.code)
			require.True(t, strings.HasPrefix(got[0], c.code.String()+": "), "issues = %v; want one %s holding %q", got, c.code, c.message)
			require.Contains(t, got[0], c.message, "%s", c.code)
		})
	}
}

const judgedOnceSchema = `schema "judged_once"

type N {
	id String[1, 4] primary
}

type T {
	id String primary
	size Integer
	--> TO_N (_) N
	! "size small" size < 10
}
`

func TestRevalidation_ATargetKeyIsJudgedOnceAtItsRoot(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadString(t.Context(), judgedOnceSchema, "judged_once.yammm")
	require.NoError(t, err)
	g := graph.New(s)
	for _, in := range []struct {
		typ   string
		props map[string]any
	}{
		{"N", map[string]any{"id": "n1"}},
		{"T", map[string]any{"id": "t1", "size": int64(1), "to_n": map[string]any{"_target_id": "n1"}}},
		{"T", map[string]any{"id": "t2", "size": int64(2), "to_n": map[string]any{"_target_id": "n1"}}},
	} {
		require.NoError(t, g.Add(t.Context(), schematest.Valid(t, s, in.typ, in.props)), in.typ)
	}
	data := mustMarshal(t, g.Snapshot())
	// N's key leaves its bounds at every place the document states it, and t2 breaks its invariant.
	require.Equal(t, 4, bytes.Count(data, []byte(`"n1"`)), "%s", data)
	require.Equal(t, 1, bytes.Count(data, []byte(`"size":2`)), "%s", data)
	data = bytes.ReplaceAll(data, []byte(`"n1"`), []byte(`"toolong"`))
	data = rehashDocument(t, editOnce(t, data, `"size":2`, `"size":20`))

	want := map[diagnostic.Code]int{instance.E_CONSTRAINT_FAIL: 1, instance.E_INVARIANT_FAIL: 1}
	_, lres := loadIssues(t, data, s, snapshot.WithRevalidation(diagnostic.Error))
	assert.Equal(t, want, errorCodes(lres), "%s", lres)
	assert.Equal(t, want, errorCodes(verifyIssues(t, data, s, snapshot.WithRevalidation(diagnostic.Error))))
}

const respelledSourceSchema = `schema "respelled_source"

type U {
	id String primary
}

type S {
	id UUID primary
	n Integer
	--> TO_U (_:many) U
	! "n small" n < 10
}
`

func TestRevalidation_ARecordsRespelledSourceLeavesTheRootJudged(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadString(t.Context(), respelledSourceSchema, "respelled_source.yammm")
	require.NoError(t, err)
	const id = "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11"
	g := graph.New(s)
	in := schematest.Valid(t, s, "S", map[string]any{"id": id, "n": int64(1), "to_u": []any{map[string]any{"_target_id": "u9"}}})
	require.NoError(t, g.Add(t.Context(), in))
	data := mustMarshal(t, g.Snapshot())
	source, n := `"source_key":["`+id+`"]`, `"n":1`
	require.Equal(t, 1, bytes.Count(data, []byte(source)), "%s", data)
	require.Equal(t, 1, bytes.Count(data, []byte(n)), "%s", data)
	data = editOnce(t, data, source, `"source_key":["`+strings.ToUpper(id)+`"]`)
	data = rehashDocument(t, editOnce(t, data, n, `"n":20`))

	want := map[diagnostic.Code]int{snapshot.E_SNAPSHOT_MALFORMED: 1, instance.E_INVARIANT_FAIL: 1}
	revalidate := snapshot.WithRevalidation(diagnostic.Error)
	_, lres := loadIssues(t, data, s, revalidate)
	assert.Equal(t, want, errorCodes(lres))
	assert.Equal(t, want, errorCodes(verifyIssues(t, data, s, revalidate)))
}

// The reader does not refuse such a key as respelled, since its kind stores no text for it.
func TestLoad_ATimestampAtAnOffsetHourOfTwentyFourIsReported(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadString(t.Context(), "schema \"offsets\"\n\ntype Sensor {\n\tobserved_at Timestamp primary\n\tseen Timestamp\n}\n", "offsets.yammm")
	require.NoError(t, err)
	const (
		key      = "2020-01-02T03:04:05+23:59"
		property = "2021-01-02T03:04:05+23:59"
	)
	g := graph.New(s)
	require.NoError(t, g.Add(t.Context(), schematest.Valid(t, s, "Sensor", map[string]any{"observed_at": key, "seen": property})))
	data := mustMarshal(t, g.Snapshot())
	revalidate := snapshot.WithRevalidation(diagnostic.Error)
	_, res := loadIssues(t, data, s, revalidate)
	require.False(t, res.HasCode(instance.E_CONSTRAINT_FAIL), "control: revalidation reports the widest offset: %s", res)
	for position, stamp := range map[string]string{"a key": key, "a property": property} {
		require.Contains(t, string(data), stamp)
		wide := stamp[:len(stamp)-len("+23:59")] + "+24:00"
		doc := rehashDocument(t, bytes.ReplaceAll(data, []byte(stamp), []byte(wide)))
		_, res := loadIssues(t, doc, s, revalidate)
		assert.True(t, res.HasCode(instance.E_CONSTRAINT_FAIL), "Load of %s at %s: %s; want E_CONSTRAINT_FAIL", wide, position, res)
		res = verifyIssues(t, doc, s, revalidate)
		assert.True(t, res.HasCode(instance.E_CONSTRAINT_FAIL), "Verify of %s at %s: %s; want E_CONSTRAINT_FAIL", wide, position, res)
	}
}

// The entry's Beacon would add a missing label and an unknown power.
func TestLoad_RevalidatesARootTheEntrySchemaCannotNameAsItsOwnType(t *testing.T) {
	t.Parallel()
	s, _, _, deepBeacon := unnameableFixture(t)
	doc := snappartstest.Document(t, s, snapparts.Parts{Instances: []snapparts.Instance{{
		TypeID:     deepBeacon,
		PrimaryKey: immutable.WrapKey([]any{"d1"}),
		Properties: immutable.WrapProperties(map[string]any{"id": "d1", "power": "high"}),
	}}})
	_, res := loadIssues(t, doc, s, snapshot.WithRevalidation(diagnostic.Warning))
	assert.Equal(t, 1, res.Len(), "%s", res)
	assert.True(t, res.HasCode(instance.E_TYPE_MISMATCH), "Load = %s, want one %s at Warning", res, instance.E_TYPE_MISMATCH)
	assert.NoError(t, diagnostictest.Err(res))
}

func TestLoad_RevalidatesADirectlyImportedRootUnderItsTag(t *testing.T) {
	t.Parallel()
	s, _, _, _ := unnameableFixture(t)
	basin := mustTypeIDIn(t, s, "base", "Basin")
	doc := func(area any) []byte {
		return snappartstest.Document(t, s, snapparts.Parts{Instances: []snapparts.Instance{{
			TypeID:     basin,
			PrimaryKey: immutable.WrapKey([]any{"b1"}),
			Properties: immutable.WrapProperties(map[string]any{"id": "b1", "area": area}),
		}}})
	}
	_, res := loadIssues(t, doc(float64(2)), s, snapshot.WithRevalidation(diagnostic.Error))
	require.Zero(t, res.Len(), "clean Load = %s", res)
	_, res = loadIssues(t, doc("wide"), s, snapshot.WithRevalidation(diagnostic.Warning))
	require.Equal(t, 1, res.Len(), "%s", res)
	require.True(t, res.HasCode(instance.E_TYPE_MISMATCH), "Load = %s, want one %s", res, instance.E_TYPE_MISMATCH)
	for issue := range res.Issues() {
		for _, d := range issue.Details() {
			if d.Key == diagnostic.DetailKeyType {
				assert.Equal(t, "base.Basin", d.Value)
			}
		}
	}
}

func TestLoad_RevalidationHoldsTheIssueLimitAtATypeTheEntrySchemaCannotName(t *testing.T) {
	t.Parallel()
	const width = 130
	var props strings.Builder
	values := map[string]any{"id": "w1"}
	for i := range width {
		fmt.Fprintf(&props, "\tp%d Float\n", i)
		values[fmt.Sprintf("p%d", i)] = "bad"
	}
	s, err := schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{
		"entry.yammm": []byte("schema \"entry\"\n\nimport \"base.yammm\" as base\n"),
		"base.yammm":  []byte("schema \"base\"\n\nimport \"deep.yammm\" as deep\n"),
		"deep.yammm":  []byte("schema \"deep\"\n\ntype Wide {\n\tid String primary\n" + props.String() + "}\n"),
	}, "entry.yammm", schema.WithSourcesOnly(true), schema.WithModuleRoot("."))
	require.NoError(t, err)
	var wide schema.TypeID
	for member := range s.Closure() {
		if typ, ok := member.Type("Wide"); ok {
			wide = typ.ID()
		}
	}
	_, addressable := schema.AddressableTag(s, wide)
	require.False(t, wide.IsZero(), "fixture is vacuous: the entry schema can name Wide, or it did not resolve")
	require.False(t, addressable, "fixture is vacuous: the entry schema can name Wide, or it did not resolve")
	doc := snappartstest.Document(t, s, snapparts.Parts{Instances: []snapparts.Instance{{
		TypeID:     wide,
		PrimaryKey: immutable.WrapKey([]any{"w1"}),
		Properties: immutable.WrapProperties(values),
	}}})
	for limit, want := range map[int][2]int{0: {width, 0}, 120: {120, width - 120}} {
		_, err := snapshot.Unmarshal(t.Context(), doc, s, snapshot.WithRevalidation(diagnostic.Error), snapshot.WithIssueLimit(limit))
		res := diagnostictest.Failures(t, err)
		assert.Equal(t, want[0], res.Len(), "limit %d", limit)
		assert.Equal(t, want[1], res.DroppedCount(), "limit %d", limit)
	}
}
