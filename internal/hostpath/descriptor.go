package hostpath

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
)

// Descriptor reports whether path names /dev/stdin, /dev/stdout, /dev/stderr or /dev/fd/N. It judges the
// directory that holds path as the kernel reaches it, so a link to /dev is seen. On Linux every descriptor
// table procfs holds counts as /dev/fd.
func Descriptor(path string) bool {
	_, ok := descriptorName(path)
	return ok
}

// descriptorName returns the name of a [Descriptor] path, spelled from the directory that judged it: /dev/ or
// /dev/fd/ and its base name. An entry of another process's procfs table keeps its spelling.
func descriptorName(path string) (string, bool) {
	// Windows reads "/dev" as a directory of the current drive.
	if runtime.GOOS == "windows" {
		return "", false
	}
	dir := Parent(path)
	base := filepath.Base(path)
	if base == "stdin" || base == "stdout" || base == "stderr" {
		return "/dev/" + base, sameFile(dir, "/dev")
	}
	_, n, ok := descriptorDigits(base)
	switch {
	case !ok:
		return "", false
	case sameFile(dir, "/dev/fd"):
		return "/dev/fd/" + n, true
	case procDescriptorTable(dir):
		return path, true
	}
	return "", false
}

// descriptorDigits returns the number a descriptor table's entry name states, and that number in decimal.
// darwin's fdesc reads "00" as descriptor 0, and procfs names each entry in one form alone.
func descriptorDigits(base string) (int, string, bool) {
	if base == "" || strings.Trim(base, "0123456789") != "" {
		return 0, "", false
	}
	n, err := strconv.Atoi(base)
	if err != nil {
		return 0, "", false
	}
	canonical := strconv.Itoa(n)
	return n, canonical, canonical == base || !procfsEntries
}

// inDescriptorTable reports whether p, a speller's answer, is a descriptor path or lies under a descriptor
// table. Such an answer is no spelling: darwin's realpath gives a name there that may reach no file or
// another one.
func inDescriptorTable(p string) bool {
	if runtime.GOOS == "windows" || !strings.HasPrefix(p, "/dev/") && !strings.HasPrefix(p, "/proc/") {
		return false
	}
	for dir := p; ; {
		if Descriptor(dir) || sameFile(dir, "/dev/fd") || procDescriptorTable(dir) {
			return true
		}
		up := Parent(dir)
		if up == dir {
			return false
		}
		dir = up
	}
}

// reachesDescriptor reports whether the chain of symbolic links at p reaches a descriptor path. The host's
// name for that descriptor's file may reach no file or another one, so only p is sure to reach it.
func reachesDescriptor(p string) bool {
	if runtime.GOOS == "windows" {
		return false
	}
	w, err := WalkLinks(p)
	if err != nil {
		return false
	}
	defer w.Close()
	for {
		info, err := w.Lstat()
		if err != nil || info.Mode()&fs.ModeSymlink == 0 {
			return false
		}
		if w.Follow() != nil {
			return false
		}
		if _, _, ok := w.Descriptor(); ok {
			return true
		}
	}
}

// DescriptorNumber returns the number of the process's own descriptor that path names: 0, 1 and 2 for
// /dev/stdin, /dev/stdout and /dev/stderr, and N for /dev/fd/N. A table of one of the process's threads names
// the process's own descriptors, and a table of another process names none.
func DescriptorNumber(path string) (int, bool) {
	if runtime.GOOS == "windows" {
		return 0, false
	}
	dir := Parent(path)
	switch base := filepath.Base(path); base {
	case "stdin", "stdout", "stderr":
		return slices.Index([]string{"stdin", "stdout", "stderr"}, base), sameFile(dir, "/dev")
	default:
		n, _, ok := descriptorDigits(base)
		return n, ok && ownDescriptorTable(dir)
	}
}

// tableName returns /dev/fd for the table /dev/fd reaches, and dir as typed for any other procfs table. A
// missing entry is so named as an existing one is, never by a process ID.
func tableName(dir string) (string, bool) {
	switch {
	case sameFile(dir, "/dev/fd"):
		return "/dev/fd", true
	case procDescriptorTable(dir):
		return dir, true
	}
	return "", false
}

// sameFile reports whether a and b both stat and name one file.
func sameFile(a, b string) bool {
	ai, err := os.Stat(a)
	if err != nil {
		return false
	}
	bi, err := os.Stat(b)
	return err == nil && os.SameFile(ai, bi)
}
