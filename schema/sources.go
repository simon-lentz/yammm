package schema

import (
	"github.com/simon-lentz/yammm/location"
)

// sourceRegistry is the part of *source.Registry a [Sources] reads.
type sourceRegistry interface {
	ContentBySource(id location.SourceID) ([]byte, bool)
	Content(span location.Span) ([]byte, bool)
	// Keys returns every registered source ID, sorted by SourceID.String(), in a
	// slice the caller owns.
	Keys() []location.SourceID
}

// Sources provides read-only access to schema source content, for diagnostic rendering. The zero Sources
// holds none.
type Sources struct{ *sourcesState }

// IsZero reports whether the handle names no record.
func (s Sources) IsZero() bool { return s.sourcesState == nil }

type sourcesState struct {
	registry sourceRegistry
}

func newSources(registry sourceRegistry) Sources {
	if registry == nil {
		return Sources{}
	}
	return Sources{&sourcesState{registry: registry}}
}

func (s Sources) ContentBySource(id location.SourceID) ([]byte, bool) {
	if s.IsZero() {
		return nil, false
	}
	return s.registry.ContentBySource(id)
}

// Content returns the content of the span's source. It implements diag.SourceProvider.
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
