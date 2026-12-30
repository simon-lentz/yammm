package graph_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/graph/snapshot"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/schematest"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/schema"
)

const (
	vendor1 = "9b2e1c70-6f0a-4f11-8a2d-0d6b4c1f7e01"
	vendor2 = "9b2e1c70-6f0a-4f11-8a2d-0d6b4c1f7e02"
	vendor3 = "9b2e1c70-6f0a-4f11-8a2d-0d6b4c1f7e03"
	vendor4 = "9b2e1c70-6f0a-4f11-8a2d-0d6b4c1f7e04"
)

// account is the Account at id with every property and composition set, beside fields.
func account(t *testing.T, s schema.Schema, id string, fields object) instance.ValidInstance {
	t.Helper()
	props := object{
		"id": id, "opened": "2026-01-02", "seen": "2026-01-02T03:04:05Z", "rate": 1.5,
		"count": 7, "tags": []any{"x", "y"}, "on": true, "vec": []any{1.0, 2.0}, "tier": "gold",
		"lines": []any{
			object{"seq": "l1", "at": "2026-03-04T05:06:07Z", "n": 1},
			object{"seq": "l2", "at": "2026-03-05T05:06:07Z", "n": 2},
		},
		"note": []any{object{}},
	}
	maps.Copy(props, fields)
	return schematest.Valid(t, s, "Account", props)
}

// listing is the Account at id as another source lists it, with no composed children, which a merge refuses.
func listing(t *testing.T, s schema.Schema, id string, fields object) instance.ValidInstance {
	t.Helper()
	props := object{"id": id}
	maps.Copy(props, fields)
	return schematest.Valid(t, s, "Account", props)
}

// vendors names each id as a VENDORS target, with edge properties.
func vendors(ids ...string) object {
	var targets []any
	for _, id := range ids {
		targets = append(targets, object{"_target_id": id, "since": "2026-02-03", "weight": 0.25})
	}
	return object{"vendors": targets}
}

// grownGraph holds three Vendors, a Site and the Account a1 with first's associations, and merges each
// listing in more into a1. It holds no vendor4.
func grownGraph(t *testing.T, first object, more ...object) (schema.Schema, *graph.Graph) {
	t.Helper()
	s := loadSchema(t, "accounts")
	g := graph.New(s)
	addValid(t, g, s, "Vendor", object{"id": vendor1}, object{"id": vendor2}, object{"id": vendor3})
	addValid(t, g, s, "Site", object{"code": "s", "day": "2026-01-01"})
	mustAdd(t, g, account(t, s, "a1", first))
	for _, fields := range more {
		mustMerge(t, g, listing(t, s, "a1", fields))
	}
	return s, g
}

// revalidated returns what the snapshot reader draws when it judges the document g writes.
func revalidated(t *testing.T, g *graph.Graph) error {
	t.Helper()
	snap := g.Snapshot()
	data, err := snapshot.Marshal(t.Context(), snap)
	require.NoError(t, err)
	_, err = snapshot.Unmarshal(t.Context(), data, snap.Schema(), snapshot.WithRevalidation(diagnostic.Error), snapshot.WithIssueLimit(diagnostic.NoLimit))
	return err
}

// failedInvariants returns the invariant each issue in err names, and every issue must be E_INVARIANT_FAIL.
func failedInvariants(t *testing.T, err error) []string {
	t.Helper()
	names := []string{}
	for _, is := range sortedIssues(t, err) {
		require.Equal(t, instance.E_INVARIANT_FAIL, is.Code(), "%v", err)
		names = append(names, detailsOf(t, is)[diagnostic.DetailKeyInvariant])
	}
	slices.Sort(names)
	return names
}

// assertVerdict checks that Check, called twice, and the reader's revalidation each fail exactly want.
func assertVerdict(t *testing.T, g *graph.Graph, what string, want ...string) {
	t.Helper()
	want = append([]string{}, want...)
	assert.Equal(t, want, failedInvariants(t, g.Check(t.Context())), "%s: Check", what)
	assert.Equal(t, want, failedInvariants(t, g.Check(t.Context())), "%s: a second Check", what)
	assert.Equal(t, want, failedInvariants(t, revalidated(t, g)), "%s: the reader", what)
}

