package hover

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"

	"github.com/simon-lentz/yammm/internal/lsp/analysis"
	"github.com/simon-lentz/yammm/internal/lsp/docstate"
	"github.com/simon-lentz/yammm/internal/lsp/lsputil"
	"github.com/simon-lentz/yammm/internal/lsp/protocol"
	"github.com/simon-lentz/yammm/internal/lsp/symbols"
	"github.com/simon-lentz/yammm/internal/parse"
)

// AtPosition returns the hover for a position in doc, or nil when there is none. char counts UTF-16 code
// units.
func AtPosition(
	snapshot *analysis.Snapshot,
	doc *docstate.Snapshot,
	line, char int,
) *protocol.Hover {
	// An annotation name is not a symbol, and a symbol lookup would give the enclosing type.
	if h := annotationHoverAt(doc, line, char); h != nil {
		return h
	}

	idx := snapshot.SymbolIndexAt(snapshot.EntrySourceID)
	if idx == nil {
		return nil
	}

	internalPos, ok := lsputil.PositionFromLSP(
		snapshot.Sources,
		snapshot.EntrySourceID,
		line,
		char,
	)
	if !ok {
		return nil
	}

	ref := idx.ReferenceAtPosition(internalPos)
	if ref != nil {
		targetSym := snapshot.ResolveTypeReference(ref, snapshot.EntrySourceID)
		if targetSym != nil {
			return symbolHover(snapshot, targetSym, ref.Span)
		}
	}

	sym := idx.SymbolAtPosition(internalPos)
	if sym == nil {
		return nil
	}

	return symbolHover(snapshot, sym, sym.Selection)
}

// annotationHoverAt returns the hover for the annotation name under the cursor, or nil. It reads the document
// text alone, so it needs no loaded schema.
func annotationHoverAt(doc *docstate.Snapshot, line, char int) *protocol.Hover {
	lineStart, lineEnd, ok := lsputil.LineBounds(doc.Text, line)
	if !ok {
		return nil
	}
	lineText := []byte(doc.Text[lineStart:lineEnd])
	offset := lineStart + lsputil.UTF16CharToByteOffset(lineText, 0, char)
	placement, name, start, end, ok := annotationTokenAt(doc.Text, offset)
	if !ok {
		return nil
	}
	builtin, ok := schema.LookupBuiltinAnnotation(placement, name)
	if !ok {
		return nil
	}
	value := "**" + placement.String() + builtin.Name() + "**\n\n" + builtin.Documentation()
	switch builtin.ArgKind() {
	case schema.ArgPropertyRef:
		value += "\n\n*Arguments:* property, …"
	case schema.ArgKeyword:
		value += "\n\n*Arguments:* " + strings.Join(slices.Collect(builtin.Keywords()), " | ")
	}
	return &protocol.Hover{
		Contents: protocol.MarkupContent{Kind: protocol.MarkupKindMarkdown, Value: value},
		Range: &protocol.Range{
			Start: protocol.Position{
				Line:      lsputil.ToUInteger(line),
				Character: lsputil.ToUInteger(lsputil.ByteToUTF16Offset(lineText, 0, start-lineStart)),
			},
			End: protocol.Position{
				Line:      lsputil.ToUInteger(line),
				Character: lsputil.ToUInteger(lsputil.ByteToUTF16Offset(lineText, 0, end-lineStart)),
			},
		},
	}
}

// annotationTokenAt finds the "@" or "@@" token and the name that touches it, whose extent holds the byte
// offset, as the parser lexes text.
func annotationTokenAt(text string, offset int) (placement schema.AnnotationPlacement, name string, start, end int, ok bool) {
	toks := parse.Lex(text)
	for i, t := range toks {
		if t.Start > offset {
			break
		}
		if (t.Kind != "AT" && t.Kind != "ATAT") || i+1 >= len(toks) {
			continue
		}
		next := toks[i+1]
		if (next.Kind != "LC_WORD" && next.Kind != "UC_WORD") || next.Start != t.End || offset > next.End {
			continue
		}
		placement = schema.PlacementProperty
		if t.Kind == "ATAT" {
			placement = schema.PlacementType
		}
		return placement, next.Value, t.Start, next.End, true
	}
	return 0, "", 0, 0, false
}

// symbolHover returns the hover for sym over span, or nil when [RenderSymbol] gives no content.
func symbolHover(snapshot *analysis.Snapshot, sym *symbols.Symbol, span location.Span) *protocol.Hover {
	content := RenderSymbol(sym, sourceText(snapshot, sym.SourceID))
	if content == "" {
		return nil
	}
	return &protocol.Hover{
		Contents: protocol.MarkupContent{Kind: protocol.MarkupKindMarkdown, Value: content},
		Range:    new(lsputil.SpanToProtocolRange(snapshot.Sources, span)),
	}
}

// sourceText returns how a hover names the source id: a file by its path under the module root, and a
// markdown block by the path of the open document that holds it.
func sourceText(snapshot *analysis.Snapshot, id location.SourceID) string {
	if _, file := snapshot.FileURI(id); !file {
		uri, _ := snapshot.DocumentURI(id)
		if path, err := lsputil.URIToPath(uri); err == nil {
			return filepath.ToSlash(path)
		}
	}
	return relativeSourcePath(id, snapshot.Root)
}
