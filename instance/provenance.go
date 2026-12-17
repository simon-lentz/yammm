package instance

import (
	"github.com/simon-lentz/yammm/instance/path"
	"github.com/simon-lentz/yammm/location"
)

// Provenance records where an instance came from: its source's name, its path within the source, and its span
// in the source text when the reader knows one. A Provenance is a handle, and every method is safe on the
// zero one.
type Provenance struct{ *provenanceState }

// IsZero reports whether the handle names no record.
func (p Provenance) IsZero() bool { return p.provenanceState == nil }

type provenanceState struct {
	sourceName string
	path       path.Path
	span       location.Span
}

// NewProvenance records a source name, the instance's path within the source, kept as given, and a span,
// which may be zero.
func NewProvenance(sourceName string, p path.Path, span location.Span) Provenance {
	return Provenance{&provenanceState{
		sourceName: sourceName,
		path:       p,
		span:       span,
	}}
}

// SourceName returns the name of the source, such as a file name, and "" for the zero Provenance.
func (p Provenance) SourceName() string {
	if p.IsZero() {
		return ""
	}
	return p.sourceName
}

// Path returns the path as it was recorded, and [path.Root] for the zero Provenance.
func (p Provenance) Path() path.Path {
	if p.IsZero() {
		return path.Root
	}
	return p.path
}

// Span returns the instance's span in the source, zero when none is known.
func (p Provenance) Span() location.Span {
	if p.IsZero() {
		return location.Span{}
	}
	return p.span
}
