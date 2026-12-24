package diagnosticbuild_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/instance/path"
	"github.com/simon-lentz/yammm/internal/diagnosticbuild"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
)

var (
	span = location.Span{
		Source: yammmtest.Must(location.NewSourceID("people.json")),
		Start:  location.Position{Line: 3, Column: 5, Offset: 40},
		End:    location.Position{Line: 3, Column: 5, Offset: 40},
	}
	placed = instance.NewProvenance("people.json", path.Root.Key("people").Index(0), span)
	named  = instance.NewProvenance("people.json", "", location.Span{})
)

func TestPlace_PutsAnIssueAtItsProvenance(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name         string
		p            instance.Provenance
		source, path string
		span         location.Span
	}{
		{"a full provenance", placed, "people.json", "$.people[0]", span},
		{"a source name alone", named, "people.json", "$", location.Span{}},
		{"none", instance.Provenance{}, "", "$", location.Span{}},
	} {
		is := diagnosticbuild.Place(diagnostic.NewIssue(diagnostic.Error, diagnostic.E_INTERNAL, "m"), c.p).Build()
		assert.Equal(t, c.source, is.SourceName(), c.name)
		assert.Equal(t, c.path, is.Path(), c.name)
		assert.Equal(t, c.span, is.Span(), c.name)
	}
	inside := diagnosticbuild.PlaceAt(diagnostic.NewIssue(diagnostic.Error, diagnostic.E_INTERNAL, "m"), placed, path.Root.Key("x")).Build()
	assert.Equal(t, "people.json", inside.SourceName())
	assert.Equal(t, "$.x", inside.Path())
	assert.Equal(t, span, inside.Span())
}

func TestRelated_NamesTheProvenancesPlace(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		p    instance.Provenance
		want diagnostic.RelatedInfo
	}{
		{placed, diagnostic.RelatedInfo{Span: span, SourceName: "people.json", Path: "$.people[0]", Message: "here"}},
		{instance.NewProvenance("", "", span), diagnostic.RelatedInfo{Span: span, Path: "$", Message: "here"}},
		{named, diagnostic.RelatedInfo{SourceName: "people.json", Path: "$", Message: "here"}},
		{instance.NewProvenance("", path.Root.Key("a"), location.Span{}), diagnostic.RelatedInfo{Path: "$.a", Message: "here"}},
	} {
		got, ok := diagnosticbuild.Related(c.p, "here")
		assert.True(t, ok, "%+v", c.want)
		assert.Equal(t, c.want, got)
	}
	for name, p := range map[string]instance.Provenance{
		"a zero provenance":       {},
		"one that states nothing": instance.NewProvenance("", "", location.Span{}),
		"one at an unnamed root":  instance.NewProvenance("", path.Root, location.Span{}),
	} {
		got, ok := diagnosticbuild.Related(p, "here")
		assert.False(t, ok, name)
		assert.Zero(t, got, name)
	}
}

// The message cuts a long key that the detail keeps whole.
func TestDuplicateRoot_StandsAtTheInstanceAndNamesTheHolder(t *testing.T) {
	t.Parallel()
	key := `["` + strings.Repeat("k", 500) + `"]`
	is := diagnosticbuild.DuplicateRoot("Person", key, placed, named)
	assert.Equal(t, diagnosticbuild.E_DUPLICATE_PK, is.Code())
	assert.Equal(t, diagnostic.Error, is.Severity())
	assert.Equal(t, "$.people[0]", is.Path())
	assert.Equal(t, span, is.Span())
	assert.Equal(t, fmt.Sprintf("duplicate primary key %s for type %q", diagnostic.CutValue(key), "Person"), is.Message())
	assert.Equal(t, []diagnostic.Detail{{Key: "type", Value: "Person"}, {Key: "pk", Value: key}}, is.Details())
	assert.Equal(t, []diagnostic.RelatedInfo{{SourceName: "people.json", Path: "$", Message: "first declared here"}}, is.Related())
	assert.Empty(t, diagnosticbuild.DuplicateRoot("Person", `["a"]`, placed, instance.Provenance{}).Related(), "a holder of no provenance")
}

