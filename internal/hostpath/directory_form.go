package hostpath

import (
	"errors"
	"io/fs"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
)

// ErrNotDirectory refuses a path whose last element must be a directory and is not. errors.Is matches it to
// syscall.ENOTDIR and never to fs.ErrNotExist. Windows' own ENOTDIR is ERROR_PATH_NOT_FOUND, which matches
// fs.ErrNotExist for a file that exists.
var ErrNotDirectory error = notDirectory{}

type notDirectory struct{}

func (notDirectory) Error() string { return "not a directory" }

func (notDirectory) Is(target error) bool { return target == syscall.ENOTDIR }

// RefusedWrite judges a write to p when p names a directory ([NamesDirectory]), and returns nil for any other
// p. It returns [ErrNotDirectory] when p's element is a file, lies under one, or would be created as one in
// an existing directory. It returns syscall.ELOOP for a chain of links the kernel refuses, and otherwise the
// host's own error. Windows renames onto "f\" as onto "f", so a writer cannot leave this to the rename.
func RefusedWrite(p string) error {
	return refusedWriteIn(hostLookups{}, p)
}

// refusedWriteIn is [RefusedWrite] over l. The kernel answers ELOOP to a stat of a chain longer than
// maxLinkHops, so only a tree rewritten meanwhile reaches that bound.
func refusedWriteIn(l Lookups, p string) error {
	if !NamesDirectory(p) {
		return nil
	}
	element := directoryElement(p)
	for hops := 0; ; hops++ {
		info, err := l.Stat(element)
		switch {
		case err == nil && !info.IsDir(), unixNotDirectory(err):
			return ErrNotDirectory
		case err == nil:
			return nil
		case kernelLoop(err):
			return syscall.ELOOP
		case !errors.Is(err, fs.ErrNotExist):
			return bareErr(err)
		}
		next, link := danglingHop(l, element)
		if !link {
			if runtime.GOOS == "windows" && loopUnder(l, element) {
				return syscall.ELOOP
			}
			return absentElement(l, element, err)
		}
		if hops == maxLinkHops {
			return errTooManyLinks
		}
		element = directoryElement(next)
	}
}

// absentElement judges an element that does not exist, and is no link, by the first element above it that
// exists. err is the element's own stat failure, which refuses a write under a missing directory.
func absentElement(l Lookups, element string, err error) error {
	parent := Parent(element)
	for dir := parent; ; {
		info, serr := l.Stat(dir)
		switch {
		case serr == nil && !info.IsDir(), serr == nil && dir == parent:
			return ErrNotDirectory
		case serr == nil:
			return bareErr(err)
		}
		up := Parent(dir)
		if up == dir {
			return bareErr(err)
		}
		dir = up
	}
}

// directoryElement returns p without the trailing separators and dot elements that put it in directory form.
// A root is kept whole.
func directoryElement(p string) string {
	vol := filepath.VolumeName(p)
	rest := p[len(vol):]
	for {
		trimmed := strings.TrimRightFunc(rest, isSeparator)
		switch trimmed {
		case "":
			return vol + rest[:min(len(rest), 1)]
		case ".":
			return vol + trimmed
		}
		i := strings.LastIndexFunc(trimmed, isSeparator)
		if trimmed[i+1:] != "." {
			return vol + trimmed
		}
		rest = trimmed[:i+1]
	}
}

func isSeparator(r rune) bool { return r == '/' || r == filepath.Separator }

// unixNotDirectory reports whether a stat failed with Unix's ENOTDIR. Windows' ENOTDIR also matches
// fs.ErrNotExist, so it says only that the path is missing.
func unixNotDirectory(err error) bool {
	return errors.Is(err, syscall.ENOTDIR) && !errors.Is(err, fs.ErrNotExist)
}

// bareErr returns the error a path error wraps, so a caller names the path as it was given.
func bareErr(err error) error {
	if pe, ok := errors.AsType[*fs.PathError](err); ok {
		return pe.Err
	}
	return err
}
