package hostpath

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"unicode/utf8"
)

// maxLinkHops bounds how many dangling links one resolution follows. The kernel refuses a cycle itself, so
// the bound is for links rewritten while the walk runs.
const maxLinkHops = 255

// errTooManyLinks refuses a walk that followed more than maxLinkHops links.
var errTooManyLinks = errors.New("too many levels of symbolic links")

// ErrEmptyPath refuses an empty path, for which filepath.Abs would name the working directory. The public
// name is location.ErrEmptyPath, with the same text.
var ErrEmptyPath = errors.New("location: path is empty")

// ErrInvalidUTF8Path refuses a path that is not valid UTF-8 once its ".." elements are taken on the text, or
// that resolves to one. The public name is location.ErrInvalidUTF8Path, with the same text.
var ErrInvalidUTF8Path = errors.New("location: path is not valid UTF-8")

// UTF8Error is [Resolve]'s refusal of a path that is not valid UTF-8, or that resolves to one that is not. It
// quotes each path, where an *fs.PathError writes the invalid bytes bare, and it matches
// [ErrInvalidUTF8Path].
type UTF8Error struct {
	Path string // the path Resolve was given
	Host string // the host path it resolves to, when only that is not UTF-8
}

func (e *UTF8Error) Error() string { return fmt.Sprintf("resolve %q: %v", e.Path, e.Cause()) }

// Cause is the refusal without the path Resolve was given, for a message that names that path itself.
func (e *UTF8Error) Cause() error {
	if e.Host != "" {
		return fmt.Errorf("%w: it resolves to %q", ErrInvalidUTF8Path, e.Host)
	}
	return ErrInvalidUTF8Path
}

func (e *UTF8Error) Unwrap() error { return ErrInvalidUTF8Path }

// Resolve returns p as the filesystem spells it: absolute, clean, symlink-resolved, each existing component
// in its on-disk spelling. What does not exist, or lies past a directory the process cannot enter, stays as
// typed. A descriptor path of a file resolves to its own name, and a path whose links reach one keeps its
// typed last element in its spelled directory. It refuses an empty path, one that is not valid UTF-8, and one
// [Stat] refuses with [ErrNotDirectory].
func Resolve(p string) (string, error) {
	host, err := walkHostPath(p)
	if err == nil && !utf8.ValidString(host) {
		// The working directory, a name on disk or a link's target can hold bytes the typed path does not.
		return "", &UTF8Error{Path: p, Host: host}
	}
	return host, err
}

// walkHostPath is [Resolve] before the result is judged as UTF-8.
func walkHostPath(p string) (string, error) {
	if p == "" {
		return "", ErrEmptyPath
	}
	// After the ".." text rule, which a writer applies first, and before filepath.Abs, which on Windows
	// writes an invalid byte as U+FFFD.
	if !utf8.ValidString(filepath.Clean(p)) {
		return "", &UTF8Error{Path: p}
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", resolveError(p, fmt.Errorf("absolute path: %w", err))
	}
	walk := hostLookups{extended: true}
	info, err := statIn(walk, DirectoryForm(p, abs))
	if errors.Is(err, ErrNotDirectory) {
		return "", resolveError(p, ErrNotDirectory)
	}
	// A directory a descriptor holds is spelled below, and no host is sure to name a file it holds. A closed
	// descriptor answers missing or EBADF.
	if err == nil && !info.IsDir() || errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.EBADF) {
		if name, ok := descriptorName(abs); ok {
			return name, nil
		}
		if reachesDescriptor(abs) {
			return spelledDirectory(p, abs)
		}
	}

	var missing []string
	hops := 0
	current := abs
	for {
		if err == nil {
			spelled, serr := spellOnDisk(current)
			switch {
			case serr == nil && inDescriptorTable(spelled):
				// The host named the file through a descriptor, so that answer is no spelling.
				named, ok := tableName(current)
				if !ok {
					var derr error
					if named, derr = spelledDirectory(p, current); derr != nil {
						return "", derr
					}
				}
				return joinMissing(named, missing), nil
			case serr == nil:
				return joinMissing(spelled, missing), nil
			}
			// Removed between the stat and the spelling: walk on as absent.
			err = serr
		}
		switch {
		case errors.Is(err, fs.ErrNotExist):
			// A dangling link stats as absent. Resolving its target keeps its answer fixed as the target
			// appears.
			target, isLink, lerr := danglingTarget(current)
			if lerr != nil {
				if current != abs {
					lerr = fmt.Errorf("link %q: %w", current, lerr)
				}
				return "", resolveError(p, lerr)
			}
			if isLink {
				if hops++; hops > maxLinkHops {
					return "", resolveError(p, errTooManyLinks)
				}
				current = target
				_, err = walk.Stat(current)
				continue
			}
		case errors.Is(err, fs.ErrPermission):
			// The rest keeps the spelling it was given.
		default:
			return "", resolveError(p, err)
		}
		parent := filepath.Dir(current)
		if parent == current {
			return joinMissing(current, missing), nil
		}
		missing = append(missing, filepath.Base(current))
		current = parent
		_, err = walk.Stat(current)
	}
}

