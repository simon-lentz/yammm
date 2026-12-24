package module

import (
	"errors"
	"fmt"
)

// ErrKeyAboveRoot is what [SyntheticImportKey] wraps when an import's key leaves the root: a wider root may
// hold it.
var ErrKeyAboveRoot = errors.New("above the synthetic root")

// ErrDirectoryKey is what [DirectoryKeyError] wraps.
var ErrDirectoryKey = errors.New("names a directory, not a file")

// MalformedMarkerError reports a marker that breaks the package doc's marker rule.
type MalformedMarkerError struct {
	Path string
	// Line is the 1-based line that breaks the rule, or 0 when the file as a whole does.
	Line   int
	Reason string
}

func (e *MalformedMarkerError) Error() string {
	if e.Line > 0 {
		return fmt.Sprintf("malformed module root marker %s: line %d: %s", e.Path, e.Line, e.Reason)
	}
	return fmt.Sprintf("malformed module root marker %s: %s", e.Path, e.Reason)
}