// few_vendors is inherited, and one_holder is the type's own.
func TestCheck_JudgesARootAMergeGrew(t *testing.T) {
	t.Parallel()
	site := func(code, day string) object { return object{"_target_code": code, "_target_day": day} }
	lawful := vendors(vendor1)
	lawful["owner"], lawful["sites"] = to(vendor1), []any{site("s", "2026-01-01")}
	more := vendors(vendor2, vendor4)
	more["sites"] = []any{site("t", "2026-01-02")}
	for name, tt := range map[string]struct {
		first, more object
		want        []string
	}{
		"past an upper bound":           {vendors(vendor1, vendor2), vendors(vendor3, vendor4), []string{"few_vendors"}},
		"two (one) associations filled": {object{"owner": to(vendor1)}, object{"coowner": to(vendor2)}, []string{"one_holder"}},
		"within its bounds":             {lawful, more, nil},
		"at its bound":                  {vendors(vendor1, vendor2), vendors(vendor3), nil},
		"a listing that adds nothing":   {vendors(vendor1, vendor2, vendor3), vendors(vendor1), nil},
	} {
		_, g := grownGraph(t, tt.first, tt.more)
		assertVerdict(t, g, name, tt.want...)
	}
}

// The two differ in the words that lead the message and in how each renders the type.
func TestCheck_ReportsAGrownRootAsARevalidationDoes(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "accounts")
	g := graph.New(s)
	first := vendors(vendor1, vendor2)
	first["id"] = "a1"
	mustAdd(t, g, validAt(t, s, "Account", rowAt(3), first))
	mustMerge(t, g, listing(t, s, "a1", vendors(vendor3, vendor4)))
	checked := onlyIssue(t, g.Check(t.Context()), instance.E_INVARIANT_FAIL)
	read := onlyIssue(t, revalidated(t, g), instance.E_INVARIANT_FAIL)
	assert.Equal(t, `merged root Account[["a1"]]: few_vendors`, checked.Message())
	assert.Equal(t, `revalidation of accounts#Account[["a1"]]: few_vendors`, read.Message())
	assert.Equal(t, read.Details(), checked.Details())
	assert.Equal(t, "Account", detailsOf(t, checked)[diagnostic.DetailKeyType])
	assert.Equal(t, `["a1"]`, detailsOf(t, checked)[diagnostic.DetailKeyPK])
	assertPlacedAt(t, checked, rowAt(3))
}

// The entry schema declares another Beacon.
func TestCheck_JudgesARootTheEntrySchemaCannotName(t *testing.T) {
	t.Parallel()
	entry, _, deep := loadClosure(t)
	g := graph.New(entry)
	addValid(t, g, deep, "Peer", object{"id": "p1"}, object{"id": "p2"})
	addValid(t, g, deep, "Beacon", object{"id": "b1", "mate": to("p1"), "peers": toAll("p1")})
	mustMerge(t, g, schematest.Valid(t, deep, "Beacon", object{"id": "b1", "peers": toAll("p2")}))
	checked := onlyIssue(t, g.Check(t.Context()), instance.E_INVARIANT_FAIL)
	assert.Equal(t, `merged root deep#Beacon[["b1"]]: one_peer`, checked.Message())
	assert.Equal(t, "deep#Beacon", detailsOf(t, checked)[diagnostic.DetailKeyType])
	assert.Equal(t, onlyIssue(t, revalidated(t, g), instance.E_INVARIANT_FAIL).Details(), checked.Details())
}

