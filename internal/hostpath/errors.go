package hostpath

import (
	"errors"
	"fmt"
	"syscall"
)

// ErrEmptyPath refuses an empty path, for which filepath.Abs would name the working directory. The public
// name is location.ErrEmptyPath, with the same text.
var ErrEmptyPath = errors.New("location: path is empty")

// ErrInvalidUTF8Path refuses a path that is not valid UTF-8 once its ".." elements are taken on the text, or
// that resolves to one. The public name is location.ErrInvalidUTF8Path, with the same text.
var ErrInvalidUTF8Path = errors.New("location: path is not valid UTF-8")

// ErrNotDirectory refuses a path whose last element must be a directory and is not. errors.Is matches it to
// syscall.ENOTDIR and never to fs.ErrNotExist. Windows' own ENOTDIR is ERROR_PATH_NOT_FOUND, which matches
// fs.ErrNotExist for a file that exists.
var ErrNotDirectory error = notDirectory{}

type notDirectory struct{}

func (notDirectory) Error() string { return "not a directory" }

func (notDirectory) Is(target error) bool { return target == syscall.ENOTDIR }

// ErrNotRegularFile is what [OpenRegular] returns for anything but a regular file.
var ErrNotRegularFile = errors.New("not a regular file")

// UTF8Error is [Resolve]'s refusal of a path that is not valid UTF-8, or that resolves to one that is not. It
// quotes each path, where an *fs.PathError writes the invalid bytes bare, and it matches
// [ErrInvalidUTF8Path].
type UTF8Error struct {
	Path string // the path Resolve was given
	Host string // the host path it resolves to, when only that is not UTF-8
}

func (e *UTF8Error) Error() string { return fmt.Sprintf("resolve %q: %v", e.Path, e.Cause()) }

// Cause is the refusal without the path Resolve was given, for a message that names that path itself.
func (e *UTF8Error) Cause() error {
	if e.Host != "" {
		return fmt.Errorf("%w: it resolves to %q", ErrInvalidUTF8Path, e.Host)
	}
	return ErrInvalidUTF8Path
}

func (e *UTF8Error) Unwrap() error { return ErrInvalidUTF8Path }
