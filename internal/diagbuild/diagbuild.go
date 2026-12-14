// Package diagbuild builds the diagnostics more than one package of the module
// raises, so one fault has one shape whichever call draws it: the place an
// instance's provenance gives an issue, the duplicate root a graph refuses, a
// cancelled call's failure, and an issue rebuilt to name the root it was drawn
// on.
package diagbuild

import (
	"fmt"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/instance/path"
	"github.com/simon-lentz/yammm/internal/issuecause"
	"github.com/simon-lentz/yammm/location"
)

// Provenance is an [github.com/simon-lentz/yammm/instance.Provenance], which
// this package cannot import.
type Provenance interface {
	SourceName() string
	Path() path.Path
	Span() location.Span
}

// Base returns the path the issues about p's instance start from: p's path, or
// [path.Root] when p records none.
func Base(p Provenance) path.Path {
	if at := p.Path(); at != "" {
		return at
	}
	return path.Root
}

// Place puts b at p's instance: its source name, its [Base] and its span.
func Place(b *diag.IssueBuilder, p Provenance) *diag.IssueBuilder {
	return PlaceAt(b, p, Base(p))
}

// PlaceAt puts b at a path inside p's instance, under p's source name and span.
func PlaceAt(b *diag.IssueBuilder, p Provenance, at path.Path) *diag.IssueBuilder {
	return b.WithPath(p.SourceName(), at.String()).WithSpan(p.Span())
}

// Related returns the related entry that says message of p's instance, and
// false when p names no place: no source, no span and no path past the root.
func Related(p Provenance, message string) (diag.RelatedInfo, bool) {
	at := Base(p)
	if p.SourceName() == "" && p.Span().IsZero() && at == path.Root {
		return diag.RelatedInfo{}, false
	}
	return diag.RelatedInfo{Span: p.Span(), SourceName: p.SourceName(), Path: at.String(), Message: message}, true
}

// DuplicateRoot is the E_DUPLICATE_PK for a root at p whose key the root at
// first holds.
func DuplicateRoot(typeName, key string, p, first Provenance) diag.Issue {
	b := Place(diag.NewIssue(diag.Error, diag.E_DUPLICATE_PK,
		fmt.Sprintf("duplicate primary key %s for type %q", diag.CutValue(key), typeName)), p).
		WithDetail(diag.DetailKeyType, typeName).
		WithDetail(diag.DetailKeyPK, key)
	if rel, ok := Related(first, "first declared here"); ok {
		b.WithRelated(rel)
	}
	return b.Build()
}

// Cancelled starts the Fatal E_CONTEXT_CANCELLED for err, the context's error
// or one that wraps it. The call's [diag.ResultError] unwraps to err.
func Cancelled(err error, message string) *diag.IssueBuilder {
	b := diag.NewIssue(diag.Fatal, diag.E_CONTEXT_CANCELLED, message)
	issuecause.Set(b, err)
	return b
}

// Rebuild starts issue again with sev and message, everything else kept.
func Rebuild(issue diag.Issue, sev diag.Severity, message string) *diag.IssueBuilder {
	b := diag.NewIssue(sev, issue.Code(), message).
		WithSpan(issue.Span()).
		WithPath(issue.SourceName(), issue.Path()).
		WithHint(issue.Hint()).
		WithRelated(issue.Related()...).
		WithDetails(issue.Details()...)
	issuecause.Set(b, issuecause.Of(issue))
	return b
}

// Root is a root instance a validator judged on its caller's behalf.
type Root struct {
	Name   string // the type as the message names it
	Type   string // the type's schema.TagForm under the caller's schema
	Judged string // the type name the validator was given
	Key    string // the primary key's text
}

// OnRoot rebuilds an issue the validator drew on r, at sev, its message led by
// lead and r's name and key. An issue about r's own type states r's Type and
// key, since the validator's schema may name the type otherwise than the
// caller's.
func OnRoot(issue diag.Issue, sev diag.Severity, lead string, r Root) diag.Issue {
	b := Rebuild(issue, sev, fmt.Sprintf("%s %s[%s]: %s", lead, r.Name, diag.CutValue(r.Key), issue.Message()))
	for _, d := range issue.Details() {
		if d.Key == diag.DetailKeyType && d.Value == r.Judged {
			b.WithDetail(diag.DetailKeyType, r.Type).WithDetail(diag.DetailKeyPK, r.Key)
		}
	}
	return b.Build()
}
