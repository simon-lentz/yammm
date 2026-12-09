package schema

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/simon-lentz/yammm/internal/hostpath"
	"github.com/simon-lentz/yammm/internal/moduleroot"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/source"
	"github.com/simon-lentz/yammm/location"
)

// errorToFatalIssue converts a Go error to a Fatal diagnostic issue.
// Context errors use E_CONTEXT_CANCELLED; all others use E_LOAD_IO_FAILURE.
func errorToFatalIssue(err error) diag.Issue {
	code := diag.E_LOAD_IO_FAILURE
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		code = diag.E_CONTEXT_CANCELLED
	}
	return diag.NewIssue(diag.Fatal, code, err.Error()).Build()
}

// fatalErr returns the error of a load that err stopped: the failures prior
// holds, which are the load's so far, and a Fatal issue for err, which joins
// them past loadIssueLimit since it ends the collection the limit bounds.
func fatalErr(err, prior error) error {
	c := diag.NewCollector(diag.NoLimit)
	if re, ok := errors.AsType[*diag.ResultError](prior); ok {
		c.Merge(re.Result)
	}
	c.Collect(errorToFatalIssue(err))
	return c.Err()
}

// issueErr returns the error of a load that stops on one issue before any
// source is parsed — a malformed module-root marker or an entry file over the
// size bound — which its author corrects, rather than the machine-level failure Fatal marks.
func issueErr(issue diag.Issue) error {
	c := diag.NewCollector(diag.NoLimit)
	c.Collect(issue)
	return c.Err()
}

// rootLoader provides sandboxed file access for imports using os.Root.
// This uses kernel-level file access controls rather than string-based
// path validation, eliminating TOCTOU race conditions.
type rootLoader struct {
	root *os.Root
	// absent is the kernel's answer for a module root that is not on disk, and
	// nil for a root that is. An absent root holds no file and no link, so a
	// path under it is judged on its text.
	absent error
	// spell judges an import's spelling against the directories under the root.
	spell spellings
	// escapes is the error os.Root wraps when it refuses a path that would
	// leave the root, taken from its own refusal of "..", so a refusal is
	// recognized by identity and never by its text.
	escapes error
}

// newRootLoader creates a rootLoader for sandboxed import file access. It
// refuses a root that is not a directory before opening it: os.OpenRoot opens
// a FIFO without O_NONBLOCK, which blocks until a writer attaches.
//
// Every error is an *fs.PathError naming moduleRoot, which [rootCause] takes
// off for a message that names the root itself.
func newRootLoader(moduleRoot string) (*rootLoader, error) {
	if err := statRoot(moduleRoot); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(moduleRoot)
	if err != nil {
		return nil, err //nolint:wrapcheck // a path error naming the root, which the caller names once
	}
	return &rootLoader{root: root, spell: spellings{open: root.Open}, escapes: escapeRefusal(root)}, nil
}

// escapeRefusal returns the error root wraps when it refuses a path that leaves
// it, or nil when root answers ".." otherwise. os.Root refuses ".." on its text,
// before any system call, and keeps one such error for every refusal, a climb's
// and a link's alike.
func escapeRefusal(root *os.Root) error {
	_, err := root.Stat("..")
	if pe, ok := errors.AsType[*fs.PathError](err); ok {
		return pe.Err
	}
	return nil
}

// statRoot returns nil for a module root that is a directory, a path error
// matching [hostpath.ErrNotDirectory] for one that is anything else, and the
// error [os.Stat] gives otherwise.
func statRoot(moduleRoot string) error {
	info, err := os.Stat(moduleRoot)
	if err == nil && !info.IsDir() {
		err = &fs.PathError{Op: "open", Path: moduleRoot, Err: hostpath.ErrNotDirectory}
	}
	return err
}

// judge asks the sandbox about one import candidate before anything answers
// for it, and reports whether a file is there. [filepath.IsLocal] judges the
// text first: a path that is absolute or climbs above the root leaves it, as
// os.Root refuses such a path, so it is a [pathEscapeError] under a root on
// disk or absent. A path the walk then refuses was led out by a link on the
// way. "Nothing is there" passes, since an in-memory source need not be on
// disk, and so does a name longer than the host allows, which names no file;
// any other answer is the one [rootLoader.handleOpenError] classifies.
func (rl *rootLoader) judge(candidate string) (onDisk bool, err error) {
	if !filepath.IsLocal(candidate) {
		return false, &pathEscapeError{path: candidate}
	}
	if rl.absent != nil {
		return false, nil //nolint:nilerr // an absent root holds no file; openAtStart reports its error, and a plain root's load may name sources not on disk
	}
	// Stat and not Lstat: a link at the leaf is followed, so one that leaves
	// the root is refused here as the open would refuse it.
	clean := filepath.Clean(candidate)
	_, err = rl.root.Stat(clean)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, fs.ErrNotExist) && !errors.Is(hostpath.ClassifyIn(rl.root, clean, err), hostpath.ErrNotDirectory):
		// Windows answers a path under a regular file as missing, so a miss
		// is judged by the first element above it that exists, as an open is.
		return false, nil
	case hostpath.NameTooLong(err):
		return false, nil
	}
	return false, rl.handleOpenError(err, candidate)
}

// openFile opens a regular file relative to the module root with sandboxed
// access. Returns a [pathEscapeError] if the path would escape the module root and
// [hostpath.ErrNotRegularFile] if it names anything but a regular file.
func (rl *rootLoader) openFile(relativePath string) (*os.File, error) {
	cleanPath := filepath.Clean(relativePath)
	return hostpath.OpenRegular(func(flag int) (*os.File, error) { //nolint:wrapcheck // the open's and the stat's errors are this loader's own
		f, err := rl.root.OpenFile(cleanPath, flag, 0)
		if err != nil {
			return nil, rl.handleOpenError(err, relativePath)
		}
		return f, nil
	}, func() (os.FileInfo, error) { return rl.root.Stat(cleanPath) })
}

// maxSchemaSourceBytes bounds one schema source, entry or import. The largest
// real schema is tens of kilobytes; the bound stops a stray large file from
// being read whole before anything can refuse it.
const maxSchemaSourceBytes = 16 << 20

// readAtMost reads r up to limit bytes and reports whether more remained. It
// reads one byte past the limit so a source exactly at it is legal and the
// first byte beyond it is detectable without reading the rest.
func readAtMost(r io.Reader, limit int64) (content []byte, tooLong bool, err error) {
	content, err = io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, false, fmt.Errorf("read: %w", err)
	}
	if int64(len(content)) > limit {
		return nil, true, nil
	}
	return content, false, nil
}

// readSource reads one schema source up to maxSchemaSourceBytes, naming what
// it read in any error. A longer source is a [sourceTooLargeError], and the
// read stops at the bound.
func readSource(r io.Reader, what string) ([]byte, error) {
	content, tooLong, err := readAtMost(r, maxSchemaSourceBytes)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	if tooLong {
		return nil, &sourceTooLargeError{what: what}
	}
	return content, nil
}

// sourceTooLargeError is a schema file over maxSchemaSourceBytes: the schema's
// to correct, so a load reports it as an Error, E_LOAD_SOURCE_TOO_LARGE, and
// not as a failure of the filesystem.
type sourceTooLargeError struct{ what string }

func (e *sourceTooLargeError) Error() string {
	return fmt.Sprintf("%s is larger than %d bytes, the most a schema source may hold", e.what, maxSchemaSourceBytes)
}

// sourceTooLargeIssue builds E_LOAD_SOURCE_TOO_LARGE for err, at imp's
// declaration when an import is too large and with no span for the entry.
func sourceTooLargeIssue(err *sourceTooLargeError, imp *importDecl) diag.Issue {
	b := diag.NewIssue(diag.Error, diag.E_LOAD_SOURCE_TOO_LARGE, err.Error())
	if imp != nil {
		b = declarationDetails(b, imp)
	}
	return b.Build()
}

// moduleRootRefusal refuses root, as the caller spelled it, naming it once.
func moduleRootRefusal(root string, err error) error {
	return fmt.Errorf("invalid module root %q: %w", root, rootCause(err))
}

// rootCause returns err without the path a path error or a UTF-8 refusal
// names, so a message that names the path, a module root or a listed
// directory, names it once.
func rootCause(err error) error {
	if ue, ok := errors.AsType[*hostpath.UTF8Error](err); ok {
		return ue.Cause() //nolint:wrapcheck // the refusal without its path, which the caller names
	}
	if pe, ok := errors.AsType[*fs.PathError](err); ok {
		return pe.Err
	}
	return err
}

