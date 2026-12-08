package schema

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/moduleroot"
	"github.com/simon-lentz/yammm/location"
)

// The import-resolution family — E_IMPORT_RESOLVE, E_PATH_ESCAPE and
// E_IMPORT_CYCLE — is built through one builder per code, and every site that
// raises one of the three calls its builder.
//
// The reason is shape, not convenience. Before these builders E_IMPORT_RESOLVE
// was raised at six sites in three different detail shapes, and E_PATH_ESCAPE
// omitted the alias its declaration had in hand. A caller keying on a code
// cannot rely on a detail that only some sites attach, so one code carries one
// shape: the module root and its origin always, the span and path whenever the
// issue is raised at a declaration, and the alias whenever that declaration
// declares one.

// moduleRootClause renders a load's root and its origin as one message clause.
//
// It is appended to the message rather than left to the details because the
// text renderer prints no details — only the JSON renderer does — and the
// plugin hook reads the text output. Provenance carried in details alone would
// be invisible to the reader who most needs it.
func moduleRootClause(root, origin string) string {
	switch origin {
	case diag.ModuleRootDiscovered:
		return fmt.Sprintf("module root %s, discovered from %s", root, strings.TrimSuffix(root, "/")+"/"+moduleroot.Marker)
	case diag.ModuleRootDefault:
		return fmt.Sprintf("module root %s, defaulted to the entry schema's directory; a %s in an ancestor directory would widen resolution", root, moduleroot.Marker)
	case diag.ModuleRootExplicit:
		return fmt.Sprintf("module root %s, given explicitly", root)
	case diag.ModuleRootSynthetic:
		return "synthetic root " + root
	default:
		return "no module root in play"
	}
}

// rootIdentity writes a filesystem module root as an identity, the form every
// span source beside it takes. A synthetic root is not a path and is kept.
func rootIdentity(root, origin string) string {
	if root == "" || origin == diag.ModuleRootSynthetic {
		return root
	}
	if id, err := location.SourceIDFromPath(root); err == nil {
		return id.String()
	}
	return root
}

// resolutionIssue is the one shape every import-resolution diagnostic takes.
// imp may be nil for a site that has no declaration in hand.
func resolutionIssue(code diag.Code, root, origin, message string, imp *importDecl) diag.Issue {
	root = rootIdentity(root, origin)
	b := diag.NewIssue(diag.Error, code, message+"; "+moduleRootClause(root, origin)).
		WithDetail(diag.DetailKeyModuleRoot, root).
		WithDetail(diag.DetailKeyModuleRootOrigin, origin)
	if imp != nil {
		b = declarationDetails(b, imp)
	}
	return b.Build()
}

// declarationDetails places b at imp's declaration with its path, and with its
// alias when it declares one. An import declares none when its as clause does
// not parse, or when it has no as clause and its path has no value, names no
// file or derives a reserved word.
func declarationDetails(b *diag.IssueBuilder, imp *importDecl) *diag.IssueBuilder {
	b = b.WithSpan(imp.Span).WithDetail(diag.DetailKeyImportPath, imp.Path)
	if !imp.unnamed() {
		b = b.WithDetail(diag.DetailKeyAlias, imp.Alias)
	}
	return b
}

// importResolveIssue builds E_IMPORT_RESOLVE: an import path that names no
// file the load can find.
func importResolveIssue(root, origin, message string, imp *importDecl) diag.Issue {
	return resolutionIssue(diag.E_IMPORT_RESOLVE, root, origin, message, imp)
}

// pathEscapeIssue builds E_PATH_ESCAPE: an import path that resolves outside
// the root, refused by the sandbox under a module root on disk and on its text
// under a root that is not on disk or a synthetic root.
func pathEscapeIssue(root, origin string, imp *importDecl) diag.Issue {
	which := "module root"
	if origin == diag.ModuleRootSynthetic {
		which = "synthetic root"
	}
	return resolutionIssue(diag.E_PATH_ESCAPE, root, origin,
		fmt.Sprintf("import %q escapes the %s", imp.Path, which), imp)
}

// importCycleIssue builds E_IMPORT_CYCLE on imp, the declaration that closes a
// cycle in the import graph.
func importCycleIssue(root, origin string, imp *importDecl) diag.Issue {
	return resolutionIssue(diag.E_IMPORT_CYCLE, root, origin,
		fmt.Sprintf("import %q closes an import cycle", imp.Path), imp)
}

// loaderRoot returns the root a loader's import diagnostics report and where
// it came from. A synthetic root stands in for the module root, and the
// loader's own moduleRoot is empty in that case.
func (l *loader) loaderRoot() (root, origin string) {
	if l.syntheticRoot != "" {
		return l.syntheticRoot, l.rootOrigin
	}
	return l.moduleRoot, l.rootOrigin
}

// duplicateImportIssue builds E_DUPLICATE_IMPORT: second imports the file
// sourceID that first imported. Each alias detail is present when its
// declaration declares an alias.
func duplicateImportIssue(first, second *importDecl, sourceID location.SourceID) diag.Issue {
	b := diag.NewIssue(diag.Error, diag.E_DUPLICATE_IMPORT,
		fmt.Sprintf("schema %q imported multiple times", sourceID.String())).
		WithSpan(second.Span).
		WithDetail(diag.DetailKeyImportPath, sourceID.String()).
		WithDetail(diag.DetailKeyFirstLine, strconv.Itoa(first.Span.Start.Line)).
		WithDetail(diag.DetailKeyDuplicateLine, strconv.Itoa(second.Span.Start.Line))
	related := "first imported here"
	if !first.unnamed() {
		b = b.WithDetail(diag.DetailKeyFirstAlias, first.Alias)
		related += fmt.Sprintf(" as %q", first.Alias)
	}
	if !second.unnamed() {
		b = b.WithDetail(diag.DetailKeyDuplicateAlias, second.Alias)
	}
	return b.WithRelated(diag.RelatedInfo{Span: first.Span, Message: related}).Build()
}
