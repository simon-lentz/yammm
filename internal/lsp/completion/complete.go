// Package completion provides context-aware code completion for yammm schemas.
package completion

import (
	"cmp"
	"log/slog"
	"slices"

	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"

	"github.com/simon-lentz/yammm/internal/annotation"
	"github.com/simon-lentz/yammm/internal/lsp/analysis"
	"github.com/simon-lentz/yammm/internal/lsp/docstate"
	"github.com/simon-lentz/yammm/internal/lsp/lsputil"
	"github.com/simon-lentz/yammm/internal/lsp/protocol"
	"github.com/simon-lentz/yammm/internal/lsp/symbols"
	"github.com/simon-lentz/yammm/internal/typekind"
)

// Shared by many items, so that each item allocates no string.
var (
	detailBuiltinType = new("Built-in type")
	detailType        = new("Type")
	detailDatatype    = new("Datatype")
)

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

// Complete returns completion items for the given position, or nil where none apply. char counts UTF-16 code
// units. The context is read from doc, and the names on offer from snapshot, which may be nil.
func Complete(snapshot *analysis.Snapshot, doc *docstate.Snapshot, line, char int, logger *slog.Logger) []protocol.CompletionItem {
	var entry location.SourceID
	if snapshot != nil {
		entry = snapshot.EntrySourceID
	}
	ctx, ann := DetectContext(doc.Text, textOffset(doc.Text, line, char))

	logger.Debug("completion context", "context", ctx)

	var items []protocol.CompletionItem

	switch ctx {
	case TopLevel:
		items = TopLevelCompletions()
	case TypeBody:
		items = TypeBodyCompletions()
	case EdgeBody:
		items = EdgeBodyCompletions()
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
		return nil
	}

	slices.SortFunc(items, func(a, b protocol.CompletionItem) int {
		if a.SortText != nil && b.SortText != nil {
			return cmp.Compare(*a.SortText, *b.SortText)
		}
		return cmp.Compare(a.Label, b.Label)
	})

	return items
}

// textOffset returns the byte offset in text of a line and a character counted in UTF-16 code units.
func textOffset(text string, line, char int) int {
	start, end, ok := lsputil.LineBounds(text, line)
	if !ok {
		return len(text)
	}
	return start + lsputil.UTF16CharToByteOffset([]byte(text[start:end]), 0, char)
}

func TopLevelCompletions() []protocol.CompletionItem {
	items := []protocol.CompletionItem{
		KeywordCompletion("schema", "schema \"${1:name}\"", "Schema declaration"),
		KeywordCompletion("import", "import \"${1:./path}\"${2: as ${3:alias}}", "Import statement"),
		KeywordCompletion("type", "type ${1:Name} {\n\t$0\n}", "Type declaration"),
		KeywordCompletion("abstract type", "abstract type ${1:Name} {\n\t$0\n}", "Abstract type declaration"),
		KeywordCompletion("part type", "part type ${1:Name} {\n\t$0\n}", "Part type declaration"),
	}

	items = append(items, KeywordCompletion("datatype", "type ${1:Name} = ${2|String,Integer,Float,Boolean,UUID,Date,Timestamp,Enum,Pattern|}", "Datatype alias"))
	items = append(items, KeywordCompletion("datatype with constraint", "type ${1:Name} = ${2|String,Integer|}[${3:min}, ${4:max}]", "Datatype alias with numeric constraints"))

	return items
}