// importReadError is a failed read of an import that the filesystem answered,
// not one whose path names nothing: [loader.reportFindFailure] reports it as a Fatal
// E_LOAD_IO_FAILURE at the declaration, as a failed read of the entry is.
type importReadError struct{ err error }

func (e *importReadError) Error() string { return e.err.Error() }
func (e *importReadError) Unwrap() error { return e.err }

// rootOpenError is a module root that could not be opened, which fails every
// import that needs it. [loader.reportFindFailure] reports it once, as a Fatal
// E_LOAD_IO_FAILURE at the first such import.
type rootOpenError struct{ err error }

func (e *rootOpenError) Error() string { return e.err.Error() }
func (e *rootOpenError) Unwrap() error { return e.err }

// readFailureIssue builds the Fatal E_LOAD_IO_FAILURE of an import the
// filesystem could not read, at its declaration.
func readFailureIssue(message string, imp *importDecl) diag.Issue {
	return declarationDetails(diag.NewIssue(diag.Fatal, diag.E_LOAD_IO_FAILURE, message), imp).Build()
}

// readSourceFile opens and reads the schema file path names within the source
// bound, through its typed spelling ([hostpath.Text]): a link that reaches a
// descriptor is read through, where the host's name for the descriptor's file
// may reach no file or another one. An error names path once.
func readSourceFile(path string) ([]byte, error) {
	text, err := hostpath.Text(path)
	if err != nil {
		return nil, fmt.Errorf("read %q: %w", path, err)
	}
	f, err := hostpath.OpenRegular(
		func(flag int) (*os.File, error) { return hostpath.OpenFile(text, flag) },
		func() (os.FileInfo, error) { return hostpath.Stat(text) })
	if err != nil {
		if errors.Is(err, hostpath.ErrNotRegularFile) {
			return nil, fmt.Errorf("schema path %q is not a regular file", path)
		}
		if pe, ok := errors.AsType[*fs.PathError](err); ok {
			err = pe.Err
		}
		return nil, fmt.Errorf("read %q: %w", path, err)
	}
	defer f.Close()
	return readSource(f, fmt.Sprintf("schema %q", path))
}

// spellings judges an import's text against the entry names its directories
// hold, reading each directory once a load, through the sandbox under a module
// root and by its host path under none. A case-insensitive or normalizing
// filesystem finds a file for more than one spelling, and a load would then key
// one file under two names, so each element the import spells must be the
// disk's entry byte for byte. Listing is the only check that judges a link's
// own name: a resolver of the whole path answers with its target's.
type spellings struct {
	open  func(dir string) (*os.File, error)
	names map[string][]string
}

// check refuses candidate, a file on disk that importPath resolved to, when an
// element importPath spells is not its directory's entry byte for byte. Only
// those elements are judged: the importer's own directory is not the import's
// to spell. The refusal names the entry that matches the element caselessly
// ([caselessKey]), and no entry when none does. A directory that cannot be
// listed, one the process may search and not read included, is a failed read
// of the import: an unjudged element would key one file under two names.
func (sp *spellings) check(candidate, importPath string) error {
	var elems [][2]string // directory, element; nearest the root first
	p := filepath.Clean(candidate)
	for range namedElements(importPath) {
		elems = append(elems, [2]string{filepath.Dir(p), filepath.Base(p)})
		p = filepath.Dir(p)
	}
	for _, de := range slices.Backward(elems) {
		dir, elem := de[0], de[1]
		names, err := sp.dirNames(dir)
		if err != nil {
			return &importReadError{err: err}
		}
		if _, found := slices.BinarySearch(names, elem); found {
			continue
		}
		fold := cases.Fold()
		key := caselessKey(fold, elem)
		for _, name := range names {
			if caselessKey(fold, name) == key {
				// The two names fold alike, so each is escaped to ASCII: a
				// character such as the Kelvin sign prints as its ASCII twin.
				return fmt.Errorf("it spells %s, which the disk spells %s", strconv.QuoteToASCII(elem), strconv.QuoteToASCII(name))
			}
		}
		return fmt.Errorf("it spells %q, which its directory holds under no entry of that name", elem)
	}
	return nil
}

// caselessKey is s under Unicode's canonical caseless match (D145): full case
// folding between two canonical decompositions. A filesystem that folds fully,
// as APFS does, finds ß.yammm for SS.yammm and ﬀ.yammm for ff.yammm, which a
// simple fold does not match. Each folded rune is then written as the least
// member of its simple-fold orbit: x/text's fold swaps the two Cherokee cases,
// where CaseFolding.txt folds both to the capital, and the orbit holds both.
func caselessKey(fold cases.Caser, s string) string {
	folded := fold.String(norm.NFD.String(s))
	var b strings.Builder
	b.Grow(len(folded))
	for _, r := range folded {
		b.WriteRune(leastOfOrbit(r))
	}
	return norm.NFD.String(b.String())
}

// leastOfOrbit returns the least rune that simple case folding holds
// equivalent to r and that shares its canonical combining class. A member of
// another class would move under the final decomposition: iota's orbit holds
// U+0345, a combining mark, which would reorder among the marks beside it.
func leastOfOrbit(r rune) rune {
	class := combiningClass(r)
	least := r
	for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
		if f < least && combiningClass(f) == class {
			least = f
		}
	}
	return least
}

func combiningClass(r rune) uint8 {
	return norm.NFD.PropertiesString(string(r)).CCC()
}

// namedElements counts the elements importPath spells by name: those of its
// cleaned text but a leading "..", which climbs from the importer's directory.
func namedElements(importPath string) int {
	n := 0
	for elem := range strings.SplitSeq(path.Clean(importPath), "/") {
		if elem != ".." && elem != "." {
			n++
		}
	}
	return n
}

// dirNames returns the sorted entry names of dir, reading each directory once.
func (sp *spellings) dirNames(dir string) ([]string, error) {
	if names, ok := sp.names[dir]; ok {
		return names, nil
	}
	f, err := sp.open(dir)
	if err != nil {
		return nil, fmt.Errorf("list directory %q: %w", dir, rootCause(err))
	}
	defer f.Close()
	names, err := f.Readdirnames(-1)
	if err != nil {
		return nil, fmt.Errorf("list directory %q: %w", dir, rootCause(err))
	}
	slices.Sort(names)
	if sp.names == nil {
		sp.names = map[string][]string{}
	}
	sp.names[dir] = names
	return names, nil
}

// readFile reads a file relative to the module root with sandboxed access.
// A path that escapes the root is a [pathEscapeError], one that names nothing a
// plain error, a file over the bound a [sourceTooLargeError], and every other
// failure an [importReadError].
func (rl *rootLoader) readFile(relativePath string) ([]byte, error) {
	f, err := rl.openFile(relativePath)
	if err != nil {
		if errors.Is(err, hostpath.ErrNotRegularFile) {
			return nil, &importReadError{err: fmt.Errorf("import %q is not a regular file", relativePath)}
		}
		return nil, err
	}
	defer f.Close()

	content, err := readSource(f, fmt.Sprintf("import %q", relativePath))
	if err == nil {
		return content, nil
	}
	if tooLarge, ok := errors.AsType[*sourceTooLargeError](err); ok {
		return nil, tooLarge
	}
	return nil, &importReadError{err: err}
}

// handleOpenError converts os.Root errors to appropriate domain errors for a
// path [rootLoader.judge] took as local, so a refusal to leave the root is a
// link on the way that is absolute or leads out, a [pathEscapeError]. A path
// that names nothing is the schema's to correct: a missing file, or an element
// the path needs as a directory that is not one (ENOTDIR, and
// [hostpath.ErrNotDirectory] on every host). Any other answer is the
// filesystem's, an [importReadError].
func (rl *rootLoader) handleOpenError(err error, requestedPath string) error {
	if rl.escapes != nil && errors.Is(err, rl.escapes) {
		return &pathEscapeError{path: requestedPath, link: rl.walkLinks(requestedPath)}
	}

	// A missing path is judged by the first element above it that exists,
	// through the root, so a file in the way reads "not a directory" on every
	// host: Windows answers it as a missing path.
	err = hostpath.ClassifyIn(rl.root, filepath.Clean(requestedPath), err)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("import file %q not found", requestedPath)
	case errors.Is(err, hostpath.ErrNotDirectory):
		return fmt.Errorf("open import file %q: %w", requestedPath, err)
	}
	return &importReadError{err: fmt.Errorf("open import file %q: %w", requestedPath, err)}
}

// pathElements splits p at every separator the host reads, dropping empty
// elements: "/" on every host, and filepath.Separator.
func pathElements(p string) []string {
	return strings.FieldsFunc(p, func(r rune) bool { return r == '/' || r == filepath.Separator })
}

// rootMaxLinks is the number of symbolic links os.Root follows in one path
// (rootMaxSymlinks in package os); it refuses the path at the next one.
const rootMaxLinks = 8

