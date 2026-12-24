package format

import (
	"errors"

	"github.com/simon-lentz/yammm/diagnostic"
)

// ErrNotPreserved reports that formatting would have changed the source's tokens or comments. It is a defect
// in the formatter, never in the input.
var ErrNotPreserved = errors.New("format: output does not preserve the source")

// SyntaxError is [Source]'s error for a source that does not parse. Issue is the parser's first diagnostic
// for text the grammar does not match or an escape the language does not have, and it names no source. Its
// line and column are positions in the text Source was given. Its byte offset counts each CRLF and each lone
// CR of that text as one byte.
type SyntaxError struct {
	Issue diagnostic.Issue
}

func (e *SyntaxError) Error() string { return "parse failed: " + e.Issue.Message() }