func TypeBodyCompletions() []protocol.CompletionItem {
	items := append(EdgeBodyCompletions(),
		SnippetCompletion("association", "--> ${1:NAME} (${2|one,many|}) ${3:TargetType}", "Association declaration"),
		SnippetCompletion("composition", "*-> ${1:CONTAINS} (${2|one,many|}) ${3:PartType}", "Composition declaration"),

		SnippetCompletion("invariant", "! \"${1:message}\" ${2:expression}", "Invariant declaration"),
	)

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

// EdgeBodyCompletions returns the members an association's edge-property block holds: properties.
func EdgeBodyCompletions() []protocol.CompletionItem {
	return []protocol.CompletionItem{
		// Modifiers are space-separated. The empty first choice leaves them out, and each other choice starts
		// with its space.
		SnippetCompletion("property", "${1:name} ${2|String,Integer,Float,Boolean,UUID|}${3|, required, primary|}", "Property declaration"),
		SnippetCompletion("property with constraint", "${1:name} ${2:String}[${3:1}, ${4:100}]${5|, required|}", "Property with constraint"),
	}
}

// TypeCompletions returns the completions of the local and imported types accept takes. The local types are
// those the entry declares as parsed, so a load that failed still offers them. sourceID is
// [analysis.Snapshot.EntrySourceID].
func TypeCompletions(snapshot *analysis.Snapshot, sourceID location.SourceID, accept func(candidate) bool) []protocol.CompletionItem {
	items := make([]protocol.CompletionItem, 0)

	idx := snapshot.SymbolIndexAt(sourceID)
	local := symbolsOf(idx)
	for i := range local {
		sym := &local[i]
		c := candidate{name: sym.Name, kind: sym.TypeKind}
		if t, ok := sym.Data.(schema.Type); ok {
			c.loaded = t
		}
		if sym.Kind != symbols.SymbolType || !accept(c) {
			continue
		}
		name := sym.Name
		sortText := "0_" + name // local types first
		kind := protocol.CompletionItemKindClass
		items = append(items, protocol.CompletionItem{
			Label:    name,
			Kind:     &kind,
			SortText: &sortText,
			Detail:   detailType,
		})
	}

	if idx != nil {
		for i := range idx.Symbols {
			sym := &idx.Symbols[i]
			if sym.Kind == symbols.SymbolImport {
				imp, ok := sym.Data.(schema.Import)
				if !ok {
					continue
				}

				alias := imp.Alias()
				detail := "Imported type (" + alias + ")"
				for typ := range imp.Schema().Types() {
					if !accept(candidate{name: alias + "." + typ.Name(), kind: kindOf(typ), loaded: typ}) {
						continue
					}
					typeName := typ.Name()
					qualifiedName := alias + "." + typeName
					sortText := "1_" + qualifiedName // imported types second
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

// candidate is a type completion may offer: its name as written, its kind, and its loaded record, zero for a
// local type of an entry that did not load.
type candidate struct {
	name   string
	kind   typekind.Kind
	loaded schema.Type
}

// supertypeOf returns what an extends clause of site's declaring type may name, as the load judges it: a type
// of a kind typekind.Extends takes that is neither the declaring type nor below it.
func supertypeOf(snapshot *analysis.Snapshot, site Site) func(candidate) bool {
	var declaring schema.Type
	if snapshot != nil && !snapshot.Schema.IsZero() && site.declaring != "" {
		declaring, _ = snapshot.Schema.Type(site.declaring)
	}
	return func(c candidate) bool {
		if (site.declaringKind != 0 && !typekind.Extends(site.declaringKind, c.kind)) || c.name == site.declaring {
			return false
		}
		if declaring.IsZero() || c.loaded.IsZero() {
			return true
		}
		return c.loaded.ID() != declaring.ID() && !slices.Contains(slices.Collect(c.loaded.SuperTypes()), declaring.ID())
	}
}

// targetOf returns what site's relation may target, as the load judges it. A part type carries no
// association, so it takes no association's target.
func targetOf(site Site) func(candidate) bool {
	return func(c candidate) bool {
		return typekind.Holds(site.declaringKind, site.relation) && typekind.Targets(site.relation, c.kind)
	}
}

func symbolsOf(idx *symbols.SymbolIndex) []symbols.Symbol {
	if idx == nil {
		return nil
	}
	return idx.Symbols
}

func kindOf(t schema.Type) typekind.Kind {
	return typekind.Of(t.IsAbstract(), t.IsPart())
}

// PropertyTypeCompletions returns completions for property type position. sourceID is
// [analysis.Snapshot.EntrySourceID].
func PropertyTypeCompletions(snapshot *analysis.Snapshot, sourceID location.SourceID) []protocol.CompletionItem {
	var items []protocol.CompletionItem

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

	idx := snapshot.SymbolIndexAt(sourceID)
	local := symbolsOf(idx)
	for i := range local {
		if local[i].Kind != symbols.SymbolDataType {
			continue
		}
		name := local[i].Name
		sortText := "1_" + name
		kind := protocol.CompletionItemKindTypeParameter
		items = append(items, protocol.CompletionItem{
			Label:    name,
			Kind:     &kind,
			SortText: &sortText,
			Detail:   detailDatatype,
		})
	}

	if idx != nil {
		for i := range idx.Symbols {
			sym := &idx.Symbols[i]
			if sym.Kind == symbols.SymbolImport {
				imp, ok := sym.Data.(schema.Import)
				if !ok {
					continue
				}

				alias := imp.Alias()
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

func ImportCompletions() []protocol.CompletionItem {
	// The nested placeholder makes " as alias" optional.
	return []protocol.CompletionItem{
		SnippetCompletion("import", "import \"${1:./path}\"${2: as ${3:alias}}", "Import statement"),
	}
}

// AnnotationNameCompletions returns the names the annotation catalogue holds at placement.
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
		// The argument context takes over inside the parentheses.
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

// AnnotationArgCompletions returns argument completions inside the parentheses of the annotation named name
// at placement. Only @vector offers any, its similarity keywords. @@vector is no annotation, so it offers
// none.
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