// linkRefusal is what refuses a path whose text stays under the root and that
// a symbolic link on the way leads out of.
type linkRefusal int

const (
	// linkOutward: a relative link leads out, and a root holding its target
	// takes the path.
	linkOutward linkRefusal = iota + 1
	// linkAbsolute: a link's target is absolute, which every root refuses.
	linkAbsolute
	// linkTooMany: the walk meets more links than os.Root follows, so every
	// root refuses it.
	linkTooMany
)

// walkLinks walks rel from the root as os.Root does and reports what refuses
// it. os.Root opens rel cleaned, reads a relative link's target from the
// directory the walk has reached, and takes that directory's parent for "..".
// The walk does not stop at the root, since a wider root walks on; an element
// it cannot read ends it as linkOutward.
func (rl *rootLoader) walkLinks(rel string) linkRefusal {
	dir, err := filepath.EvalSymlinks(rl.root.Name())
	if err != nil {
		return linkOutward
	}
	pending := pathElements(filepath.Clean(rel))
	for links := 0; len(pending) > 0; {
		elem := pending[0]
		pending = pending[1:]
		switch elem {
		case ".":
			continue
		case "..":
			dir = filepath.Dir(dir)
			continue
		}
		next := filepath.Join(dir, elem)
		info, err := os.Lstat(next)
		if err != nil {
			return linkOutward
		}
		if info.Mode()&fs.ModeSymlink == 0 {
			dir = next
			continue
		}
		if links++; links > rootMaxLinks {
			return linkTooMany
		}
		target, err := os.Readlink(next)
		if err != nil {
			return linkOutward
		}
		if filepath.IsAbs(target) || filepath.VolumeName(target) != "" || (target != "" && os.IsPathSeparator(target[0])) {
			return linkAbsolute
		}
		pending = append(pathElements(target), pending...)
	}
	return linkOutward
}

// Close releases the underlying os.Root handle.
func (rl *rootLoader) Close() error {
	if rl.root == nil {
		return nil
	}
	if err := rl.root.Close(); err != nil {
		return fmt.Errorf("close module root: %w", err)
	}
	return nil
}

// pathEscapeError indicates an import path attempted to escape the module root.
// link is zero for a path whose text leaves the root, and otherwise names what
// refused a path whose text stays under it ([rootLoader.walkLinks]).
type pathEscapeError struct {
	path string
	link linkRefusal
}

func (e *pathEscapeError) Error() string {
	if e.link == 0 {
		return fmt.Sprintf("import path %q escapes module root", e.path)
	}
	return fmt.Sprintf("import path %q: %s", e.path, e.link.reason())
}

// Load loads a schema from a file path.
//
// The path names the entry file, absolute or relative; its extension is not
// checked. A relative import resolves from its importer's directory, and a
// module-style import under the module root: WithModuleRoot's, else the
// nearest ancestor holding a yammm.mod marker, else the entry's directory.
//
// ctx must not be nil. Passing nil will panic.
// A load that fails returns a zero Schema and a *[diag.ResultError] holding its
// failures, or, for an option Load does not take, an error naming it. A Fatal
// failure is a load that could not start or finish — an I/O failure, a
// cancellation, an internal fault, input a load cannot begin from, or a source
// whose header cannot be parsed; the package documentation enumerates them.
// Of the exported options, Load takes [WithModuleRoot] and [WithWarnings].
func Load(ctx context.Context, path string, opts ...Option) (Schema, error) {
	if ctx == nil {
		panic("schema.Load: nil context")
	}

	cfg := newLoadConfig(opts)
	cfg.startCapture()
	if err := cfg.refuse("Load", optModuleRoot, optImportsAllowed, optCaptureSources, optWarnings); err != nil {
		return Schema{}, err
	}

	// One resolution gives the entry's identity and the host path its module
	// root and imports are found from; its bytes are read as typed.
	sourceID, absPath, err := location.ResolveSourcePath(path)
	if err != nil {
		return Schema{}, fatalErr(err, nil)
	}

	content, err := readSourceFile(path)
	if tooLarge, ok := errors.AsType[*sourceTooLargeError](err); ok {
		return Schema{}, issueErr(sourceTooLargeIssue(tooLarge, nil))
	} else if err != nil {
		return Schema{}, fatalErr(err, nil)
	}

	// Determine module root and canonicalize for consistent path comparison.
	// This is important because source file paths are canonicalized (symlinks resolved),
	// so module root must also be canonicalized for filepath.Rel to work correctly.
	//
	// The ladder (moduleroot.Resolve): an explicit WithModuleRoot wins outright
	// and no marker is read at all — a caller can always override a marker it
	// did not put there. Otherwise the nearest ancestor holding a yammm.mod
	// supplies the root, and failing that the entry file's own directory does.
	// A marker the author wrote and the loader could not honour fails the load:
	// falling through to the entry directory would ignore it silently.
	moduleRoot, rootOrigin, err := moduleroot.Resolve(cfg.moduleRoot, absPath)
	if err != nil {
		return Schema{}, issueErr(moduleroot.Issue(err))
	}
	if rootOrigin == diag.ModuleRootExplicit {
		if moduleRoot, err = hostpath.Resolve(moduleRoot); err != nil {
			return Schema{}, fatalErr(moduleRootRefusal(cfg.moduleRoot, err), nil)
		}
	}

	ldr := newLoader(cfg, moduleRoot, "", rootOrigin)
	defer ldr.Close() // Release rootLoader resources when done
	if rootOrigin == diag.ModuleRootExplicit {
		if err := ldr.openAtStart(); err != nil {
			return Schema{}, err
		}
	}

	return ldr.finish(ldr.loadFile(ctx, sourceID, absPath, content))
}

// openAtStart opens the load's root before it reads a source, and returns the
// Fatal refusal of a root that is not a directory it can open, naming the root
// as typed: a root the operator gave that can serve no import would otherwise
// pass every load that imports nothing.
func (l *loader) openAtStart() error {
	rl, err := l.sandbox()
	if err == nil && rl.absent != nil {
		err = rl.absent
	}
	if err != nil {
		return fatalErr(moduleRootRefusal(l.rootName, err), nil)
	}
	return nil
}

// LoadString loads a schema from a string source.
//
// The source's identity, which diagnostics display, is "string://" followed by
// sourceName. For consistent error messages, use a meaningful path-like name.
//
// Imports are not supported when loading from a string.
// The loader disallows imports for string sources, and LoadString refuses
// every exported option that bears on them: [WithModuleRoot], [WithSourcesOnly] and
// [WithSyntheticRoot].
// The rejection (a single E_IMPORT_NOT_ALLOWED at the first import
// declaration, one whose alias is refused counted) does not end the analysis: it
// continues with the rejected aliases deferred as a failed import's is, and
// the rejected imports are never probed or resolved.
//
// ctx must not be nil. Passing nil will panic.
// A load that fails returns a zero Schema and a *[diag.ResultError] holding its
// failures, or, for an option LoadString does not take, an error naming it. A
// Fatal failure is a load that could not start or finish — an I/O failure, a
// cancellation, an internal fault, input a load cannot begin from, or a source
// whose header cannot be parsed; the package documentation enumerates them.
// Of the exported options, LoadString takes [WithWarnings].
func LoadString(ctx context.Context, sourceCode, sourceName string, opts ...Option) (Schema, error) {
	if ctx == nil {
		panic("schema.LoadString: nil context")
	}

	cfg := newLoadConfig(opts)
	cfg.startCapture()
	if err := cfg.refuse("LoadString", optCaptureSources, optWarnings); err != nil {
		return Schema{}, err
	}
	cfg.disallowImports = true
	if !utf8.ValidString(sourceName) {
		return Schema{}, fatalErr(fmt.Errorf("source name %q: %w", sourceName, location.ErrInvalidUTF8Path), nil)
	}
	sourceID, err := location.NewSourceID("string://" + sourceName)
	if err != nil {
		return Schema{}, fatalErr(fmt.Errorf("source name %q: %w", sourceName, err), nil)
	}

	// Create loader and load from string. A string source has no directory,
	// so it has no root to default to — the origin is "none", not "default".
	ldr := newLoader(cfg, "", "", diag.ModuleRootNone)
	return ldr.finish(ldr.loadSource(ctx, sourceID, []byte(sourceCode)))
}