func TestCancelled_UnwrapsToItsCause(t *testing.T) {
	t.Parallel()
	failureOf := func(is diagnostic.Issue) error {
		c := diagnostic.NewCollector(diagnostic.NoLimit)
		c.Collect(is)
		return c.Err()
	}
	for _, cause := range []error{context.Canceled, context.DeadlineExceeded, fmt.Errorf("read: %w", context.Canceled)} {
		is := diagnosticbuild.Cancelled(cause, "call cancelled").Build()
		assert.Equal(t, diagnostic.E_CONTEXT_CANCELLED, is.Code())
		assert.Equal(t, diagnostic.Fatal, is.Severity())
		assert.Equal(t, "call cancelled", is.Message())
		for name, kept := range map[string]diagnostic.Issue{
			"Cancelled": is,
			"Rebuild":   diagnosticbuild.Rebuild(is, diagnostic.Error, "m").Build(),
			"OnRoot":    diagnosticbuild.OnRoot(is, diagnostic.Error, "lead", diagnosticbuild.Root{Name: "T", Judged: "T", Key: "k"}),
		} {
			require.ErrorIs(t, failureOf(kept), cause, name)
		}
	}
	uncaused := diagnosticbuild.Rebuild(diagnostic.NewIssue(diagnostic.Error, diagnostic.E_INTERNAL, "m").Build(), diagnostic.Error, "n").Build()
	require.NotErrorIs(t, failureOf(uncaused), context.Canceled, "an issue with no cause unwraps to one")
}

func TestRebuild_KeepsEverythingButSeverityAndMessage(t *testing.T) {
	t.Parallel()
	is := diagnostic.NewIssue(diagnostic.Error, instance.E_TYPE_MISMATCH, "old").
		WithSpan(span).WithPath("people.json", "$.a").WithHint("do this").
		WithRelated(diagnostic.RelatedInfo{Message: "there", Path: "$.b"}).
		WithDetail(diagnostic.DetailKeyType, "T").WithDetail(diagnostic.DetailKeyProperty, "p").Build()
	got := diagnosticbuild.Rebuild(is, diagnostic.Warning, "new").Build()
	assert.Equal(t, diagnostic.Warning, got.Severity())
	assert.Equal(t, "new", got.Message())
	assert.Equal(t, is.Code(), got.Code())
	assert.Equal(t, is.Span(), got.Span())
	assert.Equal(t, is.SourceName(), got.SourceName())
	assert.Equal(t, is.Path(), got.Path())
	assert.Equal(t, is.Hint(), got.Hint())
	assert.Equal(t, is.Related(), got.Related())
	assert.Equal(t, is.Details(), got.Details())
}

// An issue states the root's type and key only when its type detail is the one the validator judged the root
// under.
func TestOnRoot_NamesTheRootOnItsOwnIssues(t *testing.T) {
	t.Parallel()
	root := diagnosticbuild.Root{Name: "entry#deep#Beacon", Type: "deep#Beacon", Judged: "Beacon", Key: `["b1"]`}
	pk := diagnostic.Detail{Key: "pk", Value: `["b1"]`}
	for _, c := range []struct {
		name string
		typ  string
		want []diagnostic.Detail
	}{
		{"the root's own", "Beacon", []diagnostic.Detail{{Key: "type", Value: "deep#Beacon"}, pk}},
		{"a composed child's", "Line", []diagnostic.Detail{{Key: "type", Value: "Line"}}},
		{"one that names no type", "", nil},
	} {
		b := diagnostic.NewIssue(diagnostic.Fatal, instance.E_INVARIANT_FAIL, "few")
		if c.typ != "" {
			b.WithDetail(diagnostic.DetailKeyType, c.typ)
		}
		got := diagnosticbuild.OnRoot(b.Build(), diagnostic.Warning, "merged root", root)
		assert.Equal(t, c.want, got.Details(), c.name)
		assert.Equal(t, `merged root entry#deep#Beacon[["b1"]]: few`, got.Message(), c.name)
		assert.Equal(t, diagnostic.Warning, got.Severity(), c.name)
	}
	elsewhere := diagnostic.NewIssue(diagnostic.Error, diagnostic.E_INTERNAL, "m").WithDetail(diagnostic.DetailKeyTargetType, "Beacon").Build()
	assert.Equal(t, elsewhere.Details(), diagnosticbuild.OnRoot(elsewhere, diagnostic.Error, "lead", root).Details(), "the judged name under another key")
	long := strings.Repeat("k", 500)
	own := diagnostic.NewIssue(diagnostic.Error, diagnostic.E_INTERNAL, "m").WithDetail(diagnostic.DetailKeyType, "T").Build()
	assert.Contains(t, diagnosticbuild.OnRoot(own, diagnostic.Error, "lead", diagnosticbuild.Root{Name: "T", Type: "T", Judged: "T", Key: long}).Details(),
		diagnostic.Detail{Key: "pk", Value: long}, "the pk detail of a long key is whole")
	got := diagnosticbuild.OnRoot(diagnostic.NewIssue(diagnostic.Error, diagnostic.E_INTERNAL, "m").Build(), diagnostic.Error, "lead", diagnosticbuild.Root{Name: "T", Key: long})
	assert.Equal(t, "lead T["+diagnostic.CutValue(long)+"]: m", got.Message())
}
