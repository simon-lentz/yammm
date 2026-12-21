// Package moduleroot finds the module root of a schema on disk: the nearest directory above it that holds a
// [Marker] file. Module-style imports resolve against that directory, and the loader's import sandbox is
// opened at it.
//
// # The marker rule
//
// A marker is a regular file, or a symbolic link to one, that holds only blank lines and comment lines. A
// line ends at LF, CR, or CR LF, as a schema's line does. A blank line holds only spaces and tabs, and a
// comment line's first byte after its spaces and tabs is '#'. A UTF-8 byte order mark is refused, which
// reserves the byte for a later marker format. A marker larger than 64 KiB is malformed. A malformed marker
// fails the load and is never read as no marker.
package moduleroot

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/internal/hostpath"
	"github.com/simon-lentz/yammm/location"
)

// The codes [Issue] raises, which package schema exports under their own names.
var (
	LoadIOFailure   = diagnostic.NewCode("E_LOAD_IO_FAILURE")
	MalformedMarker = diagnostic.NewCode("E_LOAD_MODULE_ROOT_MALFORMED")
)

// Marker is the name of the file that marks its directory as a module root.
const Marker = "yammm.mod"

// maxMarkerSize bounds the read of a marker, since the walk reads a file before any sandbox exists.
const maxMarkerSize = 64 << 10

const utf8BOM = "\ufeff"

// MalformedError reports a marker that breaks the marker rule of the package doc.
type MalformedError struct {
	Path string
	// Line is the 1-based line that breaks the rule, or 0 when the file as a whole does.
	Line   int
	Reason string
}

func (e *MalformedError) Error() string {
	if e.Line > 0 {
		return fmt.Sprintf("malformed module root marker %s: line %d: %s", e.Path, e.Line, e.Reason)
	}
	return fmt.Sprintf("malformed module root marker %s: %s", e.Path, e.Reason)
}

// Resolve returns the module root for a load of the schema at entry, and its origin. The root is configured
// when that is not empty ([diagnostic.ModuleRootExplicit]), else the nearest ancestor of entry's directory
// that holds a [Marker] ([diagnostic.ModuleRootDiscovered]), else that directory
// ([diagnostic.ModuleRootDefault]). An error is [Find]'s.
func Resolve(configured, entry string) (root, origin string, err error) {
	if configured != "" {
		return configured, diagnostic.ModuleRootExplicit, nil
	}
	dir := filepath.Dir(entry)
	switch discovered, found, err := Find(dir); {
	case err != nil:
		return "", "", err
	case found:
		return discovered, diagnostic.ModuleRootDiscovered, nil
	}
	return dir, diagnostic.ModuleRootDefault, nil
}

// Find walks from dir, a directory, to the filesystem root, and returns the canonical directory holding the
// nearest [Marker], or false when no ancestor holds one. It errs when the resolver refuses dir, when a marker
// is malformed or cannot be read, and when a look for one fails other than as absent. The walk runs on the
// resolved chain, so a marker beside a symbolic link is not seen: pass the directory of the file's resolved
// host path.
func Find(dir string) (string, bool, error) {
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
			return false, &MalformedError{
				Path:   path,
				Reason: "symlink does not resolve to a readable file",
			}
		}
	}

	if info.IsDir() {
		return false, &MalformedError{
			Path:   path,
			Reason: "is a directory, not a marker file",
		}
	}

	content, err := readBounded(path, maxMarkerSize)
	if err != nil {
		if _, ok := errors.AsType[*MalformedError](err); ok {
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
			return nil, &MalformedError{Path: path, Reason: "is not a regular file"}
		}
		return nil, fmt.Errorf("open %q: %w", path, err)
	}
	defer f.Close()

	content, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, fmt.Errorf("%q: %w", path, err)
	}
	if int64(len(content)) > limit {
		return nil, &MalformedError{
			Path:   path,
			Reason: fmt.Sprintf("larger than %d bytes; a marker holds blank lines and comment lines only", limit),
		}
	}
	return content, nil
}

func checkMarkerContent(path string, content []byte) error {
	text := string(content)
	if strings.HasPrefix(text, utf8BOM) {
		return &MalformedError{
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
			return &MalformedError{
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

// Issue converts a [Find] error into the diagnostic a load reports for it. A [MalformedError] is an Error
// E_LOAD_MODULE_ROOT_MALFORMED carrying the marker's directory, and any other error is a Fatal
// E_LOAD_IO_FAILURE. The issue carries no span, since the source registry holds .yammm sources only.
func Issue(err error) diagnostic.Issue {
	if malformed, ok := errors.AsType[*MalformedError](err); ok {
		root := filepath.Dir(malformed.Path)
		if id, err := location.SourceIDFromPath(root); err == nil {
			root = id.String()
		}
		return diagnostic.NewIssue(diagnostic.Error, MalformedMarker, malformed.Error()).
			WithDetail(diagnostic.DetailKeyModuleRoot, root).
			WithDetail(diagnostic.DetailKeyModuleRootOrigin, diagnostic.ModuleRootDiscovered).Build()
	}
	return diagnostic.NewIssue(diagnostic.Fatal, LoadIOFailure, err.Error()).Build()
}
