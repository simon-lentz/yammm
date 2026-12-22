// Package source stores schema sources by [location.SourceID] and converts byte offsets to positions.
//
// A line ends at LF, at CR LF, or at a bare CR. A column counts runes from the line's start, and is 1-based;
// a tab counts as one.
//
// [Registry] is a diagnostic.SourceProvider, and every method is safe for concurrent use.
package source
