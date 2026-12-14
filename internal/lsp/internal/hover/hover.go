package hover

import (
	"log/slog"
	"path/filepath"
	"strings"

	"github.com/simon-lentz/yammm/location"

	"github.com/simon-lentz/yammm/internal/annotation"
	"github.com/simon-lentz/yammm/internal/lsp/internal/analysis"
	"github.com/simon-lentz/yammm/internal/lsp/internal/docstate"
	"github.com/simon-lentz/yammm/internal/lsp/internal/lsputil"
	"github.com/simon-lentz/yammm/internal/lsp/internal/protocol"
	"github.com/simon-lentz/yammm/internal/lsp/internal/symbols"
)

// AtPosition returns the hover for a position in doc, or nil when there is none. char counts UTF-16 code
// units.
//
//nolint:nilnil // LSP protocol: nil result means "no hover info"
func AtPosition(
	snapshot *analysis.Snapshot,
	doc *docstate.Snapshot,
	line, char int,
	logger *slog.Logger,
) (*protocol.Hover, error) {
	// An annotation name is not a symbol, and a symbol lookup would give the enclosing type.
	if h := annotationHoverAt(doc, line, char); h != nil {
		return h, nil
	}

	if snapshot == nil {
		return nil, nil
	}
	if snapshot.EntryVersion != doc.Version {
		logger.Debug(
			"serving stale snapshot for hover",
			"uri", doc.URI,
			"snapshot_version", snapshot.EntryVersion,
			"doc_version", doc.Version,
		)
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
// text alone, so it needs no parsed schema.
func annotationHoverAt(doc *docstate.Snapshot, line, char int) *protocol.Hover {
	if doc == nil {
		return nil
	}
	lines := strings.Split(doc.Text, "\n")
	if line < 0 || line >= len(lines) {
		return nil
	}
	l := lines[line]
	col := lsputil.UTF16CharToByteOffset([]byte(l), 0, char)
	placement, name, start, end, ok := annotationTokenAt(l, col, doc.LineStartsInBlockComment(line))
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
	lineBytes := []byte(l)
	return &protocol.Hover{
		Contents: protocol.MarkupContent{Kind: protocol.MarkupKindMarkdown, Value: value},
		Range: &protocol.Range{
			Start: protocol.Position{
				Line:      lsputil.ToUInteger(line),
				Character: lsputil.ToUInteger(lsputil.ByteToUTF16Offset(lineBytes, 0, start)),
			},
			End: protocol.Position{
				Line:      lsputil.ToUInteger(line),
				Character: lsputil.ToUInteger(lsputil.ByteToUTF16Offset(lineBytes, 0, end)),
			},
		},
	}
}

// annotationTokenAt finds the @name or @@name token that spans byte column col, with its start and end byte
// columns. startInBlockComment is the block-comment state at the start of the line.
func annotationTokenAt(line string, col int, startInBlockComment bool) (placement annotation.Placement, name string, start, end int, ok bool) {
	for i := 0; i < len(line); {
		if line[i] != '@' {
			i++
			continue
		}
		if docstate.InStringOrComment(line, i, startInBlockComment) {
			i++
			continue
		}
		tokenStart := i
		p := annotation.Property
		i++
		if i < len(line) && line[i] == '@' {
			p = annotation.Type
			i++
		}
		nameStart := i
		for i < len(line) && isNameByte(line[i]) {
			i++
		}
		if i > nameStart && col >= tokenStart && col <= i {
			return p, line[nameStart:i], tokenStart, i, true
		}
	}
	return 0, "", 0, 0, false
}

func isNameByte(b byte) bool {
	return b == '_' || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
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
