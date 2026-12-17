package hover

import (
	"path/filepath"

	"github.com/simon-lentz/yammm/location"

	"github.com/simon-lentz/yammm/internal/annotation"
	"github.com/simon-lentz/yammm/internal/lsp/analysis"
	"github.com/simon-lentz/yammm/internal/lsp/docstate"
	"github.com/simon-lentz/yammm/internal/lsp/lsputil"
	"github.com/simon-lentz/yammm/internal/lsp/protocol"
	"github.com/simon-lentz/yammm/internal/lsp/symbols"
	"github.com/simon-lentz/yammm/internal/parse"
)

// AtPosition returns the hover for a position in doc, or nil when there is none. char counts UTF-16 code
// units.
//
//nolint:nilnil // LSP protocol: nil result means "no hover info"
func AtPosition(
	snapshot *analysis.Snapshot,
	doc *docstate.Snapshot,
	line, char int,
) (*protocol.Hover, error) {
	// An annotation name is not a symbol, and a symbol lookup would give the enclosing type.
	if h := annotationHoverAt(doc, line, char); h != nil {
		return h, nil
	}

	if snapshot == nil {
		return nil, nil
	}

	idx := snapshot.SymbolIndexAt(snapshot.EntrySourceID)
	if idx == nil {
		return nil, nil
	}

	internalPos, ok := lsputil.PositionFromLSP(
		snapshot.Sources,
		snapshot.EntrySourceID,
		line,
		char,
	)
	if !ok {
		return nil, nil
	}

	ref := idx.ReferenceAtPosition(internalPos)
	if ref != nil {
		targetSym := snapshot.ResolveTypeReference(ref, snapshot.EntrySourceID)
		if targetSym != nil {
			return BuildHoverForSymbolWithRange(targetSym, snapshot, &ref.Span)
		}
	}

	sym := idx.SymbolAtPosition(internalPos)
	if sym == nil {
		return nil, nil
	}

	return BuildHoverForSymbolWithRange(sym, snapshot, nil)
}

// annotationHoverAt returns the hover for the annotation name under the cursor, or nil. It reads the document
// text alone, so it needs no loaded schema.
func annotationHoverAt(doc *docstate.Snapshot, line, char int) *protocol.Hover {
	if doc == nil {
		return nil
	}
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
	spec, ok := annotation.Lookup(placement, name)
	if !ok {
		return nil
	}
	value := "**" + placement.String() + spec.Name + "**\n\n" + spec.Doc
	if spec.ArgHint != "" {
		value += "\n\n*Arguments:* " + spec.ArgHint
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
func annotationTokenAt(text string, offset int) (placement annotation.Placement, name string, start, end int, ok bool) {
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
		placement = annotation.Property
		if t.Kind == "ATAT" {
			placement = annotation.Type
		}
		return placement, next.Value, t.Start, next.End, true
	}
	return 0, "", 0, 0, false
}

// BuildHoverForSymbolWithRange returns the hover for sym, or nil when sym or snapshot is nil. overrideRange,
// when not nil, replaces the symbol's own span: a hover on a reference covers the reference.
//
//nolint:nilnil // nil result means no hover info for this symbol
func BuildHoverForSymbolWithRange(
	sym *symbols.Symbol,
	snapshot *analysis.Snapshot,
	overrideRange *location.Span,
) (*protocol.Hover, error) {
	if sym == nil || snapshot == nil {
		return nil, nil
	}

	content := RenderSymbol(sym, sourceText(snapshot, sym.SourceID))
	if content == "" {
		return nil, nil
	}

	contentKind := protocol.MarkupKindMarkdown

	rangeSpan := sym.Selection
	if overrideRange != nil {
		rangeSpan = *overrideRange
	}

	start, end, ok := lsputil.SpanToLSPRange(snapshot.Sources, rangeSpan)
	if !ok {
		return &protocol.Hover{
			Contents: protocol.MarkupContent{
				Kind:  contentKind,
				Value: content,
			},
			Range: &protocol.Range{
				Start: protocol.Position{
					Line:      lsputil.ToUInteger(rangeSpan.Start.Line - 1),
					Character: lsputil.ToUInteger(rangeSpan.Start.Column - 1),
				},
				End: protocol.Position{
					Line:      lsputil.ToUInteger(rangeSpan.End.Line - 1),
					Character: lsputil.ToUInteger(rangeSpan.End.Column - 1),
				},
			},
		}, nil
	}

	return &protocol.Hover{
		Contents: protocol.MarkupContent{
			Kind:  contentKind,
			Value: content,
		},
		Range: &protocol.Range{
			Start: protocol.Position{Line: lsputil.ToUInteger(start[0]), Character: lsputil.ToUInteger(start[1])},
			End:   protocol.Position{Line: lsputil.ToUInteger(end[0]), Character: lsputil.ToUInteger(end[1])},
		},
	}, nil
}

// sourceText returns how a hover names the source id: a file by its path under the module root, and a
// markdown block by the path of the open document that holds it.
func sourceText(snapshot *analysis.Snapshot, id location.SourceID) string {
	if id.IsZero() {
		return ""
	}
	if _, file := snapshot.FileURI(id); !file {
		if uri, ok := snapshot.DocumentURI(id); ok {
			if path, err := lsputil.URIToPath(uri); err == nil {
				return filepath.ToSlash(path)
			}
			return uri
		}
	}
	return relativeSourcePath(id, snapshot.Root)
}