// LoadSourcesWithEntry loads a schema from in-memory sources with an explicit entry point.
//
// The sources map keys are paths, a relative one resolved under the
// [WithModuleRoot] root, under the working directory without one, or under the
// synthetic root with [WithSyntheticRoot]; values are the file
// contents. The provided entryPath selects the entry point; an empty
// entryPath falls back to sorted key order.
//
// This is useful when the caller knows which file should be the entry point,
// particularly in LSP scenarios where multiple documents may be open but only
// one is being analyzed.
//
// The entryPath must exist in the sources map (as either an absolute path
// or a relative one, resolved as a relative key is). Under [WithSyntheticRoot] an absolute key is an
// error, so the entry must be given in its relative form there. If entryPath is
// empty, the lexicographically smallest key is selected.
//
// ctx must not be nil. Passing nil will panic.
// A load that fails returns a zero Schema and a *[diag.ResultError] holding its
// failures, or, for [WithSyntheticRoot] beside [WithModuleRoot], an error naming
// both. A Fatal failure is a load that could not start or finish — an I/O
// failure, a cancellation, an internal fault, input a load cannot begin from,
// or a source whose header cannot be parsed; the package documentation
// enumerates them. LoadSourcesWithEntry takes every [Option].
func LoadSourcesWithEntry(ctx context.Context, sources map[string][]byte, entryPath string, opts ...Option) (Schema, error) {
	if ctx == nil {
		panic("schema.LoadSourcesWithEntry: nil context")
	}

	cfg := newLoadConfig(opts)
	cfg.startCapture()
	if cfg.gave(optSyntheticRoot) && cfg.gave(optModuleRoot) {
		return Schema{}, errors.New("schema.LoadSourcesWithEntry does not take the WithSyntheticRoot option with WithModuleRoot: the synthetic root stands in for the module root")
	}

	if len(sources) == 0 {
		return Schema{}, fatalErr(errors.New("no sources provided"), nil)
	}

	syntheticRoot, err := normalizeSyntheticRoot(cfg)
	if err != nil {
		return Schema{}, fatalErr(err, nil)
	}

	// Resolve the module root, so a relative key joins the host path every
	// identity under the root is resolved from. A root that is not a directory
	// is refused here whether it is a file or lies under one, since no key
	// under it has an identity; a missing root loads.
	moduleRoot := cfg.moduleRoot
	if moduleRoot != "" {
		canonical, err := hostpath.Resolve(moduleRoot)
		if err == nil {
			if serr := statRoot(canonical); errors.Is(serr, hostpath.ErrNotDirectory) {
				err = serr
			}
		}
		if err != nil {
			return Schema{}, fatalErr(moduleRootRefusal(moduleRoot, err), nil)
		}
		moduleRoot = canonical
	}

	// A root given by WithModuleRoot is explicit. The module's own programs
	// give the root their ladder found with its origin (loadopt.ModuleRoot), so
	// the load states the provenance its caller found. Only a root that ladder
	// found explicit, the operator's, is opened at the start, as Load opens one;
	// a WithModuleRoot root may name keys of sources that are not on disk, so a
	// missing one loads.
	rootOrigin := diag.ModuleRootNone
	switch {
	case syntheticRoot != "":
		rootOrigin = diag.ModuleRootSynthetic
	case moduleRoot != "" && cfg.moduleRootOrigin != "":
		rootOrigin = cfg.moduleRootOrigin
	case moduleRoot != "":
		rootOrigin = diag.ModuleRootExplicit
	}
	ldr := newLoader(cfg, moduleRoot, syntheticRoot, rootOrigin)
	defer ldr.Close() // Release rootLoader resources when done
	if moduleRoot != "" && cfg.moduleRootOrigin == diag.ModuleRootExplicit {
		if err := ldr.openAtStart(); err != nil {
			return Schema{}, err
		}
	}

	// Pre-register all sources, in key order so the report of two keys that
	// name one source does not depend on map iteration.
	keys := slices.Sorted(maps.Keys(sources))
	keyOf := make(map[location.SourceID]string, len(keys))
	for _, path := range keys {
		content := sources[path]
		sourceID, hostPath, err := ldr.inMemorySource(path)
		if err != nil {
			return Schema{}, fatalErr(err, nil)
		}
		if other, dup := keyOf[sourceID]; dup {
			return Schema{}, fatalErr(fmt.Errorf("source keys %q and %q name one source, %s", other, path, sourceID), nil)
		}
		keyOf[sourceID] = path

		if err := ldr.sourceRegistry.Register(sourceID, content); err != nil {
			return Schema{}, fatalErr(fmt.Errorf("register source %q: %w", path, err), nil)
		}

		ldr.sourceContent[sourceID] = content
		if hostPath != "" {
			ldr.hostPaths[sourceID] = hostPath
		}
	}

	// Determine the entry point
	var selectedEntry string
	if entryPath != "" {
		// Use the provided entry path
		selectedEntry = entryPath
	} else {
		// Fall back to lexicographic selection.
		selectedEntry = keys[0]
	}

	// Derive the entry SourceID exactly like pre-registration did, so the
	// entry lookup hits the just-registered content.
	sourceID, err := ldr.inMemorySourceID(selectedEntry)
	if err != nil {
		return Schema{}, fatalErr(fmt.Errorf("invalid entry path %q: %w", selectedEntry, err), nil)
	}

	content, ok := ldr.sourceContent[sourceID]
	if !ok {
		return Schema{}, fatalErr(fmt.Errorf("entry path %q not found in sources", selectedEntry), nil)
	}

	return ldr.finish(ldr.loadSource(ctx, sourceID, content))
}

// finish returns a load's outcome from its entry schema and the error that
// stopped it, which carries only a cancellation: the zero Schema and the
// failures the load collected, or s.
func (l *loader) finish(s Schema, err error) (Schema, error) {
	if err != nil {
		return Schema{}, fatalErr(err, l.collector.Err())
	}
	if err := l.collector.Err(); err != nil {
		return Schema{}, err
	}
	return s, nil
}

// importBinding records one import declaration's resolution within a single schema
// load: a success carries the resolved sourceID and loaded schema; a failure
// has failed=true. A compile failure or a cycle keeps its sourceID, since the
// file resolved, so validateResolvedImports can still detect two declarations,
// with an alias or without one, that name the same file; every other failure
// has a zero sourceID.
type importBinding struct {
	decl     *importDecl // original declaration for diagnostics
	failed   bool
	sourceID location.SourceID
	schema   Schema // resolved schema; zero for failures
}

// importBindings holds one schema load's bindings: each attempted
// declaration's, and for each alias the first declaration that binds it. A
// declaration with no alias is attempted and judged by its file, and takes no
// alias's slot.
type importBindings struct {
	byDecl  map[*importDecl]importBinding
	byAlias map[string]*importDecl
}

func newImportBindings() importBindings {
	return importBindings{byDecl: map[*importDecl]importBinding{}, byAlias: map[string]*importDecl{}}
}

func (ib importBindings) bind(b importBinding) {
	ib.byDecl[b.decl] = b
	if _, taken := ib.byAlias[b.decl.Alias]; !taken && !b.decl.unnamed() {
		ib.byAlias[b.decl.Alias] = b.decl
	}
}

// loader handles the schema loading process. One goroutine runs a load, so its
// maps take no lock, and a panic below a load reaches the caller.
type loader struct {
	cfg             *loadConfig
	moduleRoot      string
	rootName        string      // moduleRoot as a refusal names it: an explicit root as the caller typed it
	rootOrigin      string      // where moduleRoot came from; one of diag's ModuleRoot* origin values
	syntheticRoot   string      // normalized WithSyntheticRoot value; empty for every other load
	rootLoader      *rootLoader // sandboxed file access for imports, opened at the first import
	rootErr         error       // the module root's open failure, met by every later import
	rootReported    bool        // whether rootErr has been reported
	hostSpell       spellings   // the spelling check of a load with no root, by host path
	sourceRegistry  *source.Registry
	collector       *diag.Collector
	disallowImports bool

	// Tracking state. loadedSchemas holds one object per SourceID: bindIfKnown
	// consults it before any source is compiled.
	sourceContent  map[location.SourceID][]byte
	loadedSchemas  map[location.SourceID]Schema
	schemaByName   map[string]Schema              // each schema this load compiled, by declared name
	loadingSchemas map[location.SourceID]bool     // For cycle detection
	imports        importBindings                 // the current schema's bindings, resolved or failed
	failedCompiles map[location.SourceID]struct{} // sources whose nested compile failed (memo, per Load call)
	hostPaths      map[location.SourceID]string   // file-backed source -> the host path its relative imports resolve from
	resolved       map[string]resolvedSource      // path -> its one resolution in this load
}

