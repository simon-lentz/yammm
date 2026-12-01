// Package completion provides context-aware code completion for yammm schemas.
package completion

import (
	"cmp"
	"log/slog"
	"slices"
	"strings"

	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"

	"github.com/simon-lentz/yammm/internal/annotation"
	"github.com/simon-lentz/yammm/internal/lsp/internal/analysis"
	"github.com/simon-lentz/yammm/internal/lsp/internal/docstate"
	"github.com/simon-lentz/yammm/internal/lsp/internal/lsputil"
	"github.com/simon-lentz/yammm/internal/lsp/internal/protocol"
	"github.com/simon-lentz/yammm/internal/lsp/internal/symbols"
	"github.com/simon-lentz/yammm/internal/typekind"
)

// Pre-allocated Detail strings for completion items to avoid per-item heap allocations.
// Static strings that appear in many items share a single *string.
var (
	detailBuiltinType = new("Built-in type")
	detailType        = new("Type")
	detailDatatype    = new("Datatype")
)

// BuiltinTypes are the built-in type keywords available for property types.
var BuiltinTypes = []string{
	"Boolean",
	"Date",
	"Enum",
	"Float",
	"Integer",
	"List",
	"Pattern",
	"String",
	"Timestamp",
	"UUID",
	"Vector",
}

// Complete returns completion items for the given position.
// snapshot may be nil -- graceful degradation provides keywords, snippets,
// and built-in types without a schema.
// The char parameter counts UTF-16 code units.
func Complete(snapshot *analysis.Snapshot, doc *docstate.Snapshot, line, char int, logger *slog.Logger) []protocol.CompletionItem {
	if snapshot != nil && snapshot.EntryVersion != doc.Version {
		logger.Debug(
			"serving stale snapshot for completion",
			"uri", doc.URI,
			"snapshot_version", snapshot.EntryVersion,
			"doc_version", doc.Version,
		)
	}

	var entry location.SourceID
	if snapshot != nil {
		entry = snapshot.EntrySourceID
	}
	var byteOffset int
	usedRegistry := false
	if snapshot != nil && snapshot.Sources != nil {
		if offset, ok := lsputil.ByteOffsetFromLSP(
			snapshot.Sources,
			entry,
			line,
			char,
		); ok {
			byteOffset = offset
			usedRegistry = true
			lineStart, lineOk := snapshot.Sources.LineStartByte(entry, line+1)
			if lineOk {
				byteOffset -= lineStart
				if byteOffset < 0 {
					byteOffset = 0
				}
			}
		}
	}
	if !usedRegistry {
		byteOffset = ComputeByteOffsetFromText(doc.Text, line, char)
	}

	ctx, ann := DetectContext(doc, line, byteOffset)

	logger.Debug("completion context", "context", ctx)

	var items []protocol.CompletionItem

	switch ctx {
	case TopLevel:
		items = TopLevelCompletions()
	case TypeBody:
		items = TypeBodyCompletions()
	case Extends:
		items = TypeCompletions(snapshot, entry, supertypeOf(snapshot, ann))
	case PropertyType:
		items = PropertyTypeCompletions(snapshot, entry)
	case RelationTarget:
		items = TypeCompletions(snapshot, entry, targetOf(ann))
	case ImportPath:
		items = ImportCompletions()
	case AnnotationName:
		items = AnnotationNameCompletions(ann.placement)
	case AnnotationArgs:
		items = AnnotationArgCompletions(ann.placement, ann.name)
	default:
		items = TopLevelCompletions()
	}

	slices.SortFunc(items, func(a, b protocol.CompletionItem) int {
		if a.SortText != nil && b.SortText != nil {
			return cmp.Compare(*a.SortText, *b.SortText)
		}
		return cmp.Compare(a.Label, b.Label)
	})

	return items
}

// ComputeByteOffsetFromText computes a byte offset within a line from document text.
// This is used when no source registry is available (before first analysis).
// lspChar counts UTF-16 code units.
func ComputeByteOffsetFromText(text string, lspLine, lspChar int) int {
	lines := strings.Split(text, "\n")
	if lspLine >= len(lines) {
		return lspChar // fallback
	}
	return lsputil.UTF16CharToByteOffset([]byte(lines[lspLine]), 0, lspChar)
}

// TopLevelCompletions returns completions for top-level context.
func TopLevelCompletions() []protocol.CompletionItem {
	items := []protocol.CompletionItem{
		KeywordCompletion("schema", "schema \"${1:name}\"", "Schema declaration"),
		KeywordCompletion("import", "import \"${1:./path}\"${2: as ${3:alias}}", "Import statement"),
		KeywordCompletion("type", "type ${1:Name} {\n\t$0\n}", "Type declaration"),
		KeywordCompletion("abstract type", "abstract type ${1:Name} {\n\t$0\n}", "Abstract type declaration"),
		KeywordCompletion("part type", "part type ${1:Name} {\n\t$0\n}", "Part type declaration"),
	}

	// Add datatype completions (3.6)
	items = append(items, KeywordCompletion("datatype", "type ${1:Name} = ${2|String,Integer,Float,Boolean,UUID,Date,Timestamp,Enum,Pattern|}", "Datatype alias"))
	items = append(items, KeywordCompletion("datatype with constraint", "type ${1:Name} = ${2|String,Integer|}[${3:min}, ${4:max}]", "Datatype alias with numeric constraints"))

	return items
}

