package docstate

import (
	"cmp"
	"log/slog"
	"slices"
)

// Overlay stores the open .yammm documents. Callers must hold Workspace.mu around every method, and the read
// lock is enough for GetSnapshot, InOpenOrder and AllOpenURIs.
type Overlay struct {
	Open map[string]*Document

	// OpenCounter numbers documents in the order they open.
	OpenCounter int
}

// OpenDocument creates or replaces a document, with its line endings normalized.
func (d *Overlay) OpenDocument(uri string, version int, text string) {
	if d.Open == nil {
		d.Open = make(map[string]*Document)
	}
	text = NormalizeLineEndings(text)
	depths, inComment := ComputeBraceDepths(text)

	d.OpenCounter++
	d.Open[uri] = &Document{
		URI:       uri,
		Version:   version,
		Text:      text,
		OpenOrder: d.OpenCounter,
		LineState: &LineState{
			Version:        version,
			BraceDepth:     depths,
			InBlockComment: inComment,
		},
	}
}

// ChangeDocument replaces an open document's text and version, and ignores a URI that is not open. It also
// ignores a version no later than the current one, unless either is 0, which means unknown.
func (d *Overlay) ChangeDocument(uri string, version int, text string, logger *slog.Logger) {
	doc, ok := d.Open[uri]
	if !ok {
		return
	}

	if version != 0 && doc.Version != 0 && version <= doc.Version {
		logger.Debug(
			"ignoring stale document change",
			slog.String("uri", uri),
			slog.Int("incoming_version", version),
			slog.Int("current_version", doc.Version),
		)
		return
	}
	doc.Version = version
	doc.Text = NormalizeLineEndings(text)
	depths, inComment := ComputeBraceDepths(doc.Text)
	doc.LineState = &LineState{
		Version:        doc.Version,
		BraceDepth:     depths,
		InBlockComment: inComment,
	}
}

func (d *Overlay) RemoveDocument(uri string) {
	delete(d.Open, uri)
}

// GetSnapshot returns a copy of the document's state, or nil if it is not open. The copy is safe to read
// after the lock is released.
func (d *Overlay) GetSnapshot(uri string) *Snapshot {
	doc := d.Open[uri]
	if doc == nil {
		return nil
	}

	var ls *LineState
	if doc.LineState != nil {
		ls = &LineState{
			Version:        doc.LineState.Version,
			BraceDepth:     append([]int(nil), doc.LineState.BraceDepth...),
			InBlockComment: append([]bool(nil), doc.LineState.InBlockComment...),
		}
	}

	return &Snapshot{
		URI:       doc.URI,
		Version:   doc.Version,
		Text:      doc.Text,
		LineState: ls,
	}
}

type Opened struct {
	URI  string
	Text string
}

// InOpenOrder returns every open document, first opened first. Of the documents that name one source, an
// analysis reads the first's text.
func (d *Overlay) InOpenOrder() []Opened {
	docs := slices.SortedFunc(func(yield func(*Document) bool) {
		for _, doc := range d.Open {
			if !yield(doc) {
				return
			}
		}
	}, func(a, b *Document) int { return cmp.Compare(a.OpenOrder, b.OpenOrder) })
	opened := make([]Opened, len(docs))
	for i, doc := range docs {
		opened[i] = Opened{URI: doc.URI, Text: doc.Text}
	}
	return opened
}

func (d *Overlay) AllOpenURIs() []string {
	uris := make([]string, 0, len(d.Open))
	for uri := range d.Open {
		uris = append(uris, uri)
	}
	return uris
}
