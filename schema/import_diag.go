package schema

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/internal/module"
	"github.com/simon-lentz/yammm/location"
)

// Every site that raises E_IMPORT_RESOLVE, E_PATH_ESCAPE or E_IMPORT_CYCLE calls a builder below, so one code
// carries one set of details.

// moduleRootClause renders a load's root and its origin as one message clause, since the text renderer prints
// no details. For a defaulted root it offers a wider one.
func moduleRootClause(root, origin string) string {
	if origin == diagnostic.ModuleRootDefault {
		return defaultRootClause(root) + fmt.Sprintf("; a %s in an ancestor directory would widen resolution", module.Marker)
	}
	return rootClause(root, origin)
}

func defaultRootClause(root string) string {
	return fmt.Sprintf("module root %s, defaulted to the entry schema's directory", root)
}

// rootClause renders root and its origin, and offers no wider root.
func rootClause(root, origin string) string {
	switch origin {
	case diagnostic.ModuleRootDiscovered:
		return fmt.Sprintf("module root %s, discovered from %s", root, strings.TrimSuffix(root, "/")+"/"+module.Marker)
	case diagnostic.ModuleRootDefault:
		return defaultRootClause(root)
	case diagnostic.ModuleRootExplicit:
		return fmt.Sprintf("module root %s, given explicitly", root)
	case diagnostic.ModuleRootSynthetic:
		return "synthetic root " + root
	default:
		return "no module root in play"
	}
}

// rootIdentity writes a filesystem module root as an identity, the form every span source beside it takes. A
// synthetic root is not a path and is kept.
func rootIdentity(root, origin string) string {
	if root == "" || origin == diagnostic.ModuleRootSynthetic {
		return root
	}
	if id, err := location.SourceIDFromPath(root); err == nil {
		return id.String()
	}
	return root
}

// resolutionIssue is the one shape every import-resolution diagnostic takes.
func resolutionIssue(code diagnostic.Code, root, origin, message string, imp *importDecl) diagnostic.Issue {
	return resolutionIssueWith(code, root, origin, message, imp, moduleRootClause)
}

func resolutionIssueWith(code diagnostic.Code, root, origin, message string, imp *importDecl, clause func(root, origin string) string) diagnostic.Issue {
	root = rootIdentity(root, origin)
	return declarationDetails(diagnostic.NewIssue(diagnostic.Error, code, message+"; "+clause(root, origin)).
		WithDetail(diagnostic.DetailKeyModuleRoot, root).
		WithDetail(diagnostic.DetailKeyModuleRootOrigin, origin), imp).Build()
}

func declarationDetails(b *diagnostic.IssueBuilder, imp *importDecl) *diagnostic.IssueBuilder {
	b = b.WithSpan(imp.Span).WithDetail(diagnostic.DetailKeyImportPath, imp.Path)
	if !imp.unnamed() {
		b = b.WithDetail(diagnostic.DetailKeyAlias, imp.Alias)
	}
	return b
}

// importResolveIssue builds E_IMPORT_RESOLVE for a path that gives no source. A relative path names the same
// file under every root, so its message offers no wider one.
func importResolveIssue(root, origin, message string, imp *importDecl) diagnostic.Issue {
	clause := moduleRootClause
	if module.IsRelative(imp.Path) {
		clause = rootClause
	}
	return resolutionIssueWith(E_IMPORT_RESOLVE, root, origin, message, imp, clause)
}

// importPathRefusedIssue builds E_IMPORT_RESOLVE for a path refused on its text. No root takes such a path, so
// the message offers none.
func importPathRefusedIssue(root, origin string, imp *importDecl, err error) diagnostic.Issue {
	return resolutionIssueWith(E_IMPORT_RESOLVE, root, origin,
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
func pathEscapeIssue(root, origin string, imp *importDecl, escape *pathEscapeError) diagnostic.Issue {
	switch escape.link {
	case linkAbsolute, linkTooMany:
		return resolutionIssueWith(E_PATH_ESCAPE, root, origin,
			fmt.Sprintf("import %q is refused: %s", imp.Path, escape.link.reason()), imp, rootClause)
	case linkOutward:
		return resolutionIssue(E_PATH_ESCAPE, root, origin,
			fmt.Sprintf("import %q is refused: %s", imp.Path, escape.link.reason()), imp)
	}
	which := "module root"
	if origin == diagnostic.ModuleRootSynthetic {
		which = "synthetic root"
	}
	return resolutionIssue(E_PATH_ESCAPE, root, origin,
		fmt.Sprintf("import %q escapes the %s", imp.Path, which), imp)
}

// importCycleIssue builds E_IMPORT_CYCLE. No wider root ends a cycle, so the message offers none.
func importCycleIssue(root, origin string, imp *importDecl) diagnostic.Issue {
	return resolutionIssueWith(E_IMPORT_CYCLE, root, origin,
		fmt.Sprintf("import %q closes an import cycle", imp.Path), imp, rootClause)
}

func (l *loader) loaderRoot() (root, origin string) {
	if l.syntheticRoot != "" {
		return l.syntheticRoot, l.rootOrigin
	}
	return l.moduleRoot, l.rootOrigin
}

func duplicateImportIssue(first, second *importDecl, sourceID location.SourceID) diagnostic.Issue {
	b := diagnostic.NewIssue(diagnostic.Error, E_DUPLICATE_IMPORT,
		fmt.Sprintf("schema %q imported multiple times", sourceID.String())).
		WithSpan(second.Span).
		WithDetail(diagnostic.DetailKeyImportPath, second.Path).
		WithDetail(diagnostic.DetailKeyFirstLine, strconv.Itoa(first.Span.Start.Line)).
		WithDetail(diagnostic.DetailKeyDuplicateLine, strconv.Itoa(second.Span.Start.Line))
	related := "first imported here"
	if !first.unnamed() {
		b = b.WithDetail(diagnostic.DetailKeyFirstAlias, first.Alias)
		related += fmt.Sprintf(" as %q", first.Alias)
	}
	if !second.unnamed() {
		b = b.WithDetail(diagnostic.DetailKeyDuplicateAlias, second.Alias)
	}
	return b.WithRelated(diagnostic.RelatedInfo{Span: first.Span, Message: related}).Build()
}
