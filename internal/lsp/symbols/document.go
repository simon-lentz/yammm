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

// lspKinds holds the protocol's kind of each symbol kind.
var lspKinds = [...]protocol.SymbolKind{
	SymbolSchema:      protocol.SymbolKindModule,
	SymbolImport:      protocol.SymbolKindPackage,
	SymbolType:        protocol.SymbolKindClass,
	SymbolDataType:    protocol.SymbolKindTypeParameter,
	SymbolProperty:    protocol.SymbolKindField,
	SymbolAssociation: protocol.SymbolKindProperty,
	SymbolComposition: protocol.SymbolKindProperty,
	SymbolInvariant:   protocol.SymbolKindEvent,
}

func SymbolToDocumentSymbol(sym *Symbol, sources *lsputil.Texts) protocol.DocumentSymbol {
	return protocol.DocumentSymbol{
		Name:           sym.Name,
		Detail:         &sym.Detail,
		Kind:           lspKinds[sym.Kind],
		Range:          lsputil.SpanToProtocolRange(sources, sym.Range),
		SelectionRange: lsputil.SpanToProtocolRange(sources, sym.Selection),
	}
}
