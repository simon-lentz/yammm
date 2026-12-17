package source

import (
	"bytes"
	"cmp"
	"fmt"
	"slices"
	"sync"
	"unicode/utf8"

	"github.com/simon-lentz/yammm/location"
)

type sourceEntry struct {
	content []byte
	// lineOffsets[i] is the byte offset of the start of line i+1.
	lineOffsets []int
	// runeOffsets[i] is the byte offset of the i-th rune.
	runeOffsets []int
}

// Registry stores source contents and converts byte offsets to positions. It is safe for concurrent use.
type Registry struct {
	mu      sync.RWMutex
	entries map[location.SourceID]*sourceEntry
}

// KeyCollisionError reports a registration under a SourceID that already holds different content.
type KeyCollisionError struct {
	SourceID location.SourceID
}

func (e *KeyCollisionError) Error() string {
	return fmt.Sprintf("source key collision: different content registered for %q", e.SourceID.String())
}

// NewRegistry returns an empty Registry.
func NewRegistry() *Registry {
	return &Registry{
		entries: make(map[location.SourceID]*sourceEntry),
	}
}

// Register stores a copy of content under sourceID. Under a sourceID already registered it succeeds when the
// content is identical, and returns a [*KeyCollisionError] when it differs.
func (r *Registry) Register(sourceID location.SourceID, content []byte) error {
	// Before the lock, to hold it briefly.
	cloned := slices.Clone(content)
	lineOffsets := computeLineOffsets(cloned)
	runeOffsets := computeRuneOffsets(cloned)

	r.mu.Lock()
	defer r.mu.Unlock()

	if existing, ok := r.entries[sourceID]; ok {
		if bytes.Equal(existing.content, cloned) {
			return nil
		}
		return &KeyCollisionError{SourceID: sourceID}
	}

	r.entries[sourceID] = &sourceEntry{
		content:     cloned,
		lineOffsets: lineOffsets,
		runeOffsets: runeOffsets,
	}

	return nil
}

// ContentBySource returns a copy of the content registered under sourceID, or false when there is none.
func (r *Registry) ContentBySource(sourceID location.SourceID) ([]byte, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	entry, ok := r.entries[sourceID]
	if !ok {
		return nil, false
	}

	return slices.Clone(entry.content), true
}

// Content returns a copy of the content of the span's source, or false when it is not registered. It
// implements [diag.SourceProvider].
func (r *Registry) Content(span location.Span) ([]byte, bool) {
	return r.ContentBySource(span.Source)
}

// PositionAt converts a byte offset in source to a Position. The content's length is a valid offset, the end
// of the file. It returns the zero Position, which is not valid, when the source is not registered or the
// offset is out of range. An offset inside a rune has that rune's column.
func (r *Registry) PositionAt(source location.SourceID, byteOffset int) location.Position {
	r.mu.RLock()
	defer r.mu.RUnlock()

	entry, ok := r.entries[source]
	if !ok {
		return location.Position{}
	}

	if byteOffset < 0 || byteOffset > len(entry.content) {
		return location.Position{}
	}

	line := findLine(entry.lineOffsets, byteOffset)
	lineStart := entry.lineOffsets[line-1]

	column := columnFromByteOffset(entry.runeOffsets, lineStart, byteOffset, len(entry.content))

	return location.Position{Line: line, Column: column, Offset: byteOffset}
}

// LineStartByte returns the byte offset of the start of the given 1-based line. It returns false when the
// source is not registered or holds no such line.
func (r *Registry) LineStartByte(source location.SourceID, line int) (int, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	entry, ok := r.entries[source]
	if !ok {
		return 0, false
	}

	if line < 1 || line > len(entry.lineOffsets) {
		return 0, false
	}

	return entry.lineOffsets[line-1], true
}

// Keys returns a new slice of the registered source identifiers, sorted by their String form.
func (r *Registry) Keys() []location.SourceID {
	r.mu.RLock()
	keys := make([]location.SourceID, 0, len(r.entries))
	for k := range r.entries {
		keys = append(keys, k)
	}
	r.mu.RUnlock()

	slices.SortFunc(keys, func(a, b location.SourceID) int {
		return cmp.Compare(a.String(), b.String())
	})

	return keys
}

// Has reports whether sourceID is registered.
func (r *Registry) Has(sourceID location.SourceID) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()

	_, ok := r.entries[sourceID]
	return ok
}

func computeLineOffsets(content []byte) []int {
	offsets := []int{0}

	for i := 0; i < len(content); i++ {
		switch content[i] {
		case '\n':
			offsets = append(offsets, i+1)
		case '\r':
			if i+1 < len(content) && content[i+1] == '\n' {
				offsets = append(offsets, i+2)
				i++
			} else {
				offsets = append(offsets, i+1)
			}
		}
	}

	return offsets
}

func computeRuneOffsets(content []byte) []int {
	runeCount := utf8.RuneCount(content)
	offsets := make([]int, 0, runeCount)

	for i := 0; i < len(content); {
		offsets = append(offsets, i)
		_, size := utf8.DecodeRune(content[i:])
		// An invalid byte decodes with size 1.
		i += size
	}

	return offsets
}

// findLine returns the 1-based line that holds byteOffset, which must be in [0, len(content)].
func findLine(lineOffsets []int, byteOffset int) int {
	lo, hi := 0, len(lineOffsets)-1
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if lineOffsets[mid] <= byteOffset {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return lo + 1
}

func columnFromByteOffset(runeOffsets []int, lineStartByte, byteOffset, contentLen int) int {
	if byteOffset <= lineStartByte {
		return 1
	}

	lineStartRune := findRuneIndex(runeOffsets, lineStartByte)
	targetRune := findRuneIndex(runeOffsets, byteOffset)

	// The end of the content is past the last rune, not on it.
	if byteOffset >= contentLen && len(runeOffsets) > 0 {
		targetRune = len(runeOffsets)
	}

	return targetRune - lineStartRune + 1
}

// findRuneIndex returns the index of the rune that holds byteOffset.
func findRuneIndex(runeOffsets []int, byteOffset int) int {
	if len(runeOffsets) == 0 {
		return 0
	}

	lo, hi := 0, len(runeOffsets)-1
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if runeOffsets[mid] <= byteOffset {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return lo
}
