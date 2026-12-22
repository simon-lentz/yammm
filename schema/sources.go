package schema

import (
	"cmp"
	"iter"
	"maps"
	"slices"

	"github.com/simon-lentz/yammm/internal/source"
	"github.com/simon-lentz/yammm/location"
)

// Sources is what one load read: the content of its schema sources, for diagnostic rendering, how it reached
// each, and its module root. Every schema of a load has the same Sources, and [WithSourcesTo] gives them for a
// load that fails. The zero Sources holds none.
type Sources struct{ *sourcesState }

// IsZero reports whether the handle names no record.
func (s Sources) IsZero() bool { return s.sourcesState == nil }

type sourcesState struct {
	registry   *source.Registry
	moduleRoot string
	reads      map[location.SourceID]SourceRead
}

func newSources() Sources {
	return Sources{&sourcesState{registry: source.NewRegistry(), reads: make(map[location.SourceID]SourceRead)}}
}

func (s Sources) ContentBySource(id location.SourceID) ([]byte, bool) {
	if s.IsZero() {
		return nil, false
	}
	return s.registry.ContentBySource(id)
}

// Content returns the content of the span's source. It implements diagnostic.SourceProvider.
func (s Sources) Content(span location.Span) ([]byte, bool) {
	if s.IsZero() {
		return nil, false
	}
	return s.registry.Content(span)
}

// SourceIDs returns every source ID, sorted by SourceID.String().
func (s Sources) SourceIDs() []location.SourceID {
	if s.IsZero() {
		return nil
	}
	return s.registry.Keys()
}

// ModuleRoot returns the canonical root the load resolved module-style imports against. Under
// [WithSyntheticRoot] it is the synthetic root. It is "" when no root was in play, for [LoadString] and for a
// [LoadSourcesWithEntry] given no root, and for a load that failed before it had one.
func (s Sources) ModuleRoot() string {
	if s.IsZero() {
		return ""
	}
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
		byText := func(a, b location.SourceID) int { return cmp.Compare(a.String(), b.String()) }
		for _, id := range slices.SortedFunc(maps.Keys(s.reads), byText) {
			read := s.reads[id]
			read.ImportHostPaths = slices.Clone(read.ImportHostPaths)
			if !yield(id, read) {
				return
			}
		}
	}
}
