package location

import (
	"errors"

	"github.com/simon-lentz/yammm/internal/hostpath"
)

// Sentinel errors for programmatic error handling.
//
// These errors enable callers to distinguish between different failure modes
// using errors.Is(). Error messages may include additional context (e.g., the
// offending path), but the sentinel error is always the root cause and can be
// matched with errors.Is().
//
// Example usage:
//
//	_, err := location.SourceIDFromPath("")
//	if errors.Is(err, location.ErrEmptyPath) {
//	    // Handle a caller that never set the file name
//	}

// ErrEmptySourceID is returned when a synthetic source ID is empty.
//
// Returned by: NewSourceID.
var ErrEmptySourceID = errors.New("location: synthetic source ID cannot be empty")

// ErrAbsolutePathSourceID is returned when a synthetic source ID resembles
// an absolute file path (Unix "/path", Windows "C:/path", or UNC "//server").
//
// Synthetic source IDs that look like absolute paths would collide with
// file-backed SourceIDs, violating the String() injectivity invariant.
// A scheme prefix (e.g., test://, inline:, embedded://) or a relative name such
// as "<stdin>" keeps a synthetic source ID clear of them; a source key under a
// synthetic root is a relative path.
//
// Returned by: NewSourceID. schema/gogen.Marshal returns it wrapped for a
// source whose embedded key looks absolute as given or once cleaned and in NFC. A load under schema.WithSyntheticRoot reports such
// a source key as a Fatal E_LOAD_IO_FAILURE carrying the error's text, so
// errors.Is cannot match it there.
var ErrAbsolutePathSourceID = errors.New("location: synthetic source ID looks like absolute file path")

// ErrUnprintableSourceID is returned when a synthetic source ID holds a
// character that does not print: one strconv.IsPrint refuses, so a control
// character, a bidi or other format character, a space past ASCII, a line or
// paragraph separator, a private-use or unassigned code point. Such a character would let two identities read alike.
//
// Returned by: NewSourceID. schema/gogen.Marshal returns it wrapped.
var ErrUnprintableSourceID = errors.New("location: synthetic source ID holds a character that does not print")

// ErrEmptyPath is returned when a file-backed path is empty.
//
// An empty path is a caller that never set the file name. Without this rule it
// would name the working directory, because filepath.Abs("") does, and a
// directory would get a valid-looking identity for a file that was never named.
//
// Returned by: SourceIDFromPath and ResolveSourcePath, and returned wrapped by
// the yammm command's operand checks.
var ErrEmptyPath = hostpath.ErrEmptyPath

// ErrInvalidUTF8Path is returned for a path that is not valid UTF-8 once a
// ".." in it is evaluated on its text, or that resolves to one through the
// working directory, a name on disk or a dangling link's target. A ".." that
// cancels an invalid element leaves a valid path, the one a writer writes.
//
// An identity is text that reaches JSON wires — a diagnostic under --json,
// and a .ys document's provenance source_name — and encoding/json writes
// an invalid byte as U+FFFD, which merges two names into one.
//
// Returned by: SourceIDFromPath, ResolveSourcePath and NewSourceID. A caller
// that returns it wraps it, as the language server's configuration check
// does, and the CLI's source
// operand check wraps it in its own refusal. A schema load reports it as a Fatal
// E_LOAD_IO_FAILURE for the entry path, an explicit module root, a LoadString
// source name, a LoadSourcesWithEntry source key, and an import read from disk
// whose file resolves to such a path, at the import's declaration, so
// errors.Is cannot match it in a load.
var ErrInvalidUTF8Path = hostpath.ErrInvalidUTF8Path
