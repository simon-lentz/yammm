package graph_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/instance/path"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/instancetest"
	"github.com/simon-lentz/yammm/internal/yammmtest/sourcetest"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/snapshot"
)

const placedSchema = `schema "placed"

type Team {
	id String primary
}

type Person {
	id String primary
	--> LEAD (_:one) Team
	--> HOME (one) Team
	--> AWAY (one) Team
	--> CLUBS (one:many) Team
	--> FANS (many) Team
	*-> NOTES (many) Note
	*-> SCRAPS (many) Scrap
	! "few_fans" FANS -> Len <= 1
}

part type Note {
	id String primary
}

part type Scrap {
	text String
}
`

func rowAt(i int) instance.Provenance {
	at := location.Position{Line: i + 1, Column: 1, Offset: i}
	return instance.NewProvenance("people.json", path.Root.Key("Person").Index(i),
		location.Span{Source: sourcetest.ID("people.json"), Start: at, End: at})
}

func placedRoot(t *testing.T, s schema.Schema, i int, props map[string]any) instance.ValidInstance {
	t.Helper()
	return instancetest.ValidRaw(t, s, "Person", instance.RawInstance{Properties: props, Provenance: rowAt(i)})
}

func to(id string) map[string]any { return map[string]any{"_target_id": id} }

// Every issue a graph call draws about an instance stands at that instance's
// provenance: its source name, its path and its span.
func TestGraph_PlacesEachIssueAtTheInstancesProvenance(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, placedSchema)
	first := placedRoot(t, s, 0, map[string]any{
		"id": "p", "lead": to("a"), "home": to("gone"), "clubs": []any{}, "fans": []any{to("a")},
		"notes": []any{map[string]any{"id": "n"}}, "scraps": []any{map[string]any{"text": "x"}},
	})
	child := func(relation string) instance.ValidInstance {
		for kid := range first.Composed(relation) {
			return kid
		}
		t.Fatalf("%s holds no child", relation)
		return instance.ValidInstance{}
	}
	g := graph.New(s)
	mustAdd(t, g, instancetest.Valid(t, s, "Team", map[string]any{"id": "a"}), first)

	duplicate := g.Add(t.Context(), placedRoot(t, s, 1, map[string]any{"id": "p"}))
	_, conflict := g.AddOrMerge(t.Context(), placedRoot(t, s, 2, map[string]any{"id": "p", "lead": to("b")}))
	mustMerge(t, g, placedRoot(t, s, 3, map[string]any{"id": "p", "fans": []any{to("b")}}))
	checked := g.Check(t.Context())

	type place struct {
		err  error
		code diag.Code
		at   instance.Provenance
	}
	for name, want := range map[string]place{
		"a child with no key":    {g.Add(t.Context(), child("SCRAPS")), diag.E_GRAPH_MISSING_PK, child("SCRAPS").Provenance()},
		"a child":                {g.Add(t.Context(), child("NOTES")), diag.E_GRAPH_INVALID_COMPOSITION, child("NOTES").Provenance()},
		"a duplicate":            {duplicate, diag.E_DUPLICATE_PK, rowAt(1)},
		"a second LEAD":          {conflict, diag.E_GRAPH_CARDINALITY, rowAt(2)},
		"unresolved required":    {checked, diag.E_UNRESOLVED_REQUIRED, rowAt(0)},
		"a merged root's breach": {checked, diag.E_INVARIANT_FAIL, rowAt(0)},
	} {
		seen := 0
		for is := range diagtest.Failures(t, want.err).Issues() {
			if is.Code() != want.code {
				continue
			}
			seen++
			if is.SourceName() != want.at.SourceName() || is.Path() != want.at.Path().String() || is.Span() != want.at.Span() || is.Path() == "" {
				t.Errorf("%s: placed at %q %q %v, want %+v", name, is.SourceName(), is.Path(), is.Span(), want.at)
			}
			if want.code == diag.E_DUPLICATE_PK || want.code == diag.E_GRAPH_CARDINALITY {
				rel := []diag.RelatedInfo{{Span: rowAt(0).Span(), SourceName: "people.json", Path: "$.Person[0]", Message: "first declared here"}}
				if !slices.Equal(is.Related(), rel) {
					t.Errorf("%s: related = %+v, want %+v", name, is.Related(), rel)
				}
			}
		}
		if seen == 0 {
			t.Errorf("%s: no %s in %v", name, want.code, want.err)
		}
	}
}

// A missing required association's message names the root and, when the record
// names a target, that target.
func TestCheck_NamesTheRootAndTheTargetOfAnUnresolvedAssociation(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, placedSchema)
	g := graph.New(s)
	mustAdd(t, g, placedRoot(t, s, 0, map[string]any{"id": "p", "home": to("gone"), "clubs": []any{}}))
	var got []string
	for is := range diagtest.Failures(t, g.Check(t.Context())).Issues() {
		got = append(got, is.Message())
	}
	slices.Sort(got)
	want := []string{
		`required association "AWAY" of Person[["p"]] is unresolved: association field is absent`,
		`required association "CLUBS" of Person[["p"]] is unresolved: association array is empty`,
		`required association "HOME" of Person[["p"]] is unresolved: target Team[["gone"]] not found`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("messages = %q, want %q", got, want)
	}
}

