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
// E_IMPORT_CYCLE — is built through the builders below, and every site that
// raises one of the three calls one: importResolveIssue, or
// importPathRefusedIssue for a path the import-path rule refuses;
// pathEscapeIssue; importCycleIssue.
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
	if origin == diag.ModuleRootDefault {
		return defaultRootClause(root) + fmt.Sprintf("; a %s in an ancestor directory would widen resolution", moduleroot.Marker)
	}
	return rootClause(root, origin)
}

// defaultRootClause names a root defaulted to the entry schema's directory.
func defaultRootClause(root string) string {
	return fmt.Sprintf("module root %s, defaulted to the entry schema's directory", root)
}

// rootClause renders root and its origin with no advice: a root defaulted to
// the entry's directory is named, and no wider root is offered.
func rootClause(root, origin string) string {
	switch origin {
	case diag.ModuleRootDiscovered:
		return fmt.Sprintf("module root %s, discovered from %s", root, strings.TrimSuffix(root, "/")+"/"+moduleroot.Marker)
	case diag.ModuleRootDefault:
		return defaultRootClause(root)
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
	return resolutionIssueWith(code, root, origin, message, imp, moduleRootClause)
}

// resolutionIssueWith is [resolutionIssue] with the root clause clause renders.
func resolutionIssueWith(code diag.Code, root, origin, message string, imp *importDecl, clause func(root, origin string) string) diag.Issue {
	root = rootIdentity(root, origin)
	b := diag.NewIssue(diag.Error, code, message+"; "+clause(root, origin)).
		WithDetail(diag.DetailKeyModuleRoot, root).
		WithDetail(diag.DetailKeyModuleRootOrigin, origin)
	if imp != nil {
		b = declarationDetails(b, imp)
	}
	return b.Build()
}

// declarationDetails places b at imp's declaration with its path, and with its
// alias when it declares one. An import declares none when its as clause does
// not parse, or when it has no as clause and its path has no value, is one the
// import-path rule refuses or derives a reserved word.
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

// importPathRefusedIssue builds E_IMPORT_RESOLVE for a path the import-path
// rule refuses on its text. No root takes such a path, so its message names the
// root and offers none.
func importPathRefusedIssue(root, origin string, imp *importDecl, err error) diag.Issue {
	return resolutionIssueWith(diag.E_IMPORT_RESOLVE, root, origin,
		fmt.Sprintf("cannot resolve import %q: %v", imp.Path, err), imp, rootClause)
}

// reason is what E_PATH_ESCAPE names for an import whose text stays under the
// root and that r refuses.
func (r linkRefusal) reason() string {
	switch r {
	case linkAbsolute:
		return "a symbolic link on the path is absolute"
	case linkTooMany:
		return fmt.Sprintf("the path meets more than %d symbolic links, the most a module root follows", rootMaxLinks)
	}
	return "a symbolic link on the path leads outside the module root"
}

// pathEscapeIssue builds E_PATH_ESCAPE: an import path that resolves outside
// the root, refused on its text, and by the sandbox under a module root on disk.
// os.Root refuses a link with an absolute target, and a walk past its link
// limit, under every root, so those messages offer no wider root; a relative
// link that leads out is followed by a root that holds its target, so that
// message offers one as a climb's does.
func pathEscapeIssue(root, origin string, imp *importDecl, escape *pathEscapeError) diag.Issue {
	switch escape.link {
	case linkAbsolute, linkTooMany:
		return resolutionIssueWith(diag.E_PATH_ESCAPE, root, origin,
			fmt.Sprintf("import %q is refused: %s", imp.Path, escape.link.reason()), imp, rootClause)
	case linkOutward:
		return resolutionIssue(diag.E_PATH_ESCAPE, root, origin,
			fmt.Sprintf("import %q is refused: %s", imp.Path, escape.link.reason()), imp)
	}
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
// sourceID that first imported. Its path detail is second's path as written,
// as at every import diagnostic; the message names the file both reach. Each
// alias detail is present when its declaration declares an alias.
func duplicateImportIssue(first, second *importDecl, sourceID location.SourceID) diag.Issue {
	b := diag.NewIssue(diag.Error, diag.E_DUPLICATE_IMPORT,
		fmt.Sprintf("schema %q imported multiple times", sourceID.String())).
		WithSpan(second.Span).
		WithDetail(diag.DetailKeyImportPath, second.Path).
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