// spelledDirectory returns element, an absolute clean path whose last element has no name the host is sure to
// give, in its directory as [Resolve] spells that directory. A refusal of the directory refuses p.
func spelledDirectory(p, element string) (string, error) {
	dir := filepath.Dir(element)
	if dir == element {
		return element, nil
	}
	spelled, err := walkHostPath(dir)
	if err != nil {
		return "", resolveError(p, err)
	}
	return filepath.Join(spelled, filepath.Base(element)), nil
}

// resolveError is a refusal of the typed path p, which it names once: a lookup's own path error names p
// again, in its host form.
func resolveError(p string, err error) error {
	return &fs.PathError{Op: "resolve", Path: p, Err: pathCause(err)}
}

func pathCause(err error) error {
	if pe, ok := err.(*fs.PathError); ok { //nolint:errorlint // a wrapped path error carries its wrapper's context, which is kept
		return pe.Err
	}
	return err
}

// danglingTarget reports whether p is a symbolic link and the path the host's kernel reaches through it. A
// link that is gone or whose target is empty reads as absent, and an error names no path of p's.
func danglingTarget(p string) (string, bool, error) {
	l := hostLookups{extended: true}
	info, err := l.Lstat(p)
	switch {
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, fs.ErrPermission):
		return "", false, nil
	case err != nil:
		return "", false, fmt.Errorf("lstat: %w", pathCause(err))
	case info.Mode()&fs.ModeSymlink == 0:
		return "", false, nil
	}
	target, err := readLinkIn(l, p)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "", false, nil
	case err != nil:
		return "", false, fmt.Errorf("read link: %w", pathCause(err))
	}
	dir, err := spellOnDisk(filepath.Dir(p))
	if err != nil {
		return "", false, fmt.Errorf("spell the link's directory: %w", err)
	}
	resolved, err := linkTarget(dir, target)
	if err != nil {
		return "", false, err
	}
	return resolved, true, nil
}

// lexicalTarget resolves the target of a link in the directory dir as the Windows kernel does: it evaluates
// each ".." on the text before any further component is looked up.
func lexicalTarget(dir, target string) string {
	switch {
	case filepath.IsAbs(target):
		return filepath.Clean(target)
	case os.IsPathSeparator(target[0]):
		return filepath.Join(filepath.VolumeName(dir)+string(filepath.Separator), target)
	default:
		return filepath.Join(dir, target)
	}
}

// joinMissing appends to spelled the components a resolution could not look up, which missing holds last
// first.
func joinMissing(spelled string, missing []string) string {
	parts := make([]string, 0, len(missing)+1)
	parts = append(parts, spelled)
	for _, m := range slices.Backward(missing) {
		parts = append(parts, m)
	}
	return filepath.Join(parts...)
}

// NamesDirectory reports whether p's spelling makes the kernel require its last element to be a directory: p
// ends in a separator after its volume and root, or its last element is ".". [filepath.Clean] and
// [filepath.Abs] drop both, so a caller that cleans a path carries this answer with it ([DirectoryForm]). It
// is false for a root alone and for "." alone, which name a directory already.
func NamesDirectory(p string) bool {
	isSep := func(r rune) bool { return r == '/' || r == filepath.Separator }
	rest := p[len(filepath.VolumeName(p)):]
	trimmed := strings.TrimRightFunc(rest, isSep)
	if trimmed == "" {
		return false
	}
	if len(trimmed) < len(rest) {
		return true
	}
	i := strings.LastIndexFunc(trimmed, isSep)
	return i >= 0 && trimmed[i+1:] == "."
}

// DirectoryForm returns cleaned, a cleaned or absolute form of p, ending in a separator when p names a
// directory ([NamesDirectory]).
func DirectoryForm(p, cleaned string) string {
	if NamesDirectory(p) && !strings.HasSuffix(cleaned, string(filepath.Separator)) {
		return cleaned + string(filepath.Separator)
	}
	return cleaned
}