// Check and the snapshot reader's revalidation report one fault on one held
// root alike: the same code and details, and a message that differs in the
// words that lead it and in how each call renders the type.
func TestCheck_ReportsAMergedRootAsARevalidationDoes(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, placedSchema)
	g := graph.New(s)
	mustAdd(t, g, placedRoot(t, s, 0, map[string]any{"id": "p", "home": to("a"), "away": to("a"), "clubs": []any{to("a")}, "fans": []any{to("a")}}))
	mustMerge(t, g, placedRoot(t, s, 1, map[string]any{"id": "p", "fans": []any{to("b")}}))
	data, err := snapshot.Marshal(t.Context(), g.Snapshot())
	if err != nil {
		t.Fatal(err)
	}
	_, reread := snapshot.Unmarshal(t.Context(), data, s, snapshot.WithRevalidation(diag.Error))
	breach := func(err error) diag.Issue {
		t.Helper()
		if !errors.Is(err, diag.E_INVARIANT_FAIL) {
			t.Fatalf("%v, want an E_INVARIANT_FAIL", err)
		}
		for is := range diagtest.Failures(t, err).Issues() {
			if is.Code() == diag.E_INVARIANT_FAIL {
				return is
			}
		}
		return diag.Issue{}
	}
	checked, read := breach(g.Check(t.Context())), breach(reread)
	if !slices.Equal(checked.Details(), read.Details()) {
		t.Errorf("Check's details = %v, Unmarshal's = %v", checked.Details(), read.Details())
	}
	if got, want := checked.Message(), `merged root Person[["p"]]: few_fans`; got != want {
		t.Errorf("Check's message = %q, want %q", got, want)
	}
	if got, want := read.Message(), `revalidation of placed#Person[["p"]]: few_fans`; got != want {
		t.Errorf("Unmarshal's message = %q, want %q", got, want)
	}
}

// A holder that states no place gives a refused merge no related entry.
func TestAddOrMerge_RelatesNoHolderThatStatesNoPlace(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, placedSchema)
	g := graph.New(s)
	mustAdd(t, g, instancetest.Valid(t, s, "Person", map[string]any{"id": "p", "lead": to("a")}))
	_, err := g.AddOrMerge(t.Context(), instancetest.Valid(t, s, "Person", map[string]any{"id": "p", "lead": to("b")}))
	if !errors.Is(err, diag.E_GRAPH_CARDINALITY) {
		t.Fatalf("%v, want an E_GRAPH_CARDINALITY", err)
	}
	for is := range diagtest.Failures(t, err).Issues() {
		if len(is.Related()) != 0 {
			t.Errorf("related = %+v, want none", is.Related())
		}
	}
}

// An unresolved association's message cuts a long key, the root's or the
// target's, and its details hold both whole.
func TestCheck_CutsALongKeyInAnUnresolvedAssociation(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, placedSchema)
	long := strings.Repeat("k", 5000)
	for _, c := range []struct{ id, home string }{{long, "gone"}, {"p", long}} {
		g := graph.New(s)
		mustAdd(t, g, placedRoot(t, s, 0, map[string]any{"id": c.id, "home": to(c.home), "away": to(c.home), "clubs": []any{to(c.home)}}))
		for is := range diagtest.Failures(t, g.Check(t.Context())).Issues() {
			root, target := graph.FormatKey(c.id), graph.FormatKey(c.home)
			if !strings.Contains(is.Message(), "["+diag.CutValue(root)+"]") || !strings.Contains(is.Message(), "["+diag.CutValue(target)+"]") {
				t.Errorf("a message of %d bytes does not show both keys cut", len(is.Message()))
			}
			for _, want := range []diag.Detail{{Key: diag.DetailKeyPK, Value: root}, {Key: diag.DetailKeyTargetPK, Value: target}} {
				if !slices.Contains(is.Details(), want) {
					t.Errorf("no whole %s detail", want.Key)
				}
			}
		}
	}
}

type panicsOnce struct {
	context.Context //nolint:containedctx // a decorator holds the context it wraps
	asked, at       int
}

func (c *panicsOnce) Err() error {
	if c.asked++; c.asked == c.at {
		panic("a context defect")
	}
	return nil
}

// A defect the validator recovers on a merged root stays Fatal in Check's error.
func TestCheck_KeepsARecoveredDefectFatal(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, placedSchema)
	g := graph.New(s)
	mustAdd(t, g, placedRoot(t, s, 0, map[string]any{"id": "p", "home": to("a"), "away": to("a"), "clubs": []any{to("a")}}))
	mustMerge(t, g, placedRoot(t, s, 1, map[string]any{"id": "p", "fans": []any{to("b")}}))
	check := func(at int) (err error) {
		defer func() { _ = recover() }()
		return g.Check(&panicsOnce{Context: t.Context(), at: at})
	}
	recovered := 0
	for at := 1; at < 60; at++ {
		err := check(at)
		if !errors.Is(err, diag.E_INTERNAL) {
			continue
		}
		for is := range diagtest.Failures(t, err).Issues() {
			if is.Code() != diag.E_INTERNAL {
				continue
			}
			recovered++
			if is.Severity() != diag.Fatal || !strings.HasPrefix(is.Message(), `merged root Person[["p"]]: `) {
				t.Errorf("drew %s %q", is.Severity(), is.Message())
			}
		}
	}
	if recovered == 0 {
		t.Error("no context panic reached the validator's recovery")
	}
}
