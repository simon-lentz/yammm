package symbols

import (
	"fmt"
	"log/slog"

	"github.com/simon-lentz/yammm/internal/lsp/internal/protocol"

	"github.com/simon-lentz/yammm/internal/lsp/internal/lsputil"
	"github.com/simon-lentz/yammm/location"
)

// SnapshotView is the part of an analysis.Snapshot that DocumentSymbolsFor needs. The analysis package
// imports this one.
type SnapshotView struct {
	EntryVersion    int
	SymbolsBySource map[location.SourceID]*SymbolIndex
	Sources         *lsputil.Texts
}

// DocumentSymbolsFor returns the document symbols of the given source, or nil when there are none. A snapshot
// of another document version is served and logged.
func DocumentSymbolsFor(snap SnapshotView, docURI string, docSourceID location.SourceID, docVersion int, logger *slog.Logger) []protocol.DocumentSymbol {
	if snap.EntryVersion != docVersion {
		logger.Debug(
			"serving stale snapshot for documentSymbol",
			"uri", docURI,
			"snapshot_version", snap.EntryVersion,
			"doc_version", docVersion,
		)
	}

	idx := snap.SymbolsBySource[docSourceID]
	if idx == nil {
		return nil
	}

	return BuildDocumentSymbols(idx, snap.Sources)
}

// SymbolParentKey returns the key a parent's children are grouped under. It holds the kind, since a type and
// a schema can share a name.
func SymbolParentKey(kind SymbolKind, name string) string {
	return fmt.Sprintf("%d:%s", kind, name)
}

// DocSymWithKey is a document symbol and the key of its children.
type DocSymWithKey struct {
	Sym protocol.DocumentSymbol
	Key string
}

// BuildDocumentSymbols returns idx's symbols as a tree, or nil when there are none.
func BuildDocumentSymbols(idx *SymbolIndex, sources *lsputil.Texts) []protocol.DocumentSymbol {
	if idx == nil || len(idx.Symbols) == 0 {
		return nil
	}

	var topLevel []DocSymWithKey
	childrenByParent := make(map[string][]DocSymWithKey)

	var schemaKey string
	var hasSchemaSymbol bool
	for i := range idx.Symbols {
		sym := &idx.Symbols[i]
		if sym.Kind == SymbolSchema {
			schemaKey = SymbolParentKey(SymbolSchema, sym.Name)
			hasSchemaSymbol = true
			break
		}
	}

	// A file whose schema declaration failed to parse can still hold imports. A synthetic root then takes
	// every import, type and datatype, so the outline keeps its shape.
	var hasOrphanImports bool
	var useSyntheticSchema bool
	if !hasSchemaSymbol {
		for i := range idx.Symbols {
			if idx.Symbols[i].Kind == SymbolImport {
				hasOrphanImports = true
				break
			}
		}
		useSyntheticSchema = hasOrphanImports
	}

	const syntheticSchemaName = "(schema)"
	if useSyntheticSchema {
		schemaKey = SymbolParentKey(SymbolSchema, syntheticSchemaName)
		detail := "parse error"
		topLevel = append(topLevel, DocSymWithKey{
			Sym: protocol.DocumentSymbol{
				Name:   syntheticSchemaName,
				Detail: &detail,
				Kind:   protocol.SymbolKindModule,
				Range: protocol.Range{
					Start: protocol.Position{Line: 0, Character: 0},
					End:   protocol.Position{Line: 0, Character: 0},
				},
				SelectionRange: protocol.Range{
					Start: protocol.Position{Line: 0, Character: 0},
					End:   protocol.Position{Line: 0, Character: 0},
				},
			},
			Key: schemaKey,
		})
	}

	for i := range idx.Symbols {
		sym := &idx.Symbols[i]
		docSym := SymbolToDocumentSymbol(sym, sources)
		symKey := SymbolParentKey(sym.Kind, sym.Name)

		switch sym.Kind {
		case SymbolSchema:
			topLevel = append(topLevel, DocSymWithKey{Sym: docSym, Key: symKey})

		case SymbolImport:
			if schemaKey != "" {
				childrenByParent[schemaKey] = append(childrenByParent[schemaKey], DocSymWithKey{Sym: docSym, Key: symKey})
			} else {
				topLevel = append(topLevel, DocSymWithKey{Sym: docSym, Key: symKey})
			}

		case SymbolType, SymbolDataType:
			switch {
			case useSyntheticSchema:
				childrenByParent[schemaKey] = append(childrenByParent[schemaKey], DocSymWithKey{Sym: docSym, Key: symKey})
			case schemaKey != "":
				parentKey := SymbolParentKey(SymbolSchema, sym.ParentName)
				if parentKey == schemaKey {
					childrenByParent[schemaKey] = append(childrenByParent[schemaKey], DocSymWithKey{Sym: docSym, Key: symKey})
				} else {
					topLevel = append(topLevel, DocSymWithKey{Sym: docSym, Key: symKey})
				}
			default:
				topLevel = append(topLevel, DocSymWithKey{Sym: docSym, Key: symKey})
			}

		case SymbolProperty, SymbolAssociation, SymbolComposition, SymbolInvariant:
			if sym.ParentName != "" {
				parentKey := SymbolParentKey(SymbolType, sym.ParentName)
				childrenByParent[parentKey] = append(childrenByParent[parentKey], DocSymWithKey{Sym: docSym, Key: symKey})
			}
		}
	}

	result := AttachChildren(topLevel, childrenByParent)

	return result
}

func AttachChildren(syms []DocSymWithKey, childrenByParent map[string][]DocSymWithKey) []protocol.DocumentSymbol {
	result := make([]protocol.DocumentSymbol, len(syms))

	for i, dsym := range syms {
		result[i] = dsym.Sym
		if children, ok := childrenByParent[dsym.Key]; ok {
			attachedChildren := AttachChildren(children, childrenByParent)
			result[i].Children = attachedChildren
		}
	}

	return result
}

func SymbolToDocumentSymbol(sym *Symbol, sources *lsputil.Texts) protocol.DocumentSymbol {
	kind := SymbolKindToLSP(sym.Kind)

	detail := sym.Detail
	if detail == "" {
		detail = sym.Kind.String()
	}

	symRange := lsputil.SpanToProtocolRange(sources, sym.Range)
	selRange := lsputil.SpanToProtocolRange(sources, sym.Selection)

	return protocol.DocumentSymbol{
		Name:           sym.Name,
		Detail:         &detail,
		Kind:           kind,
		Range:          symRange,
		SelectionRange: selRange,
	}
}

func SymbolKindToLSP(kind SymbolKind) protocol.SymbolKind {
	switch kind {
	case SymbolSchema:
		return protocol.SymbolKindModule
	case SymbolImport:
		return protocol.SymbolKindPackage
	case SymbolType:
		return protocol.SymbolKindClass
	case SymbolDataType:
		return protocol.SymbolKindTypeParameter
	case SymbolProperty:
		return protocol.SymbolKindField
	case SymbolAssociation:
		return protocol.SymbolKindProperty
	case SymbolComposition:
		return protocol.SymbolKindProperty
	case SymbolInvariant:
		return protocol.SymbolKindEvent
	default:
		return protocol.SymbolKindVariable
	}
}
