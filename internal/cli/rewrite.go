package cli

import (
	"errors"
	"io/fs"
	"os"
	"syscall"

	"github.com/simon-lentz/yammm/internal/hostpath"
)

var errStreamRewrite = errors.New("names a stream, which a write continues instead of replacing the file the command read; name the file instead")

// CheckRewrite refuses a write to the file read when [WriteFile] would write through write, a descriptor
// path, a FIFO or a device. Such a write continues the stream, so the file would hold the new document after
// or over the one read. Call it before reading read, so that a refused stream keeps its bytes. Any other
// failure is left to the read and the write.
func CheckRewrite(write, read string) error {
	t, ok := writtenThrough(write)
	if !ok || (write != read && !sameFile(t, read)) {
		return nil
	}
	return &fs.PathError{Op: "rewrite", Path: operandName(write), Err: errStreamRewrite}
}

// writtenThrough returns the target of a write to path that goes through a descriptor path, a FIFO or a
// device. It reports false for a path [WriteFile] replaces or refuses.
func writtenThrough(path string) (writeTarget, bool) {
	t, err := resolveWriteTarget(path)
	if err != nil {
		return writeTarget{}, false
	}
	t.close()
	return t, t.through
}

// sameFile reports whether t, a target written through, and read, as [ReadFile] reads it, are one file.
func sameFile(t writeTarget, read string) bool {
	wi, ok := targetInfo(t)
	if !ok {
		return false
	}
	host, err := HostPath(read)
	if err != nil {
		return false
	}
	ri, ok := streamInfo(host)
	return ok && os.SameFile(wi, ri)
}

func targetInfo(t writeTarget) (fs.FileInfo, bool) {
	if t.ownFD {
		return descriptorInfo(t.fd)
	}
	return streamInfo(t.path)
}

// streamInfo returns the info of the file host reaches, without blocking on a FIFO. On darwin a stat of
// /dev/fd/N answers for the descriptor device and an open of it can be refused, so a descriptor is judged by
// itself.
func streamInfo(host string) (fs.FileInfo, bool) {
	if n, ok := hostpath.DescriptorNumber(host); ok {
		return descriptorInfo(n)
	}
	f, err := os.OpenFile(host, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	info, err := f.Stat()
	return info, err == nil
}
