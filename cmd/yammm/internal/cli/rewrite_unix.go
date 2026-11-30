//go:build unix

package cli

import (
	"io/fs"
	"os"
	"strconv"
	"syscall"
)

// descriptorInfo returns the info of the file descriptor n holds, through a
// duplicate, so closing it leaves n open.
func descriptorInfo(n int) (fs.FileInfo, bool) {
	d, err := syscall.Dup(n)
	if err != nil {
		return nil, false
	}
	f := os.NewFile(uintptr(d), "") //nolint:gosec // Dup returns a non-negative descriptor or an error
	defer f.Close()
	info, err := f.Stat()
	return info, err == nil
}

// dupDescriptor returns a duplicate of descriptor n, which shares n's file
// description and so its offset.
func dupDescriptor(n int) (*os.File, error) {
	d, err := syscall.Dup(n)
	if err != nil {
		return nil, &fs.PathError{Op: "dup", Path: "/dev/fd/" + strconv.Itoa(n), Err: err}
	}
	return os.NewFile(uintptr(d), "/dev/fd/"+strconv.Itoa(n)), nil //nolint:gosec // Dup returns a non-negative descriptor or an error
}
