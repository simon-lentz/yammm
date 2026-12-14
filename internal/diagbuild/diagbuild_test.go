package diagbuild_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/instance/path"
	"github.com/simon-lentz/yammm/internal/diagbuild"
	"github.com/simon-lentz/yammm/internal/yammmtest/sourcetest"
	"github.com/simon-lentz/yammm/location"
)

var (
	span = location.Span{
		Source: sourcetest.ID("people.json"),
		Start:  location.Position{Line: 3, Column: 5, Offset: 40},
		End:    location.Position{Line: 3, Column: 5, Offset: 40},
	}
	placed = instance.NewProvenance("people.json", path.Root.Key("people").Index(0), span)
	named  = instance.NewProvenance("people.json", "", location.Span{})
)

// An issue built at a provenance carries its source name, its path, $ when it
// records none, and its span.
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
		is := diagbuild.Place(diag.NewIssue(diag.Error, diag.E_INTERNAL, "m"), c.p).Build()
		if is.SourceName() != c.source || is.Path() != c.path || is.Span() != c.span {
			t.Errorf("%s: placed at %q %q %v", c.name, is.SourceName(), is.Path(), is.Span())
		}
	}
	inside := diagbuild.PlaceAt(diag.NewIssue(diag.Error, diag.E_INTERNAL, "m"), placed, path.Root.Key("x")).Build()
	if inside.SourceName() != "people.json" || inside.Path() != "$.x" || inside.Span() != span {
		t.Errorf("PlaceAt = %q %q %v", inside.SourceName(), inside.Path(), inside.Span())
	}
}

// A related entry names every place its provenance records, and a provenance
// that records none makes no entry.
func TestRelated_NamesTheProvenancesPlace(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		p    instance.Provenance
		want diag.RelatedInfo
	}{
		{placed, diag.RelatedInfo{Span: span, SourceName: "people.json", Path: "$.people[0]", Message: "here"}},
		{instance.NewProvenance("", "", span), diag.RelatedInfo{Span: span, Path: "$", Message: "here"}},
		{named, diag.RelatedInfo{SourceName: "people.json", Path: "$", Message: "here"}},
	} {
		if got, ok := diagbuild.Related(c.p, "here"); !ok || got != c.want {
			t.Errorf("Related = %+v, %t; want %+v", got, ok, c.want)
		}
	}
	for name, p := range map[string]instance.Provenance{
		"a zero provenance":       {},
		"one that states nothing": instance.NewProvenance("", "", location.Span{}),
		"one at an unnamed root":  instance.NewProvenance("", path.Root, location.Span{}),
	} {
		if got, ok := diagbuild.Related(p, "here"); ok || got != (diag.RelatedInfo{}) {
			t.Errorf("Related of %s = %+v, %t; want none", name, got, ok)
		}
	}
	inner := instance.NewProvenance("", path.Root.Key("a"), location.Span{})
	if got, ok := diagbuild.Related(inner, "here"); !ok || got.Path != "$.a" {
		t.Errorf("Related of a path in an unnamed document = %+v, %t", got, ok)
	}
}

// A duplicate root's issue stands at the refused instance and names the holder,
// and its message cuts a long key its detail keeps whole.
func TestDuplicateRoot_StandsAtTheInstanceAndNamesTheHolder(t *testing.T) {
	t.Parallel()
	key := `["` + strings.Repeat("k", 500) + `"]`
	is := diagbuild.DuplicateRoot("Person", key, placed, named)
	if is.Code() != diag.E_DUPLICATE_PK || is.Severity() != diag.Error || is.Path() != "$.people[0]" || is.Span() != span {
		t.Errorf("issue = %+v", is)
	}
	if want := fmt.Sprintf("duplicate primary key %s for type %q", diag.CutValue(key), "Person"); is.Message() != want {
		t.Errorf("message = %q, want %q", is.Message(), want)
	}
	if want := []diag.Detail{{Key: "type", Value: "Person"}, {Key: "pk", Value: key}}; !slices.Equal(is.Details(), want) {
		t.Errorf("details = %v, want %v", is.Details(), want)
	}
	if want := []diag.RelatedInfo{{SourceName: "people.json", Path: "$", Message: "first declared here"}}; !slices.Equal(is.Related(), want) {
		t.Errorf("related = %v, want %v", is.Related(), want)
	}
	if rel := diagbuild.DuplicateRoot("Person", `["a"]`, placed, instance.Provenance{}).Related(); len(rel) != 0 {
		t.Errorf("a holder of no provenance is related at %v", rel)
	}
}

func failureOf(issues ...diag.Issue) error {
	c := diag.NewCollector(diag.NoLimit)
	for _, is := range issues {
		c.Collect(is)
	}
	return c.Err()
}