// TypeBodyCompletions returns completions for inside a type body.
func TypeBodyCompletions() []protocol.CompletionItem {
	items := []protocol.CompletionItem{
		// Property snippets - modifiers are space-separated per grammar (only 'primary' or 'required')
		// Format: ${N|, modifier1, modifier2|} - empty first option, space-prefixed subsequent
		SnippetCompletion("property", "${1:name} ${2|String,Integer,Float,Boolean,UUID|}${3|, required, primary|}", "Property declaration"),
		SnippetCompletion("property with constraint", "${1:name} ${2:String}[${3:1}, ${4:100}]${5|, required|}", "Property with constraint"),

		// Relation snippets
		SnippetCompletion("association", "--> ${1:NAME} (${2|one,many|}) ${3:TargetType}", "Association declaration"),
		SnippetCompletion("composition", "*-> ${1:CONTAINS} (${2|one,many|}) ${3:PartType}", "Composition declaration"),

		// Invariant snippet
		SnippetCompletion("invariant", "! \"${1:message}\" ${2:expression}", "Invariant declaration"),
	}

	// Add built-in types for quick access
	for _, t := range BuiltinTypes {
		sortText := "2_" + t
		kind := protocol.CompletionItemKindTypeParameter
		items = append(items, protocol.CompletionItem{
			Label:    t,
			Kind:     &kind,
			SortText: &sortText,
			Detail:   detailBuiltinType,
		})
	}

	return items
}

// TypeCompletions returns the completions of the local and imported types
// accept takes. sourceID is the analysis's identity of the entry,
// [analysis.Snapshot.EntrySourceID].
func TypeCompletions(snapshot *analysis.Snapshot, sourceID location.SourceID, accept func(schema.Type) bool) []protocol.CompletionItem {
	items := make([]protocol.CompletionItem, 0)

	if snapshot == nil || snapshot.Schema.IsZero() {
		return items
	}
	// Add local types
	for typ := range snapshot.Schema.Types() {
		if !accept(typ) {
			continue
		}
		name := typ.Name()
		sortText := "0_" + name // Local types first
		kind := protocol.CompletionItemKindClass
		items = append(items, protocol.CompletionItem{
			Label:    name,
			Kind:     &kind,
			SortText: &sortText,
			Detail:   detailType,
		})
	}

	// Add imported types with qualifier
	idx := snapshot.SymbolIndexAt(sourceID)
	if idx != nil {
		for i := range idx.Symbols {
			sym := &idx.Symbols[i]
			if sym.Kind == symbols.SymbolImport {
				imp, ok := sym.Data.(schema.Import)
				if !ok {
					continue
				}

				alias := imp.Alias()
				// Allocate detail string once per import alias, shared across all types from this import.
				detail := "Imported type (" + alias + ")"
				for typ := range imp.Schema().Types() {
					if !accept(typ) {
						continue
					}
					typeName := typ.Name()
					qualifiedName := alias + "." + typeName
					sortText := "1_" + qualifiedName // Imported types second
					kind := protocol.CompletionItemKindClass
					items = append(items, protocol.CompletionItem{
						Label:    qualifiedName,
						Kind:     &kind,
						SortText: &sortText,
						Detail:   &detail,
					})
				}
			}
		}
	}

	return items
}

// supertypeOf returns what an extends clause of site's declaring type may name,
// as the load judges it: a type of a kind typekind.Extends takes, and neither
// the declaring type nor a type below it, which would close a cycle.
func supertypeOf(snapshot *analysis.Snapshot, site Site) func(schema.Type) bool {
	var declaring schema.Type
	if snapshot != nil && !snapshot.Schema.IsZero() && site.declaring != "" {
		declaring, _ = snapshot.Schema.Type(site.declaring)
	}
	return func(candidate schema.Type) bool {
		if site.declaringKind != 0 && !typekind.Extends(site.declaringKind, kindOf(candidate)) {
			return false
		}
		if declaring.IsZero() {
			return true
		}
		return candidate.ID() != declaring.ID() && !slices.Contains(slices.Collect(candidate.SuperTypes()), declaring.ID())
	}
}

// targetOf returns what site's relation may target, as the load judges it.
// A part type carries no association, so it takes no association's target.
func targetOf(site Site) func(schema.Type) bool {
	return func(candidate schema.Type) bool {
		return typekind.Holds(site.declaringKind, site.relation) && typekind.Targets(site.relation, kindOf(candidate))
	}
}

func kindOf(t schema.Type) typekind.Kind {
	return typekind.Of(t.IsAbstract(), t.IsPart())
}