// The reader's revalidation is what judges a document's roots, so a seeded graph judges a root only when a
// merge grows it there.
func TestCheck_LeavesASeededRootToTheSeedsClaim(t *testing.T) {
	t.Parallel()
	s, grown := grownGraph(t, vendors(vendor1, vendor2), vendors(vendor3, vendor4))
	data, err := snapshot.Marshal(t.Context(), grown.Snapshot())
	require.NoError(t, err)
	read, err := snapshot.Unmarshal(t.Context(), data, s)
	require.NoError(t, err)
	for name, seed := range map[string]graph.Snapshot{"in memory": grown.Snapshot(), "from a document": read} {
		g := graph.NewFromSnapshot(seed)
		require.NoError(t, g.Check(t.Context()), name)
		mustMerge(t, g, listing(t, s, "a1", vendors(vendor1)))
		require.NoError(t, g.Check(t.Context()), "%s, after a merge that adds nothing", name)
		assert.Equal(t, []string{"few_vendors"}, failedInvariants(t, revalidated(t, g)), name)
	}
}

// A document can write a child's properties as null.
func TestCheck_JudgesARootGrownOnASeededGraph(t *testing.T) {
	t.Parallel()
	s, full := grownGraph(t, vendors(vendor1, vendor2, vendor3))
	for name, g := range map[string]*graph.Graph{
		"in memory":       graph.NewFromSnapshot(full.Snapshot()),
		"from a document": seededFrom(t, full, `"properties":{}`, `"properties":null`),
	} {
		require.NoError(t, g.Check(t.Context()), name)
		mustMerge(t, g, listing(t, s, "a1", vendors(vendor4)))
		assertVerdict(t, g, name, "few_vendors")
	}
}

// A many association written empty reads as the empty list, and targets read in key order whether or not each
// is held.
func TestCheck_JudgesTheRecordsARootHolds(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadString(t.Context(), `schema "records"

type Vendor {
	id String primary
}

type Account {
	id String primary
	--> VENDORS (many) Vendor
	--> SITES (many) Vendor
	! "listed" VENDORS != nil
	! "few_sites" SITES -> Len <= 2
	! "v1_first" VENDORS -> Len < 2 || VENDORS[0] == "v1"
	! "v2_first" VENDORS -> Len < 2 || VENDORS[0] == "v2" || SITES -> Len == 0
}
`, "records.yammm")
	require.NoError(t, err)
	listed := func(vendors, sites []any) instance.ValidInstance {
		return schematest.Valid(t, s, "Account", object{"id": "a1", "vendors": vendors, "sites": sites})
	}
	empty := graph.New(s)
	mustAdd(t, empty, listed([]any{}, toAll("s1")))
	mustMerge(t, empty, listed([]any{}, toAll("s2")))
	assertVerdict(t, empty, "a listing written empty")

	ordered := graph.New(s)
	addValid(t, ordered, s, "Vendor", object{"id": "v2"})
	mustAdd(t, ordered, listed(toAll("v2"), toAll("s1")))
	mustMerge(t, ordered, listed(toAll("v1"), nil))
	assertVerdict(t, ordered, "v1 missing", "v2_first")
	addValid(t, ordered, s, "Vendor", object{"id": "v1"})
	assertVerdict(t, ordered, "v1 held", "v2_first")
}

func TestCheck_ReadsAGrownRootsComposedChildren(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadString(t.Context(), `schema "composing"

type Vendor {
	id String primary
}

type Account {
	id String primary
	--> VENDORS (many) Vendor
	*-> LINES (many) Line
	*-> NOTE (_:one) Note
	! "lined_if_shared" VENDORS -> Len <= 1 || LINES -> Len >= 1
	! "no_note_or_one_vendor" NOTE == nil || VENDORS -> Len <= 1
}

part type Line {
	seq String primary
	*-> SUBS (many) Sub
	! "has_sub" SUBS -> Len >= 1
}

part type Sub {
	k String primary
}

part type Note {
	text String primary
}
`, "composing.yammm")
	require.NoError(t, err)
	lines := []any{object{"seq": "l1", "subs": []any{object{"k": "s1"}}}}
	for name, tt := range map[string]struct {
		props object
		want  []string
	}{
		"a line with a sub, and no note": {object{"id": "a1", "vendors": toAll("v1"), "lines": lines}, nil},
		"a note":                         {object{"id": "a1", "vendors": toAll("v1"), "lines": lines, "note": []any{object{"text": "n"}}}, []string{"no_note_or_one_vendor"}},
		"no line":                        {object{"id": "a1", "vendors": toAll("v1")}, []string{"lined_if_shared"}},
	} {
		g := graph.New(s)
		addValid(t, g, s, "Account", tt.props)
		mustMerge(t, g, schematest.Valid(t, s, "Account", object{"id": "a1", "vendors": toAll("v2")}))
		assertVerdict(t, g, name, tt.want...)
	}
}

