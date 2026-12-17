package schema

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/moduleroot"
	"github.com/simon-lentz/yammm/location"
)

// Every site that raises E_IMPORT_RESOLVE, E_PATH_ESCAPE or E_IMPORT_CYCLE calls a builder below, so one code
// carries one set of details.

// moduleRootClause renders a load's root and its origin as one message clause, since the text renderer prints
// no details. For a defaulted root it offers a wider one.
func moduleRootClause(root, origin string) string {
	if origin == diag.ModuleRootDefault {
		return defaultRootClause(root) + fmt.Sprintf("; a %s in an ancestor directory would widen resolution", moduleroot.Marker)
	}
	return rootClause(root, origin)
}

func defaultRootClause(root string) string {
	return fmt.Sprintf("module root %s, defaulted to the entry schema's directory", root)
}

// rootClause renders root and its origin, and offers no wider root.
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

// rootIdentity writes a filesystem module root as an identity, the form every span source beside it takes. A
// synthetic root is not a path and is kept.
func rootIdentity(root, origin string) string {
	if root == "" || origin == diag.ModuleRootSynthetic {
		return root
	}
	if id, err := location.SourceIDFromPath(root); err == nil {
		return id.String()
	}
	return root
}

// resolutionIssue is the one shape every import-resolution diagnostic takes. imp may be nil.
func resolutionIssue(code diag.Code, root, origin, message string, imp *importDecl) diag.Issue {
	return resolutionIssueWith(code, root, origin, message, imp, moduleRootClause)
}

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

func declarationDetails(b *diag.IssueBuilder, imp *importDecl) *diag.IssueBuilder {
	b = b.WithSpan(imp.Span).WithDetail(diag.DetailKeyImportPath, imp.Path)
	if !imp.unnamed() {
		b = b.WithDetail(diag.DetailKeyAlias, imp.Alias)
	}
	return b
}

func importResolveIssue(root, origin, message string, imp *importDecl) diag.Issue {
	return resolutionIssue(diag.E_IMPORT_RESOLVE, root, origin, message, imp)
}

// importPathRefusedIssue builds E_IMPORT_RESOLVE for a path refused on its text. No root takes such a path,
// so the message offers none.
func importPathRefusedIssue(root, origin string, imp *importDecl, err error) diag.Issue {
	return resolutionIssueWith(diag.E_IMPORT_RESOLVE, root, origin,
		fmt.Sprintf("cannot resolve import %q: %v", imp.Path, err), imp, rootClause)
}

func (r linkRefusal) reason() string {
	switch r {
	case linkAbsolute:
		return "a symbolic link on the path is absolute"
	case linkTooMany:
		return fmt.Sprintf("the path meets more than %d symbolic links, the most a module root follows", rootMaxLinks)
	}
	return "a symbolic link on the path leads outside the module root"
}

// pathEscapeIssue builds E_PATH_ESCAPE. os.Root refuses a link with an absolute target, and a walk past its
// link limit, under every root, so those messages offer no wider root.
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

func importCycleIssue(root, origin string, imp *importDecl) diag.Issue {
	return resolutionIssue(diag.E_IMPORT_CYCLE, root, origin,
		fmt.Sprintf("import %q closes an import cycle", imp.Path), imp)
}

func (l *loader) loaderRoot() (root, origin string) {
	if l.syntheticRoot != "" {
		return l.syntheticRoot, l.rootOrigin
	}
	return l.moduleRoot, l.rootOrigin
}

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
