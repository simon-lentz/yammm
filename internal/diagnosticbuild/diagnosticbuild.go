// Package diagnosticbuild builds the diagnostics more than one package of the module raises, so one fault has
// one shape whichever call draws it.
package diagnosticbuild

import (
	"fmt"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/instance/path"
	"github.com/simon-lentz/yammm/internal/issuecause"
	"github.com/simon-lentz/yammm/location"
)

// DuplicatePK is the code of [DuplicateRoot], which package graph exports as E_DUPLICATE_PK.
var DuplicatePK = diagnostic.NewCode("E_DUPLICATE_PK")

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

func Place(b *diagnostic.IssueBuilder, p Provenance) *diagnostic.IssueBuilder {
	return PlaceAt(b, p, Base(p))
}

// PlaceAt puts b at a path inside p's instance, under p's source name and span.
func PlaceAt(b *diagnostic.IssueBuilder, p Provenance, at path.Path) *diagnostic.IssueBuilder {
	return b.WithPath(p.SourceName(), at.String()).WithSpan(p.Span())
}

// Related returns the related entry that says message of p's instance, and false when p names no source, no
// span and no path past the root.
func Related(p Provenance, message string) (diagnostic.RelatedInfo, bool) {
	at := Base(p)
	if p.SourceName() == "" && p.Span().IsZero() && at == path.Root {
		return diagnostic.RelatedInfo{}, false
	}
	return diagnostic.RelatedInfo{Span: p.Span(), SourceName: p.SourceName(), Path: at.String(), Message: message}, true
}

// DuplicateRoot is the E_DUPLICATE_PK for a root at p whose key the root at
// first holds.
func DuplicateRoot(typeName, key string, p, first Provenance) diagnostic.Issue {
	b := Place(diagnostic.NewIssue(diagnostic.Error, DuplicatePK,
		fmt.Sprintf("duplicate primary key %s for type %q", diagnostic.CutValue(key), typeName)), p).
		WithDetail(diagnostic.DetailKeyType, typeName).
		WithDetail(diagnostic.DetailKeyPK, key)
	if rel, ok := Related(first, "first declared here"); ok {
		b.WithRelated(rel)
	}
	return b.Build()
}

// Cancelled starts the Fatal E_CONTEXT_CANCELLED for err, the context's error or one that wraps it. The
// call's [diagnostic.ResultError] unwraps to err.
func Cancelled(err error, message string) *diagnostic.IssueBuilder {
	b := diagnostic.NewIssue(diagnostic.Fatal, diagnostic.E_CONTEXT_CANCELLED, message)
	issuecause.Set(b, err)
	return b
}

func Rebuild(issue diagnostic.Issue, sev diagnostic.Severity, message string) *diagnostic.IssueBuilder {
	b := diagnostic.NewIssue(sev, issue.Code(), message).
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

// OnRoot rebuilds an issue the validator drew on r, at sev, its message led by lead and r's name and key. An
// issue about r's own type states r's Type and key, since the validator's schema may name the type otherwise.
func OnRoot(issue diagnostic.Issue, sev diagnostic.Severity, lead string, r Root) diagnostic.Issue {
	b := Rebuild(issue, sev, fmt.Sprintf("%s %s[%s]: %s", lead, r.Name, diagnostic.CutValue(r.Key), issue.Message()))
	for _, d := range issue.Details() {
		if d.Key == diagnostic.DetailKeyType && d.Value == r.Judged {
			b.WithDetail(diagnostic.DetailKeyType, r.Type).WithDetail(diagnostic.DetailKeyPK, r.Key)
		}
	}
	return b.Build()
}