func TestCheck_StoresEveryFailureOfAGrownRoot(t *testing.T) {
	t.Parallel()
	const n = 101
	var text strings.Builder
	text.WriteString("schema \"bounds\"\n\ntype T {\n\tid String primary\n\t--> TS (many) T\n")
	want := make([]string, n)
	for i := range n {
		want[i] = fmt.Sprintf("bound_%03d", i)
		fmt.Fprintf(&text, "\t! %q TS -> Len <= 1\n", want[i])
	}
	text.WriteString("}\n")
	s, err := schema.LoadString(t.Context(), text.String(), "bounds.yammm")
	require.NoError(t, err)
	g := graph.New(s)
	addValid(t, g, s, "T", object{"id": "t", "ts": toAll("a")})
	mustMerge(t, g, schematest.Valid(t, s, "T", object{"id": "t", "ts": toAll("b")}))
	assertVerdict(t, g, "more failures than a validator keeps by default", want...)
}

// seededFrom seeds a graph from the document g writes with each old replaced by new, so the seed holds what
// no validator judged.
func seededFrom(t *testing.T, g *graph.Graph, old, new string) *graph.Graph {
	t.Helper()
	snap := g.Snapshot()
	data, err := snapshot.Marshal(t.Context(), snap)
	require.NoError(t, err)
	edited := bytes.ReplaceAll(data, []byte(old), []byte(new))
	require.NotEqual(t, data, edited)
	seed, err := snapshot.Unmarshal(t.Context(), edited, snap.Schema(), snapshot.WithIntegrityCheck(false))
	require.NoError(t, err)
	return graph.NewFromSnapshot(seed)
}

func TestCheck_JudgesNoRootOfATypeWithoutAnInvariant(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadString(t.Context(), "schema \"plain\"\n\ntype Plain {\n\tid String primary\n\ts String[1, 5]\n\t--> PEERS (many) Plain\n}\n", "plain.yammm")
	require.NoError(t, err)
	g := graph.New(s)
	addValid(t, g, s, "Plain", object{"id": "p", "s": "abc"})
	seeded := seededFrom(t, g, `"abc"`, `"abcdefghij"`)
	mustMerge(t, seeded, schematest.Valid(t, s, "Plain", object{"id": "p", "peers": toAll("p")}))
	require.ErrorIs(t, revalidated(t, seeded), instance.E_CONSTRAINT_FAIL)
	require.NoError(t, seeded.Check(t.Context()))
}

// A seed can hold a target key no validator judged. A root stands at a held target's key, so that key is taken
// as judged there.
func TestCheck_JudgesTheKeyOfAMissingTargetAlone(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "accounts")
	missing := graph.New(s)
	mustAdd(t, missing, listing(t, s, "a1", vendors(vendor1)))
	seeded := seededFrom(t, missing, vendor1, "not-a-uuid")
	mustMerge(t, seeded, listing(t, s, "a1", vendors(vendor2)))
	for _, err := range []error{seeded.Check(t.Context()), revalidated(t, seeded)} {
		is := onlyIssue(t, err, instance.E_CONSTRAINT_FAIL)
		assert.True(t, strings.HasSuffix(is.Message(), `Account[["a1"]]: FK field "_target_id": invalid UUID: "not-a-uuid"`), is.Message())
		assert.Equal(t, map[string]string{diagnostic.DetailKeyRelation: "VENDORS", diagnostic.DetailKeyField: "_target_id"}, detailsOf(t, is))
	}

	held := graph.New(s)
	addValid(t, held, s, "Vendor", object{"id": vendor1})
	mustAdd(t, held, listing(t, s, "a1", vendors(vendor1)))
	seeded = seededFrom(t, held, vendor1, "not-a-uuid")
	mustMerge(t, seeded, listing(t, s, "a1", vendors(vendor2)))
	require.NoError(t, seeded.Check(t.Context()))
	assert.Equal(t, "Vendor", detailsOf(t, onlyIssue(t, revalidated(t, seeded), instance.E_CONSTRAINT_FAIL))[diagnostic.DetailKeyType])
}

