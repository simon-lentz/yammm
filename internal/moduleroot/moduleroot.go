// Package moduleroot finds the module root of a schema on disk: the nearest
// directory above it that holds a [Marker] file. The directory is the root that
// module-style imports resolve against and the boundary the loader's import
// sandbox is opened at. The schema loader, the command-line tool and the
// language server share it, so each finds one root for one schema.
//
// # The marker rule
//
// A marker is a regular file, or a symbolic link to one, that holds only blank
// lines and comment lines. A line ends at LF, CR, or CR LF, as a schema's line
// does. A blank line holds only spaces and tabs, and a comment line's first byte
// after its spaces and tabs is '#'; any other leading byte, other Unicode white
// space included, is content. A UTF-8
// byte order mark is refused rather than trimmed, which reserves the byte for a
// later marker format. A marker larger than 64 KiB is malformed by size. A
// malformed marker fails the load and is never read as no marker.
package moduleroot

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/hostpath"
	"github.com/simon-lentz/yammm/location"
)

// Marker is the file name that marks a directory as a module root: the
// directory holding the nearest such file above a schema is the root that
// module-style imports resolve against and the boundary the import sandbox is
// opened at.
const Marker = "yammm.mod"

// maxMarkerSize bounds the read of a marker file. The marker holds
// blank lines and comment lines only, so anything larger is malformed by size rather than
// worth parsing — and the bound keeps a hostile or mistaken file from being
// read into memory during a walk that runs before any sandbox exists.
const maxMarkerSize = 64 << 10

// utf8BOM is refused rather than trimmed. Refusing reserves the byte for a
// later marker format; a rule that silently trims it is a rule that format
// has to keep.
const utf8BOM = "\ufeff"

// MalformedError reports a module-root marker whose content violates the
// marker rule: the file must hold only blank lines and comment lines, as the
// package doc states. A malformed marker fails the
// load: a marker the author wrote and the loader ignored is the failure mode
// discovery exists to remove.
type MalformedError struct {
	// Path is the marker file's path.
	Path string
	// Line is the 1-based line number that violates the rule, or 0 when the
	// violation is the file as a whole (a directory, or an over-size file).
	Line int
	// Reason states the violation in one clause, for rendering.
	Reason string
}

// Error implements the error interface.
func (e *MalformedError) Error() string {
	if e.Line > 0 {
		return fmt.Sprintf("malformed module root marker %s: line %d: %s", e.Path, e.Line, e.Reason)
	}
	return fmt.Sprintf("malformed module root marker %s: %s", e.Path, e.Reason)
}

// Resolve returns the module root a load of the schema at entry takes and the
// root's origin, one of diag's ModuleRoot values: configured when it is not
// empty, [diag.ModuleRootExplicit]; else the nearest ancestor of entry's
// directory holding a [Marker], [diag.ModuleRootDiscovered]; else that
// directory, [diag.ModuleRootDefault]. An error is [Find]'s. The loader and the
// language server both ask it, so one schema gets one root.
func Resolve(configured, entry string) (root, origin string, err error) {
	if configured != "" {
		return configured, diag.ModuleRootExplicit, nil
	}
	dir := filepath.Dir(entry)
	switch discovered, found, err := Find(dir); {
	case err != nil:
		return "", "", err
	case found:
		return discovered, diag.ModuleRootDiscovered, nil
	}
	return dir, diag.ModuleRootDefault, nil
}

// Find walks from dir, a directory, to the filesystem root looking for a
// [Marker] file. It returns the canonical directory holding the nearest one and
// true; "" and false when no ancestor holds one; and an error when the resolver refuses dir, when a
// marker exists but is malformed or cannot be read, and when a look for a
// marker fails other than as absent.
//
// The walk runs on the chain [location.SourceIDFromPath] resolves dir to, so a
// marker beside a symbolic link's own spelling is not consulted: a caller
// passes the directory of the file's resolved host path. A directory the
// process cannot traverse is kept as typed, as the resolver keeps it, and the
// look for a marker beneath it then fails with the permission error. Discovery
// runs before any root exists, so it is not sandboxed, and costs one os.Lstat
// per ancestor level.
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
			// filepath.Dir is its own fixed point at a volume root on every
			// platform, which is the walk's terminator.
			return "", false, nil
		}
		current = parent
	}
}

// checkMarker reports whether path is a well-formed marker. It
// returns false and no error when nothing is there, and an error for a marker
// that exists but cannot serve: a directory, a dangling symlink, an over-size
// or non-comment file, or an unreadable one.
func checkMarker(path string) (bool, error) {
	// Lstat first: os.Stat reports a dangling symlink as absent, which would
	// silently skip a marker the author committed.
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
		if _, ok := errors.AsType[*MalformedError](err); ok { //nolint:errcheck // type check only, value unused
			return false, err
		}
		return false, fmt.Errorf("read module root marker %q: %w", path, err)
	}

	if err := checkMarkerContent(path, content); err != nil {
		return false, err
	}
	return true, nil
}

// readBounded reads at most limit bytes from path and reports a marker larger
// than that as malformed by size.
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

// checkMarkerContent applies the marker rule: every line must be blank or a
// comment. A UTF-8 BOM is refused rather than trimmed.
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
		// A line ends at a newline as a schema's does: LF, CR, or CR LF as one.
		if strings.HasPrefix(rest[end:], "\r\n") {
			end++
		}
		rest = rest[end+1:]
	}
}

// Issue converts a [Find] error into the diagnostic a load reports for it: a
// [MalformedError] is an Error-severity E_LOAD_MODULE_ROOT_MALFORMED carrying
// the marker's directory and the origin "discovered", and any other error a
// Fatal E_LOAD_IO_FAILURE, the shape of the loader's other fatal I/O failures.
// The issue carries no span, since the source registry holds .yammm sources
// only. The loader and the editor report the failure through it alike.
func Issue(err error) diag.Issue {
	if malformed, ok := errors.AsType[*MalformedError](err); ok {
		root := filepath.Dir(malformed.Path)
		if id, err := location.SourceIDFromPath(root); err == nil {
			root = id.String()
		}
		return diag.NewIssue(diag.Error, diag.E_LOAD_MODULE_ROOT_MALFORMED, malformed.Error()).
			WithDetail(diag.DetailKeyModuleRoot, root).
			WithDetail(diag.DetailKeyModuleRootOrigin, diag.ModuleRootDiscovered).Build()
	}
	return diag.NewIssue(diag.Fatal, diag.E_LOAD_IO_FAILURE, err.Error()).Build()
}
