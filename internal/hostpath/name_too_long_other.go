//go:build !windows

package hostpath

import (
	"errors"
	"syscall"
)

// NameTooLong reports whether a lookup failed because a name in the path is
// longer than the host allows: ENAMETOOLONG. Such a path names no file.
func NameTooLong(err error) bool {
	return errors.Is(err, syscall.ENAMETOOLONG)
}
