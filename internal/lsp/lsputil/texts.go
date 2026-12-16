package lsputil

import (
	"bytes"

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
	registry *source.Registry
	// undecoded holds the length of the mark of each file that starts with one.
	undecoded map[location.SourceID]int
}

func NewTexts() *Texts {
	return &Texts{
		registry:  source.NewRegistry(),
		undecoded: make(map[location.SourceID]int),
	}
}

// Register adds text the client sent. It refuses a source registered before with different content.
func (t *Texts) Register(id location.SourceID, content []byte) error {
	return t.registry.Register(id, content) //nolint:wrapcheck // the registry's error names the source
}

// RegisterFile is [Texts.Register] for content the server read from a file. A source already registered keeps
// the origin it was registered with.
func (t *Texts) RegisterFile(id location.SourceID, content []byte) error {
	known := t.registry.Has(id)
	if err := t.registry.Register(id, content); err != nil {
		return err //nolint:wrapcheck // the registry's error names the source
	}
	if !known && bytes.HasPrefix(content, fileSignature) {
		t.undecoded[id] = len(fileSignature)
	}
	return nil
}

func (t *Texts) ContentBySource(id location.SourceID) ([]byte, bool) {
	return t.registry.ContentBySource(id)
}

func (t *Texts) LineStartByte(id location.SourceID, line int) (int, bool) {
	return t.registry.LineStartByte(id, line)
}

func (t *Texts) PositionAt(id location.SourceID, byteOffset int) location.Position {
	return t.registry.PositionAt(id, byteOffset)
}

// characterOrigin returns the byte offset the client counts a 1-based line's characters from: the line's
// start, or the byte after a file's leading mark on line 1.
func (t *Texts) characterOrigin(id location.SourceID, line int) (int, bool) {
	start, ok := t.registry.LineStartByte(id, line)
	if !ok {
		return 0, false
	}
	if line == 1 {
		start += t.undecoded[id]
	}
	return start, true
}
