package hostpath

import (
	"os"
	"path/filepath"
	"strconv"
	"syscall"
)

// procfsEntries is whether /dev/fd is a procfs table, whose entries are named in one decimal form alone.
const procfsEntries = true

// procSuperMagic is PROC_SUPER_MAGIC, procfs's statfs type (linux/magic.h).
const procSuperMagic = 0x9fa0

// procDescriptorTable reports whether dir, as the kernel reaches it, is a descriptor table on procfs. Each
// entry is a link whose target names the file held, or no file for a pipe or a socket.
func procDescriptorTable(dir string) bool {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil || st.Type != procSuperMagic {
		return false
	}
	resolved, err := filepath.EvalSymlinks(dir)
	return err == nil && filepath.Base(resolved) == "fd"
}

// DescriptorName returns the name of the file descriptor fd holds, as procfs gives it. It reports false for a
// pipe or a socket, whose entry names no path.
func DescriptorName(fd int) (string, bool) {
	p, err := os.Readlink("/proc/self/fd/" + strconv.Itoa(fd))
	return p, err == nil && filepath.IsAbs(p)
}

// ownDescriptorTable reports whether dir is the process's own descriptor table: the one /dev/fd reaches, or
// that of one of its threads, /proc/<pid>/task/<tid>/fd. Go's threads share the process's one table.
func ownDescriptorTable(dir string) bool {
	if sameFile(dir, "/dev/fd") {
		return true
	}
	if !procDescriptorTable(dir) {
		return false
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return false
	}
	task := filepath.Dir(filepath.Dir(resolved))
	return filepath.Base(task) == "task" && sameFile(filepath.Dir(task), "/proc/self")
}
