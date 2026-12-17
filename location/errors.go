package location

import (
	"errors"

	"github.com/simon-lentz/yammm/internal/hostpath"
)

// ErrEmptySourceID is returned by [NewSourceID] for an empty name.
var ErrEmptySourceID = errors.New("location: synthetic source ID cannot be empty")

// ErrAbsolutePathSourceID is returned by [NewSourceID] for a name that starts as an absolute path does on
// some host, which would collide with a file-backed identity. A scheme prefix, such as test://, or a relative
// name keeps clear of it. schema/gogen.Marshal returns it wrapped, and a load under schema.WithSyntheticRoot
// reports it as an E_LOAD_IO_FAILURE that errors.Is cannot match.
var ErrAbsolutePathSourceID = errors.New("location: synthetic source ID looks like absolute file path")

// ErrUnprintableSourceID is returned by [NewSourceID] for a name that holds a character [strconv.IsPrint]
// refuses, which would let two identities read alike. schema/gogen.Marshal returns it wrapped.
var ErrUnprintableSourceID = errors.New("location: synthetic source ID holds a character that does not print")

// ErrEmptyPath is returned by [SourceIDFromPath] and [ResolveSourcePath] for an empty path, which
// filepath.Abs would read as the working directory.
var ErrEmptyPath = hostpath.ErrEmptyPath

// ErrInvalidUTF8Path is returned by [SourceIDFromPath], [ResolveSourcePath] and [NewSourceID] for text that
// is not valid UTF-8, which encoding/json would merge with other names. A path is judged after its ".."
// elements are evaluated and again once resolved. A schema load reports it as an E_LOAD_IO_FAILURE that
// errors.Is cannot match.
var ErrInvalidUTF8Path = hostpath.ErrInvalidUTF8Path