// failingRoots holds the Accounts a, m and z, each grown past few_vendors, and a Ticket with no Vendor.
func failingRoots(t *testing.T) *graph.Graph {
	t.Helper()
	s := loadSchema(t, "accounts")
	g := graph.New(s)
	addValid(t, g, s, "Ticket", object{"id": "t"})
	for _, id := range []string{"z", "a", "m"} {
		mustAdd(t, g, account(t, s, id, vendors(vendor1, vendor2)))
		mustMerge(t, g, listing(t, s, id, vendors(vendor3, vendor4)))
	}
	return g
}

// Check judges the grown roots in (type, key) order and then reads its records. A cancellation ends it with
// the verdicts drawn so far.
func TestCheck_ACancelledJudgementKeepsTheVerdictsBeforeIt(t *testing.T) {
	t.Parallel()
	g := failingRoots(t)
	verdicts := []string{
		`merged root Account[["a"]]: few_vendors`, `merged root Account[["m"]]: few_vendors`, `merged root Account[["z"]]: few_vendors`,
	}
	messages := func(err error) []string {
		var out []string
		for _, is := range sortedIssues(t, err) {
			out = append(out, is.Message())
		}
		return out
	}
	require.Equal(t, append(slices.Clone(verdicts), `required association "FOR" of Ticket[["t"]] is unresolved: association field is absent`), messages(g.Check(t.Context())))
	checks := yammmtest.CountChecks(t.Context(), func(ctx context.Context) { _ = g.Check(ctx) })
	kept := map[int]bool{}
	for at := int64(1); at <= checks; at++ {
		got := messages(g.Check(yammmtest.NewCheckContext(t.Context(), at)))
		n := len(got) - 1
		require.GreaterOrEqual(t, n, 0)
		assert.Equal(t, append([]string{"graph.Check cancelled: context canceled"}, verdicts[:n]...), got, "cancelled at check %d", at)
		kept[n] = true
	}
	assert.Equal(t, map[int]bool{0: true, 1: true, 2: true}, kept)
	yammmtest.AssertCancelledCallsUnwrap(t, g.Check)
}

// panicsOnce panics at its at-th Err call and answers each later one with after.
type panicsOnce struct {
	context.Context //nolint:containedctx // a decorator holds the context it wraps
	asked, at       int
	after           error
}

func (c *panicsOnce) Err() error {
	c.asked++
	switch {
	case c.asked == c.at:
		panic("a context defect")
	case c.asked > c.at:
		return c.after
	}
	return nil
}

// The validator recovers the defect, and a cancellation after it does not hide it.
func TestCheck_KeepsARecoveredDefectFatal(t *testing.T) {
	t.Parallel()
	_, g := grownGraph(t, vendors(vendor1), vendors(vendor2))
	check := func(at int, after error) (err error) {
		defer func() { _ = recover() }()
		return g.Check(&panicsOnce{Context: t.Context(), at: at, after: after})
	}
	const defect = `merged root Account[["a1"]]: invariant evaluation panic: a context defect`
	for after, want := range map[error][]string{
		nil:              {defect},
		context.Canceled: {"graph.Check cancelled: context canceled", defect},
	} {
		recovered := 0
		for at := 1; at < 60; at++ {
			err := check(at, after)
			if !errors.Is(err, diagnostic.E_INTERNAL) {
				continue
			}
			recovered++
			var got []string
			for _, is := range sortedIssues(t, err) {
				assert.Equal(t, diagnostic.Fatal, is.Severity())
				got = append(got, is.Message())
			}
			assert.Equal(t, want, got)
		}
		assert.NotZero(t, recovered, "no context panic reached the validator's recovery, then %v", after)
	}
}