// newLoader creates a new loader with the given configuration.
func newLoader(cfg *loadConfig, moduleRoot, syntheticRoot, rootOrigin string) *loader {
	sourceReg := cfg.sourceRegistry
	if sourceReg == nil {
		sourceReg = source.NewRegistry()
	}
	collector := diag.NewCollector(loadIssueLimit)
	collector.RouteWarnings(cfg.warnings)
	hostPaths := make(map[location.SourceID]string)
	if cfg.hostPathsOut != nil {
		*cfg.hostPathsOut = hostPaths
	}

	rootName := moduleRoot
	if cfg.moduleRoot != "" {
		rootName = cfg.moduleRoot
	}
	return &loader{
		cfg:             cfg,
		moduleRoot:      moduleRoot,
		rootName:        rootName,
		rootOrigin:      rootOrigin,
		syntheticRoot:   syntheticRoot,
		sourceRegistry:  sourceReg,
		collector:       collector,
		disallowImports: cfg.disallowImports,
		sourceContent:   make(map[location.SourceID][]byte),
		loadedSchemas:   make(map[location.SourceID]Schema),
		schemaByName:    make(map[string]Schema),
		loadingSchemas:  make(map[location.SourceID]bool),
		imports:         newImportBindings(),
		failedCompiles:  make(map[location.SourceID]struct{}),
		hostPaths:       hostPaths,
		resolved:        make(map[string]resolvedSource),
		hostSpell:       spellings{open: os.Open},
	}
}

// hasImportRoot reports whether the load carries a root that module-style
// import paths resolve against: a filesystem module root, or a synthetic root
// standing in for one. Both import guards read this predicate, so they cannot
// disagree about what counts as having a root.
func (l *loader) hasImportRoot() bool {
	return l.moduleRoot != "" || l.syntheticRoot != ""
}

// sandbox returns the module root's sandbox, opening it at the first call and
// remembering the outcome. A root that is not on disk is a sandbox that holds
// nothing, in which every path names nothing; any other root that cannot be
// opened is an error every later call returns. Callers hold a non-empty
// moduleRoot.
func (l *loader) sandbox() (*rootLoader, error) {
	if l.rootLoader == nil && l.rootErr == nil {
		rl, err := newRootLoader(l.moduleRoot)
		switch {
		case err == nil:
			l.rootLoader = rl
		case errors.Is(err, fs.ErrNotExist):
			l.rootLoader = &rootLoader{absent: err}
		default:
			l.rootErr = err
		}
	}
	return l.rootLoader, l.rootErr
}

// Close releases any resources held by the loader.
func (l *loader) Close() error {
	if l.rootLoader != nil {
		return l.rootLoader.Close()
	}
	return nil
}

// loadFile loads a schema from a file path.
func (l *loader) loadFile(ctx context.Context, sourceID location.SourceID, absPath string, content []byte) (Schema, error) {
	// Register the source content
	if err := l.sourceRegistry.Register(sourceID, content); err != nil {
		l.collector.Collect(diag.NewIssue(diag.Fatal, diag.E_INTERNAL,
			fmt.Sprintf("register source %q: %v", absPath, err)).Build())
		return Schema{}, nil
	}

	l.sourceContent[sourceID] = content
	l.hostPaths[sourceID] = absPath

	return l.loadSource(ctx, sourceID, content)
}

// loadSource loads a schema from source content. The error carries only a
// cancellation; every other failure is collected.
func (l *loader) loadSource(ctx context.Context, sourceID location.SourceID, content []byte) (Schema, error) {
	l.loadingSchemas[sourceID] = true

	// Ensure loadingSchemas marker is always cleaned up on exit.
	// This prevents persistent false "import cycle" errors after any failure.
	defer func() {
		delete(l.loadingSchemas, sourceID)
	}()

	// Check for cancellation before starting expensive work (/19)
	// Per, cancellation is returned as error, not collected as diagnostic.
	if err := ctx.Err(); err != nil {
		return Schema{}, fmt.Errorf("load cancelled: %w", err)
	}

	// The collector is shared across the whole Load call, so "any errors
	// collected" conflates this schema's failures with failures collected
	// earlier (a sibling import that failed before this one was attempted).
	// Snapshot the error count at entry: this schema is judged on the
	// errors IT contributes — its own parse/completion findings and those
	// of imports loaded on its behalf — so a clean import loaded after a
	// broken sibling still compiles, registers, and draws no false
	// E_UPSTREAM_FAIL. For the entry schema the snapshot is zero, which
	// preserves the public all-or-nothing contract exactly.
	gate := newErrorGate(l.collector)

	// Save the parent's per-schema import bindings and create a fresh map for
	// this invocation. This stack-based approach gives each schema load its own
	// isolated resolution state while preserving the parent's across recursive
	// calls — a nested load leaking its aliases into the parent would corrupt
	// the parent's bindings.
	parentImports := l.imports
	l.imports = newImportBindings()
	defer func() {
		l.imports = parentImports
	}()

	// Register source content if not already registered
	if _, ok := l.sourceContent[sourceID]; !ok {
		if err := l.sourceRegistry.Register(sourceID, content); err != nil {
			l.collector.Collect(diag.NewIssue(diag.Fatal, diag.E_INTERNAL,
				fmt.Sprintf("register source %s: %v", sourceID, err)).Build())
			return Schema{}, nil
		}
		l.sourceContent[sourceID] = content
	}

	// Parse the schema
	parser := newParser(sourceID, l.collector)
	m := parser.Parse(content)

	if m == nil {
		return Schema{}, nil
	}

	// When the load context structurally disallows imports, the rejection
	// is collected once (at the first declaration) and every declared alias
	// is marked failed: categorically rejected imports are never probed —
	// no resolution, no read, no E_IMPORT_RESOLVE noise — but analysis
	// still proceeds so the source's other findings surface alongside the
	// rejection. Duplicate aliases collapse to one failed binding
	// (keep-first); the completer's duplicate-alias check reports the
	// extra declarations. Otherwise imports load normally; content
	// failures are collected at their declarations and analysis continues
	// with the failed aliases deferred. Either way the error-delta gate
	// below keeps the returned schema zero whenever anything failed.
	if l.rejectDisallowedImports(m) {
		l.markUnboundImportsFailed(m.Imports)
	} else if err := l.loadImports(ctx, sourceID, m); err != nil {
		return Schema{}, err // propagate cancellation
	}

	// A load holds one schema per name, so an import closure does too. The
	// name is judged before completion, so two schemas of one name never meet
	// in one completion and the duplicate is reported whatever completion would
	// find. A schema that failed takes no name.
	if prior, taken := l.schemaByName[m.Name]; taken {
		l.collector.Collect(duplicateSchemaIssue(m.Name, m.Span, prior))
		return Schema{}, nil
	}

	// Build the completion map from the loader's bindings: a successful import
	// carries its resolved SourceID; a failed one becomes a deferred entry,
	// telling the completer "the loader saw and reported this alias" so
	// references through it defer rather than re-blaming. An alias absent from
	// the completion map was never bound — a loader bug, which the completer
	// reports as such.
	resolvedImports := make(resolvedImportMap, len(l.imports.byAlias))
	for alias, decl := range l.imports.byAlias {
		if binding := l.imports.byDecl[decl]; binding.failed {
			resolvedImports[alias] = importResolution{deferred: true}
		} else {
			resolvedImports[alias] = importResolution{sourceID: binding.sourceID}
		}
	}

	// Complete the schema (resolve types, validate, etc.)
	s := completeModel(m, sourceID, l.collector, l.loadedSchemas, resolvedImports)

	if s.IsZero() {
		return Schema{}, nil
	}

	// The completer builds an Import only for an alias the loader bound, and a
	// failed binding holds a zero schema, so its Import stays schema-less.
	for imp := range s.Imports() {
		imp.setSchema(l.imports.byDecl[l.imports.byAlias[imp.Alias()]].schema)
	}

	// Schema must be zero if this schema's load contributed any errors —
	// its own findings or those of imports loaded on its behalf (the
	// error-delta against the entry snapshot; errors collected before this
	// schema began belong to siblings and do not poison it).
	if gate.tripped() {
		return Schema{}, nil
	}

	// Attach sources for diagnostics rendering and record the load's
	// module root (the basis for gogen's embedded source keys).
	//
	// A synthetic root IS the root this load resolved module-style imports
	// against — hasImportRoot already treats the two as one — so it is what
	// the accessor reports. Recording "" here would deny the root the loader
	// used and leave every module-root-relative key deriving from a fallback.
	s.setSources(newSources(l.sourceRegistry))
	if l.syntheticRoot != "" {
		s.setModuleRoot(l.syntheticRoot)
	} else {
		s.setModuleRoot(l.moduleRoot)
	}

	// Seal the schema to prevent further mutation
	s.seal()

	l.loadedSchemas[sourceID] = s
	l.schemaByName[s.Name()] = s

	return s, nil
}

