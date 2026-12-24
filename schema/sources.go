package schema

import (
	"cmp"
	"iter"
	"maps"
	"slices"
	"sync"

	"github.com/simon-lentz/yammm/location"
)

// Sources is what one load read: the content of its schema sources, for diagnostic rendering, how it reached
// each, and its module root. Every schema of a load has the same Sources, and [WithSourcesTo] gives them for a
// load that fails. They are safe for concurrent use, also while the load runs. The zero Sources holds none.
type Sources struct{ *sourcesState }

// IsZero reports whether the handle names no record.
func (s Sources) IsZero() bool { return s.sourcesState == nil }

type sourcesState struct {
	// mu guards every field: a caller that [WithSourcesTo] served can read them while the load writes them.
	mu         sync.RWMutex
	content    map[location.SourceID][]byte
	moduleRoot string
	reads      map[location.SourceID]SourceRead
}

func newSources() Sources {
	return Sources{&sourcesState{content: make(map[location.SourceID][]byte), reads: make(map[location.SourceID]SourceRead)}}
}

func (s *sourcesState) hold(id location.SourceID, content []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.content[id] = slices.Clone(content)
}

func (s *sourcesState) setModuleRoot(root string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.moduleRoot = root
}

func (s *sourcesState) setRead(id location.SourceID, read SourceRead) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reads[id] = read
}

func (s Sources) ContentBySource(id location.SourceID) ([]byte, bool) {
	if s.IsZero() {
		return nil, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	content, ok := s.content[id]
	return slices.Clone(content), ok
}

// Content returns the content of the span's source. It implements diagnostic.SourceProvider.
func (s Sources) Content(span location.Span) ([]byte, bool) {
	return s.ContentBySource(span.Source)
}

// SourceIDs returns every source ID, sorted by SourceID.String().
func (s Sources) SourceIDs() []location.SourceID {
	if s.IsZero() {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return slices.SortedFunc(maps.Keys(s.content), bySourceText)
}

// ModuleRoot returns the canonical root the load resolved module-style imports against. Under
// [WithSyntheticRoot] it is the synthetic root. It is "" when no root was in play, for [LoadString] and for a
// [LoadSourcesWithEntry] given no root, and for a load that failed before it had one.
func (s Sources) ModuleRoot() string {
	if s.IsZero() {
		return ""
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.moduleRoot
}

// SourceRead is how a load reached one source.
type SourceRead struct {
	// HostPath is the host path of a source the load parsed. It is "" for a source the load did not parse, and
	// for one that has no host path.
	HostPath string

	// ImportHostPaths holds each host path an import named the source by, in the order the load met them.
	ImportHostPaths []string
}

// Reads returns each source the load parsed or an import resolved to, sorted by SourceID.String(). A source
// whose file the load did not find is among them.
func (s Sources) Reads() iter.Seq2[location.SourceID, SourceRead] {
	return func(yield func(location.SourceID, SourceRead) bool) {
		if s.IsZero() {
			return
		}
		s.mu.RLock()
		reads := maps.Clone(s.reads)
		s.mu.RUnlock()
		for _, id := range slices.SortedFunc(maps.Keys(reads), bySourceText) {
			read := reads[id]
			read.ImportHostPaths = slices.Clone(read.ImportHostPaths)
			if !yield(id, read) {
				return
			}
		}
	}
}

func bySourceText(a, b location.SourceID) int { return cmp.Compare(a.String(), b.String()) }
