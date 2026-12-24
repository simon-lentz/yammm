package module

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/internal/hostpath"
)

// Marker is the name of the file that marks its directory as a module root.
const Marker = "yammm.mod"

// maxMarkerSize bounds the read of a marker, since the walk reads a file before any sandbox exists.
const maxMarkerSize = 64 << 10

const utf8BOM = "\ufeff"

// ResolveRoot returns the module root for a load of the schema at entry, and its origin. The root is configured
// when that is not empty ([diagnostic.ModuleRootExplicit]), else the nearest ancestor of entry's directory
// that holds a [Marker] ([diagnostic.ModuleRootDiscovered]), else that directory
// ([diagnostic.ModuleRootDefault]). An error is [FindRoot]'s.
func ResolveRoot(configured, entry string) (root, origin string, err error) {
	if configured != "" {
		return configured, diagnostic.ModuleRootExplicit, nil
	}
	dir := filepath.Dir(entry)
	switch discovered, found, err := FindRoot(dir); {
	case err != nil:
		return "", "", err
	case found:
		return discovered, diagnostic.ModuleRootDiscovered, nil
	}
	return dir, diagnostic.ModuleRootDefault, nil
}

// FindRoot walks from dir, a directory, to the filesystem root, and returns the canonical directory holding the
// nearest [Marker], or false when no ancestor holds one. It errs when the resolver refuses dir, when a marker
// is malformed or cannot be read, and when a look for one fails other than as absent. The walk runs on the
// resolved chain, so a marker beside a symbolic link is not seen: pass the directory of the file's resolved
// host path.
func FindRoot(dir string) (string, bool, error) {
	canonical, err := hostpath.Resolve(dir)
	if err != nil {
		return "", false, fmt.Errorf("canonicalize %q: %w", dir, err)
	}

	for current := canonical; ; {
		marker := filepath.Join(current, Marker)
		switch ok, err := checkMarker(marker); {
		case err != nil:
			return "", false, err
		case ok:
			return current, true, nil
		}

		parent := filepath.Dir(current)
		if parent == current {
			return "", false, nil
		}
		current = parent
	}
}

// checkMarker reports whether path is a well-formed marker, with no error when nothing is there.
func checkMarker(path string) (bool, error) {
	// os.Stat reports a dangling symlink as absent, which would silently skip a marker.
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("stat module root marker %q: %w", path, err)
	}

	if info.Mode()&os.ModeSymlink != 0 {
		info, err = os.Stat(path)
		if err != nil {
			return false, &MalformedMarkerError{
				Path:   path,
				Reason: "symlink does not resolve to a readable file",
			}
		}
	}

	if info.IsDir() {
		return false, &MalformedMarkerError{
			Path:   path,
			Reason: "is a directory, not a marker file",
		}
	}

	content, err := readBounded(path, maxMarkerSize)
	if err != nil {
		if _, ok := errors.AsType[*MalformedMarkerError](err); ok {
			return false, err
		}
		return false, fmt.Errorf("read module root marker %q: %w", path, err)
	}

	if err := checkMarkerContent(path, content); err != nil {
		return false, err
	}
	return true, nil
}

func readBounded(path string, limit int64) ([]byte, error) {
	f, err := hostpath.OpenRegular(
		func(flag int) (*os.File, error) { return os.OpenFile(path, flag, 0) },
		func() (os.FileInfo, error) { return os.Stat(path) })
	if err != nil {
		if errors.Is(err, hostpath.ErrNotRegularFile) {
			return nil, &MalformedMarkerError{Path: path, Reason: "is not a regular file"}
		}
		return nil, fmt.Errorf("open %q: %w", path, err)
	}
	defer f.Close()

	content, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, fmt.Errorf("%q: %w", path, err)
	}
	if int64(len(content)) > limit {
		return nil, &MalformedMarkerError{
			Path:   path,
			Reason: fmt.Sprintf("larger than %d bytes; a marker holds blank lines and comment lines only", limit),
		}
	}
	return content, nil
}

func checkMarkerContent(path string, content []byte) error {
	text := string(content)
	if strings.HasPrefix(text, utf8BOM) {
		return &MalformedMarkerError{
			Path:   path,
			Line:   1,
			Reason: "starts with a UTF-8 byte order mark",
		}
	}

	for line, rest := 1, text; ; line++ {
		end := strings.IndexAny(rest, "\r\n")
		if end < 0 {
			end = len(rest)
		}
		if body := strings.TrimLeft(rest[:end], " \t"); body != "" && body[0] != '#' {
			return &MalformedMarkerError{
				Path:   path,
				Line:   line,
				Reason: "is neither blank nor a comment; a marker holds only blank lines and # comment lines",
			}
		}
		if end == len(rest) {
			return nil
		}
		if strings.HasPrefix(rest[end:], "\r\n") {
			end++
		}
		rest = rest[end+1:]
	}
}