// duplicateSchemaIssue reports the schema declared at span as a second schema
// of the name prior declares.
func duplicateSchemaIssue(name string, span location.Span, prior Schema) diag.Issue {
	return diag.NewIssue(diag.Error, diag.E_DUPLICATE_SCHEMA,
		fmt.Sprintf("schema name %q is already declared by %s; a load holds one schema per name",
			name, prior.SourceID())).
		WithSpan(span).
		WithDetail(diag.DetailKeySchemaName, name).
		WithRelated(diag.RelatedInfo{
			Span:    prior.Span(),
			Message: fmt.Sprintf("%q is declared here", prior.Name()),
		}).Build()
}

// rejectDisallowedImports reports whether the load context structurally
// disallows imports (string sources, isolated analysis blocks) and the source
// declares any: it collects the single E_IMPORT_NOT_ALLOWED rejection and
// returns true, so the caller marks the declared aliases deferred and skips
// loading. It returns false when imports may load normally. All other
// declaration-level validation — duplicate aliases, collisions with local
// names — is owned by the completer; resolution-level validation (duplicate
// resolved SourceIDs) is owned by the resolver, in validateResolvedImports.
func (l *loader) rejectDisallowedImports(m *model) bool {
	if l.disallowImports && len(m.Imports) > 0 {
		// Per spec: single E_IMPORT_NOT_ALLOWED issue with import_count detail,
		// positioned at the first import declaration.
		l.collector.Collect(diag.NewIssue(diag.Error, diag.E_IMPORT_NOT_ALLOWED,
			"import declarations are not allowed in this context").
			WithSpan(m.Imports[0].Span).
			WithDetail(diag.DetailKeyImportCount, strconv.Itoa(len(m.Imports))).Build())
		return true
	}
	return false
}

// loadImports loads all imported schemas. Content failures (unresolvable
// paths, escapes, failed compiles) are collected as diagnostics at their
// declarations and recorded per declaration — every independent failure is
// reported in one pass — so the error return carries only cancellation.
func (l *loader) loadImports(ctx context.Context, sourceID location.SourceID, m *model) error {
	if !l.hasImportRoot() && len(m.Imports) > 0 {
		// Without a root, we can only resolve relative imports
		// from file-based sources
		if !sourceID.IsFilePath() {
			root, origin := l.loaderRoot()
			l.collector.Collect(importResolveIssue(root, origin,
				"cannot resolve imports without a module root", nil))
			// Nothing can be probed; mark every alias failed so completion
			// defers references through them instead of re-reporting the
			// same root cause per declaration.
			l.markUnboundImportsFailed(m.Imports)
			return nil
		}
	}

	for _, imp := range m.Imports {
		// Check for cancellation before each import (/19)
		// Per, cancellation is returned as error, not collected as diagnostic.
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("load cancelled: %w", err)
		}
		// An alias binds once (keep-first): a later declaration of an
		// already-bound alias is skipped entirely — not loaded, not resolved,
		// not tracked. The completer's duplicate-alias diagnostic is the sole
		// report for it. A broken path on a skipped declaration is
		// intentionally not probed: its root cause is the duplicate alias,
		// not the path.
		if l.aliasBound(imp.Alias) {
			continue
		}
		if imp.PathRefused {
			l.markImportFailed(imp)
			continue
		}
		if err := l.loadImport(ctx, sourceID, imp); err != nil {
			return err // propagate cancellation
		}
	}

	// Check for duplicate imports by resolved SourceID (not raw path):
	// two different import paths may resolve to the same canonical file.
	// Runs even when some imports failed — it validates the ones that did
	// resolve.
	l.validateResolvedImports(m.Imports)

	return nil
}

// aliasBound reports whether an import alias already has a binding (resolved or
// failed) for the current schema. loadImport routes each attempted declaration
// into exactly one binding, and aliasBound gates re-attempts of an already-bound
// alias before they reach loadImport (keep-first).
func (l *loader) aliasBound(alias string) bool {
	_, ok := l.imports.byAlias[alias]
	return ok
}

// markImportFailed records a declaration whose import failed before resolving
// to a file (unresolvable path, escape, or registration failure) — so it has no
// SourceID. The alias stays bound, keeping later declarations of the same alias
// inert and surfacing to the completer as a deferred entry. A compile failure,
// which does have a resolved SourceID, uses [loader.reportFailedCompile].
func (l *loader) markImportFailed(imp *importDecl) {
	l.imports.bind(importBinding{decl: imp, failed: true})
}

// markUnboundImportsFailed marks every not-yet-bound alias failed (keep-first:
// an already-bound alias is left as-is). Used when imports are categorically
// rejected (disallowed) or unresolvable as a group (no module root), so the
// completer defers references through them instead of re-reporting per site.
func (l *loader) markUnboundImportsFailed(imports []*importDecl) {
	for _, imp := range imports {
		if !l.aliasBound(imp.Alias) {
			l.markImportFailed(imp)
		}
	}
}

// reportFailedCompile records a declaration as failed-with-SourceID and collects the
// importer's own E_UPSTREAM_FAIL at its declaration: each importer of a broken
// source reports its own failure, while the broken source's own diagnostics
// were collected once (by the first attempt — see the failedCompiles memo).
// The retained sourceID lets validateResolvedImports still see that two
// declarations name the same (broken) file.
func (l *loader) reportFailedCompile(imp *importDecl, sourceID location.SourceID) {
	l.imports.bind(importBinding{decl: imp, failed: true, sourceID: sourceID})
	l.collector.Collect(declarationDetails(diag.NewIssue(diag.Error, diag.E_UPSTREAM_FAIL,
		fmt.Sprintf("import %q failed to compile", imp.Path)), imp).Build())
}

// validateResolvedImports checks for two declarations that resolve to the same
// canonical file. Both successful imports and compile-failed ones participate
// (a compile failure retains its resolved SourceID), so a file imported twice
// is reported as a duplicate even when that file is itself broken. A
// declaration that is not bound, or whose failure came before its file was
// registered (no SourceID), is skipped. Declarations are visited in
// source order — the declaration-keyed binding map is consulted, never iterated — so
// the blamed declaration, its span, and the first/duplicate detail pair are
// deterministically the later declaration's, independent of map iteration
// order. All duplicates are reported; findings are diagnostics, so there is
// nothing to return.
func (l *loader) validateResolvedImports(imports []*importDecl) {
	seenSourceIDs := make(map[location.SourceID]importBinding)
	for _, imp := range imports {
		binding, found := l.imports.byDecl[imp]
		if !found || binding.sourceID.IsZero() {
			// Not bound (a later declaration of an alias already bound
			// takes no binding — the completer's duplicate-alias check is
			// its report), or a failure before the file was registered,
			// which leaves no SourceID to compare.
			continue
		}
		if existing, dup := seenSourceIDs[binding.sourceID]; dup {
			l.collector.Collect(duplicateImportIssue(existing.decl, binding.decl, binding.sourceID))
			continue
		}
		seenSourceIDs[binding.sourceID] = binding
	}
}

// bindIfKnown binds imp to the schema this load already compiled for sourceID,
// or refuses imp: a source still loading, or a prior compile failure in this
// load. It returns true when it handled imp — bound it, or reported the refusal
// that fails it — and false when sourceID is not yet known, leaving imp for the
// caller to compile.
//
// The failed-compile memo is why a diamond over a broken import does not
// re-parse it per importer: the broken source's own diagnostics are collected
// once (by the first attempt that recursively loaded it), while every importer
// still reports its own E_UPSTREAM_FAIL here.
func (l *loader) bindIfKnown(imp *importDecl, sourceID location.SourceID) bool {
	if _, failed := l.failedCompiles[sourceID]; failed {
		l.reportFailedCompile(imp, sourceID)
		return true
	}
	if l.loadingSchemas[sourceID] {
		l.failImportCycle(imp, sourceID)
		return true
	}
	loaded, ok := l.loadedSchemas[sourceID]
	if !ok {
		return false
	}
	l.imports.bind(importBinding{sourceID: sourceID, schema: loaded, decl: imp})
	return true
}

// failImportCycle fails imp, which closes a cycle through sourceID, with no
// E_UPSTREAM_FAIL since nothing failed to compile. The binding keeps that SourceID,
// so a second declaration of it draws validateResolvedImports' duplicate import, not
// a second cycle.
func (l *loader) failImportCycle(imp *importDecl, sourceID location.SourceID) {
	repeated := false
	for _, b := range l.imports.byDecl {
		if b.sourceID == sourceID {
			repeated = true
			break
		}
	}
	l.imports.bind(importBinding{decl: imp, failed: true, sourceID: sourceID})
	if !repeated {
		root, origin := l.loaderRoot()
		l.collector.Collect(importCycleIssue(root, origin, imp))
	}
}

