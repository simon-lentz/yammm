package lsputil

import (
	"bytes"
	"fmt"

	"github.com/simon-lentz/yammm/internal/source"
	"github.com/simon-lentz/yammm/location"
)

// fileSignature is the UTF-8 byte order mark.
var fileSignature = []byte("\xef\xbb\xbf")

// Texts holds the content of every source of one analysis and converts between a byte of it and a position in
// the text the client holds. A document the client sent is its text with each line ending an LF, a leading
// byte order mark included. A file the server read is the client's text only after decoding, which drops one
// leading mark, so line 1 of such a file is counted from the byte after it, and reads each maximal subpart of
// invalid UTF-8 as one U+FFFD.
type Texts struct {
	held map[location.SourceID]heldText
}

type heldText struct {
	*source.Text
	content []byte
	// undecoded is the length of the mark a file starts with, and 0 for text the client sent.
	undecoded int
}

func NewTexts() *Texts { return &Texts{held: make(map[location.SourceID]heldText)} }

// Register adds text the client sent, which the caller must not change after. It refuses a source registered
// before with different content.
func (t *Texts) Register(id location.SourceID, content []byte) error { return t.hold(id, content, 0) }

// RegisterFile is [Texts.Register] for content the server read from a file. A source already registered keeps
// the origin it was registered with.
func (t *Texts) RegisterFile(id location.SourceID, content []byte) error {
	if bytes.HasPrefix(content, fileSignature) {
		return t.hold(id, content, len(fileSignature))
	}
	return t.hold(id, content, 0)
}

func (t *Texts) hold(id location.SourceID, content []byte, undecoded int) error {
	if held, ok := t.held[id]; ok {
		if !bytes.Equal(held.content, content) {
			return fmt.Errorf("different content registered for %q", id)
		}
		return nil
	}
	t.held[id] = heldText{Text: source.NewText(content), content: content, undecoded: undecoded}
	return nil
}

// ContentBySource returns the content held for id, which the caller must not change.
func (t *Texts) ContentBySource(id location.SourceID) ([]byte, bool) {
	held, ok := t.held[id]
	return held.content, ok
}

func (t *Texts) PositionAt(id location.SourceID, byteOffset int) location.Position {
	held, ok := t.held[id]
	if !ok {
		return location.Position{}
	}
	return held.Position(byteOffset)
}

// characterOrigin returns the byte offset the client counts a 1-based line's characters from: the line's
// start, or the byte after a file's leading mark on line 1.
func (t *Texts) characterOrigin(id location.SourceID, line int) (int, bool) {
	held, ok := t.held[id]
	if !ok {
		return 0, false
	}
	start, ok := held.LineStart(line)
	if ok && line == 1 {
		start += held.undecoded
	}
	return start, ok
}
