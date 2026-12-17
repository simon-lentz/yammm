package schema

import (
	"github.com/simon-lentz/yammm/location"
)

// Import is an import declaration in a schema.
type Import struct{ *importState }

// IsZero reports whether the handle names no record.
func (i Import) IsZero() bool { return i.importState == nil }

type importState struct {
	path             string
	alias            string
	resolvedSourceID location.SourceID
	schema           Schema
	span             location.Span
}

func newImport(path, alias string, resolvedSourceID location.SourceID, span location.Span) Import {
	return Import{&importState{
		path:             path,
		alias:            alias,
		resolvedSourceID: resolvedSourceID,
		span:             span,
	}}
}

// Path returns the import path as written in the schema.
func (i Import) Path() string {
	return i.path
}

// Alias returns the import's alias, written or derived from its path.
func (i Import) Alias() string {
	return i.alias
}

func (i Import) ResolvedSourceID() location.SourceID {
	return i.resolvedSourceID
}

// Schema returns the resolved schema. An Import read from a loaded schema never answers zero here.
func (i Import) Schema() Schema {
	return i.schema
}

func (i Import) Span() location.Span {
	return i.span
}

// setSchema is called once, before the Import is observable.
func (i Import) setSchema(s Schema) {
	i.schema = s
}