// loadImport loads a single imported schema. A content failure is
// collected at the declaration and the declaration recorded as failed; the
// error return carries only cancellation.
func (l *loader) loadImport(ctx context.Context, sourceID location.SourceID, imp *importDecl) error {
	if err := source.CheckImportPath(imp.Path); err != nil {
		root, origin := l.loaderRoot()
		l.collector.Collect(importPathRefusedIssue(root, origin, imp, err))
		l.markImportFailed(imp)
		return nil
	}
	relativePath, err := l.resolveImportToRelative(sourceID, imp.Path)
	if err != nil {
		if errors.Is(err, errNoHostPath) {
			l.collector.Collect(diag.NewIssue(diag.Fatal, diag.E_INTERNAL,
				fmt.Sprintf("resolve import %q: %v", imp.Path, err)).WithSpan(imp.Span).Build())
			l.markImportFailed(imp)
			return nil
		}
		root, origin := l.loaderRoot()
		l.collector.Collect(importResolveIssue(root, origin,
			fmt.Sprintf("cannot resolve import %q: %v", imp.Path, err), imp))
		l.markImportFailed(imp)
		return nil
	}

	content, importSourceID, bound, err := l.findImport(source.ImportFileName(relativePath), imp)
	if err != nil {
		l.reportFindFailure(imp, err)
		l.markImportFailed(imp)
		return nil
	}
	if bound {
		return nil
	}

	// Register the source if not already registered
	if _, exists := l.sourceContent[importSourceID]; !exists {
		if err := l.sourceRegistry.Register(importSourceID, content); err != nil {
			l.collector.Collect(diag.NewIssue(diag.Fatal, diag.E_INTERNAL,
				fmt.Sprintf("register import source: %v", err)).Build())
			l.markImportFailed(imp)
			return nil
		}
		l.sourceContent[importSourceID] = content
	}

	// Recursively load the imported schema
	s, err := l.loadSource(ctx, importSourceID, content)
	if err != nil {
		return err // propagate cancellation
	}
	if s.IsZero() {
		l.failedCompiles[importSourceID] = struct{}{}
		l.reportFailedCompile(imp, importSourceID)
		return nil
	}

	// Store the resolved import information for later wiring to the schema's Import objects
	l.imports.bind(importBinding{
		sourceID: importSourceID,
		schema:   s,
		decl:     imp,
	})

	return nil
}

// errNoHostPath reports a file-backed source the loader never recorded reading,
// which leaves its relative imports nothing to resolve against.
var errNoHostPath = errors.New("no host path recorded for the importing source")

// resolveImportToRelative resolves an import path to a path relative to the
// module root. importPath has passed [source.CheckImportPath].
func (l *loader) resolveImportToRelative(sourceID location.SourceID, importPath string) (string, error) {
	// Relative import (./foo or ../bar)
	if strings.HasPrefix(importPath, "./") || strings.HasPrefix(importPath, "../") {
		// Under a synthetic root a source's key is its identity past the root,
		// so a relative import resolves against the key's directory, as text.
		if key, ok := l.syntheticKey(sourceID); ok {
			return source.ImportKeyText(key, importPath), nil
		}
		if !sourceID.IsFilePath() {
			return "", errors.New("relative imports require a file-based source or a synthetic root")
		}
		// The importer's host path, never its identity: NFC and the separator
		// rewrite can leave the identity's bytes naming no file.
		importer, ok := l.hostPaths[sourceID]
		if !ok {
			return "", fmt.Errorf("%w: %s", errNoHostPath, sourceID)
		}
		// Under a module root the path resolves as text against the importer's
		// place under the root, as under a synthetic root, so a path that climbs
		// above the root and comes back in by the root's name still leaves it,
		// and the sandbox refuses it. The target is the file with its extension,
		// so a path spelling an ancestor of the root names that ancestor's
		// sibling file and escapes.
		if l.moduleRoot != "" {
			place, err := filepath.Rel(l.moduleRoot, importer)
			if err != nil {
				return "", fmt.Errorf("compute relative path: %w", err)
			}
			return filepath.FromSlash(source.ImportKeyText(filepath.ToSlash(place), importPath)), nil
		}

		// No module root - return absolute path for legacy compatibility
		return source.ImportFileName(filepath.Join(filepath.Dir(importer), importPath)), nil
	}

	// Module-style import (just a path like "common/types"). A synthetic root
	// stands in for the module root here.
	if !l.hasImportRoot() {
		return "", errors.New("module-style imports require a module root")
	}

	return importPath, nil
}

// syntheticKey returns the key a synthetic-root load registered id under: its
// identity past the root. It reports false for every other identity.
func (l *loader) syntheticKey(id location.SourceID) (string, bool) {
	if l.syntheticRoot == "" || id.IsFilePath() {
		return "", false
	}
	return strings.CutPrefix(id.String(), l.syntheticRoot+"/")
}

// findImport finds the source the import candidate names, in one order
// whatever the load holds. Under a module root the sandbox judges the candidate
// first, so a path it refuses is refused whatever the load holds for it. Only
// then is the candidate's identity derived, once, and asked of each table in
// turn: a schema still loading, failed or compiled (bound reports that
// [loader.bindIfKnown] handled imp), content the load holds, and last the file
// under the root, read through the sandbox. A load with no module root has no
// sandbox and reads no file. Every read is bounded and non-blocking.
func (l *loader) findImport(candidate string, imp *importDecl) (content []byte, id location.SourceID, bound bool, err error) {
	var sandbox *rootLoader
	onDisk := false
	if l.moduleRoot != "" {
		if sandbox, err = l.sandbox(); err != nil {
			return nil, location.SourceID{}, false, &rootOpenError{err: err}
		}
		if onDisk, err = sandbox.judge(candidate); err != nil {
			return nil, location.SourceID{}, false, err
		}
		// The identity follows the disk's spelling of a file that is there,
		// whichever source then binds the import, so the spelling is judged.
		if onDisk {
			if err := sandbox.spell.check(candidate, imp.Path); err != nil {
				return nil, location.SourceID{}, false, err
			}
		}
	} else if l.syntheticRoot == "" && filepath.IsAbs(candidate) {
		// With no root the import binds only from memory, and its identity
		// still follows the disk when the file is there. A stat the filesystem
		// refuses, as through a directory the process may not search, leaves
		// the spelling unknown, so it fails the import as the sandbox's does.
		_, statErr := os.Stat(candidate)
		switch {
		case statErr == nil:
			if err := l.hostSpell.check(candidate, imp.Path); err != nil {
				return nil, location.SourceID{}, false, err
			}
		case errors.Is(statErr, fs.ErrNotExist), errors.Is(hostpath.Classify(candidate, statErr), hostpath.ErrNotDirectory),
			hostpath.NameTooLong(statErr):
		default:
			return nil, location.SourceID{}, false, &importReadError{err: statErr}
		}
	}

	if l.syntheticRoot != "" && source.KeyLeavesRoot(candidate) {
		// The synthetic root's boundary, judged on the key's text, as a module
		// root that is not on disk judges a path.
		return nil, location.SourceID{}, false, &pathEscapeError{path: candidate}
	}

	id, host, idErr := l.inMemorySource(candidate)
	if idErr == nil {
		if l.bindIfKnown(imp, id) {
			return nil, id, true, nil
		}
		if content, ok := l.sourceContent[id]; ok {
			return content, id, false, nil
		}
	}

	switch {
	case l.cfg.sourcesOnly:
		// The in-memory set is the whole universe: a miss is never a read.
		return nil, location.SourceID{}, false, errors.New("not among the pre-registered sources")
	case sandbox == nil:
		return nil, location.SourceID{}, false, errors.New(
			"not among the pre-registered sources, and no module root is in play")
	case sandbox.absent != nil:
		// A root that is not on disk holds no file, so the path names nothing.
		return nil, location.SourceID{}, false, fmt.Errorf("import file %q not found: the module root is not on disk", candidate)
	case !onDisk:
		return nil, location.SourceID{}, false, fmt.Errorf("import file %q not found", candidate)
	case idErr != nil:
		// The file is there and the load cannot name it, as an entry file at
		// that path fails.
		return nil, location.SourceID{}, false, &importReadError{err: idErr}
	}
	content, err = sandbox.readFile(candidate)
	if err != nil {
		return nil, location.SourceID{}, false, err
	}
	l.hostPaths[id] = host
	return content, id, false, nil
}

