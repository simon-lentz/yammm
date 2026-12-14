package diag

import "github.com/simon-lentz/yammm/location"

// RelatedInfo is another place a diagnostic names, such as a previous
// definition. It is placed as an [Issue] is.
type RelatedInfo struct {
	// Span is the related source location, zero when there is none.
	Span location.Span

	// SourceName labels the related instance's data source, empty when there is
	// none.
	SourceName string

	// Path is the related instance's path, empty when there is none.
	Path string

	// Message provides context about why this location is related.
	Message string
}