// PropertyTypeCompletions returns completions for property type position.
// sourceID is the analysis's identity of the entry, [analysis.Snapshot.EntrySourceID].
func PropertyTypeCompletions(snapshot *analysis.Snapshot, sourceID location.SourceID) []protocol.CompletionItem {
	var items []protocol.CompletionItem

	// Add built-in types first
	for _, t := range BuiltinTypes {
		sortText := "0_" + t
		kind := protocol.CompletionItemKindTypeParameter
		items = append(items, protocol.CompletionItem{
			Label:    t,
			Kind:     &kind,
			SortText: &sortText,
			Detail:   detailBuiltinType,
		})
	}

	if snapshot == nil || snapshot.Schema.IsZero() {
		return items
	}

	// Add local datatypes
	for dt := range snapshot.Schema.DataTypes() {
		name := dt.Name()
		sortText := "1_" + name
		kind := protocol.CompletionItemKindTypeParameter
		items = append(items, protocol.CompletionItem{
			Label:    name,
			Kind:     &kind,
			SortText: &sortText,
			Detail:   detailDatatype,
		})
	}

	// Add imported datatypes with qualifier
	idx := snapshot.SymbolIndexAt(sourceID)
	if idx != nil {
		for i := range idx.Symbols {
			sym := &idx.Symbols[i]
			if sym.Kind == symbols.SymbolImport {
				imp, ok := sym.Data.(schema.Import)
				if !ok {
					continue
				}

				alias := imp.Alias()
				// Allocate detail string once per import alias, shared across all datatypes from this import.
				detail := "Imported datatype (" + alias + ")"
				for dt := range imp.Schema().DataTypes() {
					dtName := dt.Name()
					qualifiedName := alias + "." + dtName
					sortText := "2_" + qualifiedName
					kind := protocol.CompletionItemKindTypeParameter
					items = append(items, protocol.CompletionItem{
						Label:    qualifiedName,
						Kind:     &kind,
						SortText: &sortText,
						Detail:   &detail,
					})
				}
			}
		}
	}

	return items
}

// ImportCompletions returns completions for import context.
func ImportCompletions() []protocol.CompletionItem {
	// Use optional alias form: ${2: as ${3:alias}} makes the " as alias" part optional.
	// This matches the grammar (alias is optional) and topLevelCompletions().
	return []protocol.CompletionItem{
		SnippetCompletion("import", "import \"${1:./path}\"${2: as ${3:alias}}", "Import statement"),
	}
}

// AnnotationNameCompletions returns annotation-name completions for the given
// placement, sourced from the annotation catalogue. A property context offers the
// property-placement names; a @@ context offers the type-placement names.
func AnnotationNameCompletions(placement annotation.Placement) []protocol.CompletionItem {
	var items []protocol.CompletionItem
	for spec := range annotation.All() {
		if spec.Placement != placement {
			continue
		}
		kind := protocol.CompletionItemKindKeyword
		detail := spec.Doc
		sortText := "0_" + spec.Name
		item := protocol.CompletionItem{
			Label:    spec.Name,
			Kind:     &kind,
			Detail:   &detail,
			SortText: &sortText,
		}
		// Annotations that take arguments insert a "(...)" with the cursor
		// inside, where the argument context (e.g. @vector keywords) takes over.
		if spec.ArgHint != "" {
			insert := spec.Name + "($1)"
			format := protocol.InsertTextFormatSnippet
			item.InsertText = &insert
			item.InsertTextFormat = &format
		}
		items = append(items, item)
	}
	return items
}

// AnnotationArgCompletions returns argument completions inside the parentheses
// of the annotation named name at placement. Only @vector offers a fixed keyword
// set, read from the catalogue's [annotation.VectorSimilarity], so a suggested
// keyword cannot drift from what the loader accepts. @@vector is no annotation,
// so its parentheses offer nothing.
func AnnotationArgCompletions(placement annotation.Placement, name string) []protocol.CompletionItem {
	if placement != annotation.Property || name != "vector" {
		return nil
	}
	var items []protocol.CompletionItem
	for kw := range annotation.VectorSimilarity() {
		kind := protocol.CompletionItemKindValue
		detail := "vector similarity function"
		sortText := "0_" + kw
		items = append(items, protocol.CompletionItem{
			Label:    kw,
			Kind:     &kind,
			Detail:   &detail,
			SortText: &sortText,
		})
	}
	return items
}

// KeywordCompletion creates a keyword completion item.
func KeywordCompletion(label, insertText, detail string) protocol.CompletionItem {
	kind := protocol.CompletionItemKindKeyword
	format := protocol.InsertTextFormatSnippet
	sortText := "0_" + label
	return protocol.CompletionItem{
		Label:            label,
		Kind:             &kind,
		Detail:           &detail,
		InsertText:       &insertText,
		InsertTextFormat: &format,
		SortText:         &sortText,
	}
}

// SnippetCompletion creates a snippet completion item.
func SnippetCompletion(label, insertText, detail string) protocol.CompletionItem {
	kind := protocol.CompletionItemKindSnippet
	format := protocol.InsertTextFormatSnippet
	sortText := "1_" + label
	return protocol.CompletionItem{
		Label:            label,
		Kind:             &kind,
		Detail:           &detail,
		InsertText:       &insertText,
		InsertTextFormat: &format,
		SortText:         &sortText,
	}
}
