//go:build windows

package hostpath

import (
	"errors"

	"golang.org/x/sys/windows"
)

// NameTooLong reports whether a lookup failed because a name in the path is
// longer than the host allows. Windows answers an element or a path past its
// limits ERROR_FILENAME_EXCED_RANGE, and an element it cannot name at all
// ERROR_INVALID_NAME. Such a path names no file.
func NameTooLong(err error) bool {
	return errors.Is(err, windows.ERROR_FILENAME_EXCED_RANGE) || errors.Is(err, windows.ERROR_INVALID_NAME)
}
