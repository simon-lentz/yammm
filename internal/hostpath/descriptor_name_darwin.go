package hostpath

import (
	"bytes"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// rawDescriptorName returns the name fcntl(F_GETPATH) gives for the file descriptor fd holds: the name the
// file was last reached by, which can be another of its hard links or a name since removed.
func rawDescriptorName(fd int) (string, bool) {
	buf := make([]byte, darwinPathMax)
	_, _, errno := syscallSyscall(libcFcntlTrampolineAddr, uintptr(fd), unix.F_GETPATH, uintptr(unsafe.Pointer(&buf[0])))
	if errno != 0 {
		return "", false
	}
	end := bytes.IndexByte(buf, 0)
	if end <= 0 {
		return "", false
	}
	return string(buf[:end]), true
}

// syscallSyscall calls a libSystem function that reports failure by returning -1, as
// golang.org/x/sys/unix reaches it.
//
//go:linkname syscallSyscall syscall.syscall
func syscallSyscall(fn, a1, a2, a3 uintptr) (r1, r2 uintptr, err syscall.Errno)

// libcFcntlTrampolineAddr is the address of the assembly trampoline that jumps to libSystem's fcntl.
var libcFcntlTrampolineAddr uintptr

//go:cgo_import_dynamic libc_fcntl fcntl "/usr/lib/libSystem.B.dylib"
