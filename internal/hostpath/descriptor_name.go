//go:build darwin || linux

package hostpath

import (
	"io/fs"
	"os"
	"syscall"
)

// DescriptorName returns a name of the file descriptor fd holds, as the host reports it. It reports false
// when no name reaches the file the descriptor holds.
func DescriptorName(fd int) (string, bool) {
	name, ok := rawDescriptorName(fd)
	if !ok {
		return "", false
	}
	named, err := os.Stat(name)
	if err != nil {
		return "", false
	}
	held, ok := heldInfo(fd)
	if !ok || !os.SameFile(named, held) {
		return "", false
	}
	return name, true
}

// heldInfo returns the stat of the file descriptor fd holds. It stats a duplicate, since closing an
// [os.File] made from fd would close fd.
func heldInfo(fd int) (fs.FileInfo, bool) {
	d, err := syscall.Dup(fd)
	if err != nil {
		return nil, false
	}
	f := os.NewFile(uintptr(d), "")
	defer f.Close()
	info, err := f.Stat()
	return info, err == nil
}
