package symbols

import (
	"github.com/simon-lentz/yammm/internal/lsp/protocol"

	"github.com/simon-lentz/yammm/internal/lsp/lsputil"
)

// BuildDocumentSymbols returns idx's symbols as a tree, or nil when there are none.
func BuildDocumentSymbols(idx *SymbolIndex, sources *lsputil.Texts) []protocol.DocumentSymbol {
	if idx == nil || len(idx.Symbols) == 0 {
		return nil
	}
	var roots []*Symbol
	children := make(map[*Symbol][]*Symbol)
	for i := range idx.Symbols {
		sym := &idx.Symbols[i]
		if sym.Parent == nil {
			roots = append(roots, sym)
		} else {
			children[sym.Parent] = append(children[sym.Parent], sym)
		}
	}
	var build func([]*Symbol) []protocol.DocumentSymbol
	build = func(syms []*Symbol) []protocol.DocumentSymbol {
		out := make([]protocol.DocumentSymbol, len(syms))
		for i, sym := range syms {
			out[i] = SymbolToDocumentSymbol(sym, sources)
			if kids := children[sym]; len(kids) > 0 {
				out[i].Children = build(kids)
			}
		}
		return out
	}
	return build(roots)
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