// A cancellation unwraps to the context's error it was built from, whole, and
// Rebuild and OnRoot keep that error.
func TestCancelled_UnwrapsToItsCause(t *testing.T) {
	t.Parallel()
	for _, cause := range []error{context.Canceled, context.DeadlineExceeded, fmt.Errorf("read: %w", context.Canceled)} {
		is := diagbuild.Cancelled(cause, "call cancelled").Build()
		if is.Code() != diag.E_CONTEXT_CANCELLED || is.Severity() != diag.Fatal || is.Message() != "call cancelled" {
			t.Errorf("issue = %v", is)
		}
		for name, kept := range map[string]diag.Issue{
			"Cancelled": is,
			"Rebuild":   diagbuild.Rebuild(is, diag.Error, "m").Build(),
			"OnRoot":    diagbuild.OnRoot(is, diag.Error, "lead", diagbuild.Root{Name: "T", Judged: "T", Key: "k"}),
		} {
			if !errors.Is(failureOf(kept), cause) {
				t.Errorf("%s loses %v", name, cause)
			}
		}
	}
	if err := failureOf(diagbuild.Rebuild(diag.NewIssue(diag.Error, diag.E_INTERNAL, "m").Build(), diag.Error, "n").Build()); errors.Is(err, context.Canceled) {
		t.Errorf("an issue with no cause unwraps to one: %v", err)
	}
}

// Rebuild moves an issue's severity and message and nothing else.
func TestRebuild_KeepsEverythingButSeverityAndMessage(t *testing.T) {
	t.Parallel()
	is := diag.NewIssue(diag.Error, diag.E_TYPE_MISMATCH, "old").
		WithSpan(span).WithPath("people.json", "$.a").WithHint("do this").
		WithRelated(diag.RelatedInfo{Message: "there", Path: "$.b"}).
		WithDetail(diag.DetailKeyType, "T").WithDetail(diag.DetailKeyProperty, "p").Build()
	got := diagbuild.Rebuild(is, diag.Warning, "new").Build()
	if got.Severity() != diag.Warning || got.Message() != "new" {
		t.Errorf("rebuilt as %v %q", got.Severity(), got.Message())
	}
	if got.Code() != is.Code() || got.Span() != is.Span() || got.SourceName() != is.SourceName() || got.Path() != is.Path() ||
		got.Hint() != is.Hint() || !slices.Equal(got.Related(), is.Related()) || !slices.Equal(got.Details(), is.Details()) {
		t.Errorf("rebuilt %+v from %+v", got, is)
	}
}

// OnRoot names the root in the message, and states the root's type and key only
// on an issue whose type detail is the one the validator judged the root under.
func TestOnRoot_NamesTheRootOnItsOwnIssues(t *testing.T) {
	t.Parallel()
	root := diagbuild.Root{Name: "entry#deep#Beacon", Type: "deep#Beacon", Judged: "Beacon", Key: `["b1"]`}
	pk := diag.Detail{Key: "pk", Value: `["b1"]`}
	for _, c := range []struct {
		name string
		typ  string
		want []diag.Detail
	}{
		{"the root's own", "Beacon", []diag.Detail{{Key: "type", Value: "deep#Beacon"}, pk}},
		{"a composed child's", "Line", []diag.Detail{{Key: "type", Value: "Line"}}},
		{"one that names no type", "", nil},
	} {
		b := diag.NewIssue(diag.Fatal, diag.E_INVARIANT_FAIL, "few")
		if c.typ != "" {
			b.WithDetail(diag.DetailKeyType, c.typ)
		}
		got := diagbuild.OnRoot(b.Build(), diag.Warning, "merged root", root)
		if !slices.Equal(got.Details(), c.want) {
			t.Errorf("%s: details = %v, want %v", c.name, got.Details(), c.want)
		}
		if want := `merged root entry#deep#Beacon[["b1"]]: few`; got.Message() != want || got.Severity() != diag.Warning {
			t.Errorf("%s: %v %q, want %q", c.name, got.Severity(), got.Message(), want)
		}
	}
	elsewhere := diag.NewIssue(diag.Error, diag.E_INTERNAL, "m").WithDetail(diag.DetailKeyTargetType, "Beacon").Build()
	if got := diagbuild.OnRoot(elsewhere, diag.Error, "lead", root).Details(); !slices.Equal(got, elsewhere.Details()) {
		t.Errorf("the judged name under another key: details = %v, want %v", got, elsewhere.Details())
	}
	long := strings.Repeat("k", 500)
	own := diag.NewIssue(diag.Error, diag.E_INTERNAL, "m").WithDetail(diag.DetailKeyType, "T").Build()
	if got := diagbuild.OnRoot(own, diag.Error, "lead", diagbuild.Root{Name: "T", Type: "T", Judged: "T", Key: long}).Details(); !slices.Contains(got, diag.Detail{Key: "pk", Value: long}) {
		t.Errorf("the pk detail of a long key is not whole: %v", got)
	}
	if got := diagbuild.OnRoot(diag.NewIssue(diag.Error, diag.E_INTERNAL, "m").Build(), diag.Error, "lead", diagbuild.Root{Name: "T", Key: long}); got.Message() != "lead T["+diag.CutValue(long)+"]: m" {
		t.Errorf("message = %q, want the key cut", got.Message())
	}
}