// reportFindFailure collects the issue for imp's failed [loader.findImport]:
// E_PATH_ESCAPE for a path the sandbox refuses, E_LOAD_SOURCE_TOO_LARGE, a
// Fatal E_LOAD_IO_FAILURE for a root that cannot be opened (once a load) and
// for a read the filesystem failed, and E_IMPORT_RESOLVE for a path that names
// nothing.
func (l *loader) reportFindFailure(imp *importDecl, err error) {
	root, origin := l.loaderRoot()
	if escape, ok := errors.AsType[*pathEscapeError](err); ok {
		l.collector.Collect(pathEscapeIssue(root, origin, imp, escape))
		return
	}
	if tooLarge, ok := errors.AsType[*sourceTooLargeError](err); ok {
		l.collector.Collect(sourceTooLargeIssue(tooLarge, imp))
		return
	}
	if _, ok := errors.AsType[*rootOpenError](err); ok { //nolint:errcheck // type check only, value unused
		if !l.rootReported {
			l.rootReported = true
			l.collector.Collect(readFailureIssue(fmt.Sprintf("cannot open the module root %q for import %q: %v", l.rootName, imp.Path, rootCause(err)), imp))
		}
		return
	}
	if _, ok := errors.AsType[*importReadError](err); ok { //nolint:errcheck // type check only, value unused
		l.collector.Collect(readFailureIssue(fmt.Sprintf("cannot read import %q: %v", imp.Path, err), imp))
		return
	}
	l.collector.Collect(importResolveIssue(root, origin,
		fmt.Sprintf("cannot read import %q: %v", imp.Path, err), imp))
}

// resolvedSource is one resolution of a path: its identity and its spelling
// on disk.
type resolvedSource struct {
	id   location.SourceID
	host string
}

// resolveSource resolves p once per load. Pre-registration, the in-memory lookup
// and the sandboxed read all derive an identity for one path, and each receives
// the one answer the filesystem gave.
func (l *loader) resolveSource(p string) (location.SourceID, string, error) {
	if r, ok := l.resolved[p]; ok {
		return r.id, r.host, nil
	}
	id, host, err := location.ResolveSourcePath(p)
	if err != nil {
		// The refusal names p, the key joined to the root, once.
		return location.SourceID{}, "", err //nolint:wrapcheck // the refusal names p
	}
	l.resolved[p] = resolvedSource{id: id, host: host}
	return id, host, nil
}

// inMemorySourceID derives the SourceID for an in-memory source key or an
// import candidate resolved against the load's root.
//
// A synthetic root (see [WithSyntheticRoot]) takes precedence over the module
// root and produces a synthetic identity: the normalized key joined to the root
// with a single "/". This branch runs first because a synthetic root is
// meaningful with an empty module root, and the module-root branch below would
// otherwise re-derive a filesystem path from the working directory.
//
// Every other key is resolved as a host path, a relative one against the
// module root. Pre-registration, entry selection and [loader.findImport] all resolve
// the same path, so they derive one SourceID for one file however it is spelled.
func (l *loader) inMemorySourceID(key string) (location.SourceID, error) {
	id, _, err := l.inMemorySource(key)
	return id, err
}

// inMemorySource is inMemorySourceID plus the host path the identity was
// derived from; the path is empty for a synthetic key.
func (l *loader) inMemorySource(key string) (location.SourceID, string, error) {
	if l.syntheticRoot != "" {
		// Every derivation site reaches this line, so one key gives one identity.
		normalized, err := source.NormalizeSyntheticKey(key)
		if err != nil {
			return location.SourceID{}, "", fmt.Errorf("under synthetic root %s: %w", l.syntheticRoot, err)
		}
		// The joined string is never cleaned: path.Clean would collapse the
		// root's "//".
		id, err := location.NewSourceID(l.syntheticRoot + "/" + normalized)
		if err != nil {
			return location.SourceID{}, "", fmt.Errorf("under synthetic root %s: %w", l.syntheticRoot, err)
		}
		return id, "", nil
	}

	switch {
	case key == "":
		return location.SourceID{}, "", location.ErrEmptyPath
	case hostpath.NamesDirectory(key), filepath.Base(key) == ".", filepath.Base(key) == "..":
		return location.SourceID{}, "", source.DirectoryKeyError(key) //nolint:wrapcheck // the refusal names the key
	}
	hostKey := key
	if !filepath.IsAbs(key) && l.moduleRoot != "" {
		hostKey = filepath.Join(l.moduleRoot, key)
	}
	id, host, err := l.resolveSource(hostKey)
	if err != nil {
		return location.SourceID{}, "", err
	}
	return id, host, nil
}

// normalizeSyntheticRoot validates cfg's synthetic root and returns the value
// the derivation sites use, or "" when the option was not passed. A root makes
// the load sources-only: it names every identity the load mints, so the given
// sources are every source it reads.
func normalizeSyntheticRoot(cfg *loadConfig) (string, error) {
	if !cfg.syntheticRootSet {
		return "", nil
	}
	root, err := syntheticRootForm(cfg.syntheticRoot)
	if err != nil {
		return "", fmt.Errorf("invalid synthetic root %q: %w", cfg.syntheticRoot, err)
	}
	cfg.sourcesOnly = true
	return root, nil
}

// stringScheme is the scheme of the identity [LoadString] mints.
const stringScheme = "string"

// syntheticRootForm returns the one form of root, with its scheme in lower
// case, its text in NFC and its path cleaned. It refuses a root that is not
// scheme://authority with an optional path, a one-letter or "string" scheme,
// text that is not UTF-8, an authority of "." or "..", a character
// [rootCharacterFault] refuses, and a path that climbs above the authority.
func syntheticRootForm(root string) (string, error) {
	scheme, rest, ok := strings.Cut(root, "://")
	if !ok || !isURIScheme(scheme) {
		return "", errors.New("a synthetic root has the form scheme://authority, such as embedded://app")
	}
	scheme = strings.ToLower(scheme)
	switch {
	case len(scheme) == 1:
		return "", errors.New("the root's scheme is one letter, which reads as a drive; a scheme of two characters or more is no host path")
	case scheme == stringScheme:
		return "", errors.New("the scheme string names a LoadString source; a root takes another scheme")
	}
	if !utf8.ValidString(rest) {
		return "", errors.New("the root is not valid UTF-8")
	}
	// NFC first, as source.NormalizeSyntheticKey applies it to a key: two
	// spellings of one root mint one identity, and NFC can make a refused character.
	rest = norm.NFC.String(rest)
	authority, rootPath, _ := strings.Cut(rest, "/")
	switch authority {
	case "":
		return "", errors.New("the root names no authority after its scheme")
	case ".", "..":
		return "", fmt.Errorf("the root's authority is the dot segment %q, which names nothing", authority)
	}
	if fault := rootCharacterFault(authority, false); fault != "" {
		return "", errors.New(fault)
	}
	if fault := rootCharacterFault(rootPath, true); fault != "" {
		return "", errors.New(fault)
	}
	form := scheme + "://" + authority
	switch cleaned := path.Clean(strings.TrimLeft(rootPath, "/")); {
	case cleaned == ".":
	case cleaned == ".." || strings.HasPrefix(cleaned, "../"):
		return "", errors.New("the root's path climbs above its authority")
	default:
		form += "/" + cleaned
	}
	return form, nil
}

// rootMarks are the marks RFC 3986 admits in a registered name and in a path
// segment beside letters and digits: its unreserved marks and its sub-delims.
const rootMarks = "-._~!$&'()*+,;="

// rootCharacterFault describes the first character of text that RFC 3986 admits
// in no registered name, or with inPath in no path, or returns "". Narrower
// than the RFC, it admits no percent escape; wider, a character past ASCII that
// [strconv.IsPrint] reports printable, as a synthetic identity holds alone.
func rootCharacterFault(text string, inPath bool) string {
	for _, r := range text {
		switch {
		case r >= utf8.RuneSelf && strconv.IsPrint(r):
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || strings.ContainsRune(rootMarks, r):
		case inPath && (r == '/' || r == ':' || r == '@'):
		case r == ':' || r == '@':
			return fmt.Sprintf("the root's authority holds %q; a root names no user and no port", r)
		default:
			return fmt.Sprintf("the root holds %q; after its scheme a root holds letters, digits, / and the marks - . _ ~ ! $ & ' ( ) * + , ; =, with : and @ in its path alone, and printable characters past ASCII, so no space, control or format character, backslash, percent escape, query or fragment", r)
		}
	}
	return ""
}

// isURIScheme reports whether s is a URI scheme as RFC 3986 section 3.1 spells
// one: a letter, then letters, digits, "+", "-" and ".".
func isURIScheme(s string) bool {
	if s == "" || !isASCIILetter(s[0]) {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if !isASCIILetter(c) && (c < '0' || c > '9') && c != '+' && c != '-' && c != '.' {
			return false
		}
	}
	return true
}

func isASCIILetter(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}
