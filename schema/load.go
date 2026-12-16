package schema

import (
	"cmp"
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
	"syscall"
	"unicode"
	"unicode/utf8"

	"github.com/simon-lentz/yammm/internal/hostpath"
	"github.com/simon-lentz/yammm/internal/loadopt"
	"github.com/simon-lentz/yammm/internal/moduleroot"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/diagbuild"
	"github.com/simon-lentz/yammm/internal/source"
	"github.com/simon-lentz/yammm/location"
)

func errorToFatalIssue(err error) diag.Issue {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return diagbuild.Cancelled(err, err.Error()).Build()
	}
	return diag.NewIssue(diag.Fatal, diag.E_LOAD_IO_FAILURE, err.Error()).Build()
}

// fatalErr returns the error of a load that err stopped: the failures prior holds, and a Fatal issue for err,
// which joins them past loadIssueLimit.
func fatalErr(err, prior error) error {
	c := diag.NewCollector(diag.NoLimit)
	if re, ok := errors.AsType[*diag.ResultError](prior); ok {
		c.Merge(re.Result)
	}
	c.Collect(errorToFatalIssue(err))
	return c.Err()
}

// issueErr returns the error of a load that stops, before any source is parsed, on an issue its author
// corrects.
func issueErr(issue diag.Issue) error {
	c := diag.NewCollector(diag.NoLimit)
	c.Collect(issue)
	return c.Err()
}

// rootLoader provides sandboxed file access for imports. os.Root checks a path as it opens it, so nothing can
// change between the check and the use.
type rootLoader struct {
	root *os.Root
	// absent is the kernel's answer for a module root that is not on disk. Such a root holds no file and no
	// link, so a path under it is judged on its text.
	absent error
	spell  spellings
	// escapes is the error os.Root wraps when it refuses a path that would leave the root, so a refusal is
	// recognized by identity and never by its text.
	escapes error
}

// newRootLoader refuses a root that is not a directory before opening it, since os.OpenRoot on a FIFO blocks
// until a writer attaches. Every error is an *fs.PathError naming moduleRoot.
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

// escapeRefusal returns the one error root wraps for every path that leaves it, or nil when root answers the
// parent directory otherwise. os.Root refuses that name on its text, before any system call.
func escapeRefusal(root *os.Root) error {
	_, err := root.Stat("..")
	if pe, ok := errors.AsType[*fs.PathError](err); ok {
		return pe.Err
	}
	return nil
}

func statRoot(moduleRoot string) error {
	info, err := os.Stat(moduleRoot)
	if err == nil && !info.IsDir() {
		err = &fs.PathError{Op: "open", Path: moduleRoot, Err: hostpath.ErrNotDirectory}
	}
	return err
}

// judge asks the sandbox about one import candidate before anything answers for it, and reports whether a
// file is there. "Nothing is there" is no error, since an in-memory source need not be on disk.
func (rl *rootLoader) judge(candidate string) (onDisk bool, err error) {
	if !filepath.IsLocal(candidate) {
		return false, &pathEscapeError{path: candidate}
	}
	if rl.absent != nil {
		return false, nil //nolint:nilerr // an absent root holds no file; openAtStart reports its error, and a plain root's load may name sources not on disk
	}
	// Stat follows a link at the leaf, so one that leaves the root is refused here as the open would refuse
	// it.
	clean := filepath.Clean(candidate)
	_, err = rl.root.Stat(clean)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, fs.ErrNotExist) && !errors.Is(hostpath.ClassifyIn(rl.root, clean, err), hostpath.ErrNotDirectory):
		// Windows answers a path under a regular file as missing, so a miss is judged by the first element
		// above it that exists.
		return false, nil
	case hostpath.NameTooLong(err):
		return false, nil
	}
	return false, rl.handleOpenError(err, candidate)
}

// openFile opens a regular file relative to the module root. It returns a [pathEscapeError] for a path that
// leaves the root, and [hostpath.ErrNotRegularFile] for anything but a regular file.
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

// maxSchemaSourceBytes stops a stray large file from being read whole before anything can refuse it.
const maxSchemaSourceBytes = 16 << 20

// readAtMost reads one byte past limit, so a source exactly at it is legal.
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

// sourceTooLargeError is a schema file over maxSchemaSourceBytes. It is the schema's to correct, so a load
// reports it as an Error and not as a Fatal I/O failure.
type sourceTooLargeError struct{ what string }

func (e *sourceTooLargeError) Error() string {
	return fmt.Sprintf("%s is larger than %d bytes, the most a schema source may hold", e.what, maxSchemaSourceBytes)
}

// sourceTooLargeIssue builds E_LOAD_SOURCE_TOO_LARGE for err. imp is nil for the entry.
func sourceTooLargeIssue(err *sourceTooLargeError, imp *importDecl) diag.Issue {
	b := diag.NewIssue(diag.Error, diag.E_LOAD_SOURCE_TOO_LARGE, err.Error())
	if imp != nil {
		b = declarationDetails(b, imp)
	}
	return b.Build()
}

func moduleRootRefusal(root string, err error) error {
	return fmt.Errorf("invalid module root %q: %w", root, rootCause(err))
}

// rootCause returns err without the path it names, so a message that names the path names it once.
func rootCause(err error) error {
	if ue, ok := errors.AsType[*hostpath.UTF8Error](err); ok {
		return ue.Cause() //nolint:wrapcheck // the refusal without its path, which the caller names
	}
	if pe, ok := errors.AsType[*fs.PathError](err); ok {
		return pe.Err
	}
	return err
}

// importReadError is a failed read of an import that the filesystem answered, not one whose path names
// nothing.
type importReadError struct{ err error }

func (e *importReadError) Error() string { return e.err.Error() }
func (e *importReadError) Unwrap() error { return e.err }

// rootOpenError is a module root that could not be opened, which fails every import that needs it.
type rootOpenError struct{ err error }

func (e *rootOpenError) Error() string { return e.err.Error() }
func (e *rootOpenError) Unwrap() error { return e.err }

func readFailureIssue(message string, imp *importDecl) diag.Issue {
	return declarationDetails(diag.NewIssue(diag.Fatal, diag.E_LOAD_IO_FAILURE, message), imp).Build()
}

// readSourceFile opens path through its typed spelling ([hostpath.Text]), so a link that reaches a descriptor
// is read through. The host's name for the descriptor's file may reach no file or another one.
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

// spellings judges an import's text against the entry names its directories hold. A case-insensitive or
// normalizing filesystem finds a file for more than one spelling, and a load would key it under each.
type spellings struct {
	open  func(dir string) (*os.File, error)
	names map[string][]string
}

// check refuses candidate, a file on disk, when an element importPath spells is not its directory's entry
// byte for byte. The importer's own directory is not the import's to spell.
func (sp *spellings) check(candidate, importPath string) error {
	var elems [][2]string // directory, element; the leaf first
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
				// The two names fold alike and can print alike, so each is escaped to ASCII.
				return fmt.Errorf("it spells %s, which the disk spells %s", strconv.QuoteToASCII(elem), strconv.QuoteToASCII(name))
			}
		}
		return fmt.Errorf("it spells %q, which its directory holds under no entry of that name", elem)
	}
	return nil
}

// caselessKey is s under Unicode's canonical caseless match (D145), as a filesystem that folds fully finds a
// file. The orbit step is for Cherokee, whose two cases x/text's fold swaps.
func caselessKey(fold cases.Caser, s string) string {
	folded := fold.String(norm.NFD.String(s))
	var b strings.Builder
	b.Grow(len(folded))
	for _, r := range folded {
		b.WriteRune(leastOfOrbit(r))
	}
	return norm.NFD.String(b.String())
}

// leastOfOrbit returns the least simple-fold equivalent of r that shares its canonical combining class. A
// member of another class, such as U+0345 in iota's orbit, would move under the final decomposition.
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

// namedElements counts the elements importPath spells by name, so not a leading "..".
func namedElements(importPath string) int {
	n := 0
	for elem := range strings.SplitSeq(path.Clean(importPath), "/") {
		if elem != ".." && elem != "." {
			n++
		}
	}
	return n
}

// dirNames lists dir once a load. Only a listing judges a link's own name, since a resolver of the whole path
// answers with its target's.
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

// readFile returns a [pathEscapeError] for a path that leaves the root, a plain error for one that names
// nothing, a [sourceTooLargeError], and an [importReadError] for every other failure.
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

// handleOpenError converts the error of a path [rootLoader.judge] took as local, so an escape or a walk past
// the link limit is judged by [rootLoader.walkLinks]. A path that names nothing is the schema's to correct, and
// any other answer is an [importReadError].
func (rl *rootLoader) handleOpenError(err error, requestedPath string) error {
	if rl.escapes != nil && errors.Is(err, rl.escapes) {
		return &pathEscapeError{path: requestedPath, link: cmp.Or(rl.walkLinks(requestedPath), linkOutward)}
	}
	// os.Root answers ELOOP at the link past rootMaxLinks without reading its target.
	if errors.Is(err, syscall.ELOOP) {
		if link := rl.walkLinks(requestedPath); link != 0 {
			return &pathEscapeError{path: requestedPath, link: link}
		}
		return &importReadError{err: fmt.Errorf("open import file %q: %w", requestedPath, err)}
	}

	// Windows answers a file in the way as a missing path, and ClassifyIn as "not a directory" on every host.
	err = hostpath.ClassifyIn(rl.root, filepath.Clean(requestedPath), err)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("import file %q not found", requestedPath)
	case errors.Is(err, hostpath.ErrNotDirectory):
		return fmt.Errorf("open import file %q: %w", requestedPath, err)
	}
	return &importReadError{err: fmt.Errorf("open import file %q: %w", requestedPath, err)}
}

func pathElements(p string) []string {
	return strings.FieldsFunc(p, func(r rune) bool { return r == '/' || r == filepath.Separator })
}

// rootMaxLinks is the number of symbolic links os.Root follows in one path (rootMaxSymlinks in package os).
const rootMaxLinks = 8

// maxWalkLinks bounds [rootLoader.walkLinks] as filepath.EvalSymlinks bounds its own walk, so a cycle ends.
const maxWalkLinks = 255

// linkRefusal is what refuses a path whose text stays under the root.
type linkRefusal int

const (
	// linkOutward: a relative link leads out, and a root holding its target takes the path.
	linkOutward linkRefusal = iota + 1
	// linkAbsolute: a link's target is absolute, which every root refuses.
	linkAbsolute
	// linkTooMany: the walk leaves the root and meets more links than os.Root follows, so every root refuses it.
	linkTooMany
)

// walkLinks walks rel from the root as os.Root does, on past the root and past rootMaxLinks to maxWalkLinks,
// and reports what refuses it. It returns zero for a walk that never leaves the root.
func (rl *rootLoader) walkLinks(rel string) linkRefusal {
	root, err := filepath.EvalSymlinks(rl.root.Name())
	if err != nil {
		return 0
	}
	rootInfo, err := os.Stat(root)
	if err != nil {
		return 0
	}
	dir := root
	// seeking: the walk follows an absolute target from its volume and has not reached the root.
	links, left, seeking := 0, false, false
	verdict := func() linkRefusal {
		switch {
		case !left && !seeking:
			return 0
		case links > rootMaxLinks:
			return linkTooMany
		}
		return linkOutward
	}
	pending := pathElements(filepath.Clean(rel))
	for len(pending) > 0 {
		elem := pending[0]
		pending = pending[1:]
		switch elem {
		case ".":
			continue
		case "..":
			dir = filepath.Dir(dir)
		default:
			next := filepath.Join(dir, elem)
			info, err := os.Lstat(next)
			if err != nil {
				return verdict()
			}
			if info.Mode()&fs.ModeSymlink == 0 {
				dir = next
				break
			}
			if links++; links > maxWalkLinks {
				return verdict()
			}
			target, err := os.Readlink(next)
			if err != nil {
				return verdict()
			}
			if vol := filepath.VolumeName(target); filepath.IsAbs(target) || vol != "" || (target != "" && os.IsPathSeparator(target[0])) {
				if links <= rootMaxLinks {
					return linkAbsolute
				}
				dir, seeking = vol+string(filepath.Separator), true
				target = target[len(vol):]
			}
			pending = append(pathElements(target), pending...)
			continue
		}
		switch {
		case !seeking:
			left = left || !withinDir(root, dir)
		case sameDir(dir, rootInfo):
			dir, seeking = root, false
		}
	}
	return verdict()
}

// withinDir reports whether p is dir or names a path under it, by text.
func withinDir(dir, p string) bool {
	return p == dir || strings.HasPrefix(p, strings.TrimSuffix(dir, string(filepath.Separator))+string(filepath.Separator))
}

func sameDir(p string, dir fs.FileInfo) bool {
	info, err := os.Stat(p)
	return err == nil && os.SameFile(info, dir)
}

func (rl *rootLoader) Close() error {
	if rl.root == nil {
		return nil
	}
	if err := rl.root.Close(); err != nil {
		return fmt.Errorf("close module root: %w", err)
	}
	return nil
}

// pathEscapeError is an import path the module root refuses. link is zero for a path whose text leaves the
// root.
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

// Load loads the schema file at path, whose extension is not checked. A relative import resolves from its
// importer's directory, and a module-style import under the module root: [WithModuleRoot]'s, else the nearest
// ancestor holding a yammm.mod marker, else the entry's directory. Load takes [WithModuleRoot] and
// [WithWarnings]. A load that fails returns a zero Schema and a *[diag.ResultError], or an error naming an
// option Load does not take.
func Load(ctx context.Context, path string, opts ...Option) (Schema, error) {
	if ctx == nil {
		panic("schema.Load: nil context")
	}

	cfg := newLoadConfig(opts)
	cfg.startCapture()
	if err := cfg.refuse("Load", optModuleRoot, optImportsAllowed, optCaptureSources, optWarnings); err != nil {
		return Schema{}, err
	}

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

	// The root is canonical, as source paths are, so filepath.Rel compares the two.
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
	defer ldr.Close()
	if rootOrigin == diag.ModuleRootExplicit {
		if err := ldr.openAtStart(); err != nil {
			return Schema{}, err
		}
	}

	return ldr.finish(ldr.loadFile(ctx, sourceID, absPath, content))
}

// openAtStart opens the load's root before it reads a source. A root that can serve no import would otherwise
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

// LoadString loads a schema from a string, whose identity is "string://" followed by sourceName. It takes no
// import: the first import declaration draws one E_IMPORT_NOT_ALLOWED, the analysis continues, and no import
// is read. LoadString takes [WithWarnings] alone. It fails as [Load] does.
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

	// A string source has no directory to default a root to.
	ldr := newLoader(cfg, "", "", diag.ModuleRootNone)
	return ldr.finish(ldr.loadSource(ctx, sourceID, []byte(sourceCode)))
}

// LoadSourcesWithEntry loads a schema from in-memory sources, a map of paths to contents. A relative path
// resolves under [WithModuleRoot]'s root, else the working directory, or joins [WithSyntheticRoot]'s.
// entryPath names one of the sources, and when it is empty the first key in sorted order is the entry. It
// takes every [Option], but not [WithSyntheticRoot] with [WithModuleRoot], and fails as [Load] does.
func LoadSourcesWithEntry(ctx context.Context, sources map[string][]byte, entryPath string, opts ...Option) (Schema, error) {
	if ctx == nil {
		panic("schema.LoadSourcesWithEntry: nil context")
	}

	cfg := newLoadConfig(opts)
	cfg.startCapture()
	if cfg.gave(optSyntheticRoot) && cfg.gave(optModuleRoot) {
		return Schema{}, errors.New("schema.LoadSourcesWithEntry does not take the WithSyntheticRoot option with WithModuleRoot: the synthetic root stands in for the module root")
	}

	syntheticRoot, err := normalizeSyntheticRoot(cfg)
	if err != nil {
		return Schema{}, err
	}

	if len(sources) == 0 {
		return Schema{}, fatalErr(errors.New("no sources provided"), nil)
	}

	// A root that is not a directory is refused here, since no key under it has an identity. A missing root
	// loads.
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

	// Only a root the module's own programs give as explicit is opened at the start, as Load opens one. A
	// WithModuleRoot root may name keys of sources that are not on disk, so a missing one loads.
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
	defer ldr.Close()
	if moduleRoot != "" && cfg.moduleRootOrigin == diag.ModuleRootExplicit {
		if err := ldr.openAtStart(); err != nil {
			return Schema{}, err
		}
	}

	// In key order, so the report of two keys that name one source does not depend on map iteration.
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

	var selectedEntry string
	if entryPath != "" {
		selectedEntry = entryPath
	} else {
		selectedEntry = keys[0]
	}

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

// finish returns a load's outcome from its entry schema and the cancellation, if any, that stopped it.
func (l *loader) finish(s Schema, err error) (Schema, error) {
	if err != nil {
		return Schema{}, fatalErr(err, l.collector.Err())
	}
	if err := l.collector.Err(); err != nil {
		return Schema{}, err
	}
	return s, nil
}

// importBinding is one import declaration's resolution. A compile failure or a cycle keeps its sourceID, so
// [loader.validateResolvedImports] still sees two declarations that name one file.
type importBinding struct {
	decl     *importDecl
	failed   bool
	sourceID location.SourceID
	schema   Schema // zero for failures
}

// importBindings holds one schema load's bindings, and for each alias the first declaration that binds it. A
// declaration with no alias takes no alias's slot.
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

// loader handles one load. One goroutine runs it, so its maps take no lock.
type loader struct {
	cfg             *loadConfig
	moduleRoot      string
	rootName        string      // moduleRoot as a refusal names it: an explicit root as the caller typed it
	rootOrigin      string      // one of diag's ModuleRoot* origin values
	syntheticRoot   string      // normalized; empty for a load without one
	rootLoader      *rootLoader // nil until sandbox opens it
	rootErr         error       // the module root's open failure, met by every later import
	rootReported    bool
	hostSpell       spellings // for a load with no root
	sourceRegistry  *source.Registry
	collector       *diag.Collector
	disallowImports bool

	sourceContent  map[location.SourceID][]byte
	loadedSchemas  map[location.SourceID]Schema
	schemaByName   map[string]Schema
	loadingSchemas map[location.SourceID]bool         // for cycle detection
	imports        importBindings                     // the current schema's bindings
	failedCompiles map[location.SourceID]struct{}     // sources whose compile failed, so no importer parses one again
	hostPaths      map[location.SourceID]string       // the host path a file-backed source's relative imports resolve from
	read           map[location.SourceID]loadopt.Read // each source parsed or an import named
	resolved       map[string]resolvedSource          // by path
}

func newLoader(cfg *loadConfig, moduleRoot, syntheticRoot, rootOrigin string) *loader {
	sourceReg := cfg.sourceRegistry
	if sourceReg == nil {
		sourceReg = source.NewRegistry()
	}
	collector := diag.NewCollector(loadIssueLimit)
	collector.RouteWarnings(cfg.warnings)
	read := make(map[location.SourceID]loadopt.Read)
	if cfg.readOut != nil {
		*cfg.readOut = read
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
		hostPaths:       make(map[location.SourceID]string),
		read:            read,
		resolved:        make(map[string]resolvedSource),
		hostSpell:       spellings{open: os.Open},
	}
}

func (l *loader) hasImportRoot() bool {
	return l.moduleRoot != "" || l.syntheticRoot != ""
}

// sandbox returns the module root's sandbox, opened at the first call, or the error that open gave. A root
// that is not on disk is a sandbox that holds nothing.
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

func (l *loader) Close() error {
	if l.rootLoader != nil {
		return l.rootLoader.Close()
	}
	return nil
}

func (l *loader) loadFile(ctx context.Context, sourceID location.SourceID, absPath string, content []byte) (Schema, error) {
	if err := l.sourceRegistry.Register(sourceID, content); err != nil {
		l.collector.Collect(diag.NewIssue(diag.Fatal, diag.E_INTERNAL,
			fmt.Sprintf("register source %q: %v", absPath, err)).Build())
		return Schema{}, nil
	}

	l.sourceContent[sourceID] = content
	l.hostPaths[sourceID] = absPath

	return l.loadSource(ctx, sourceID, content)
}

// loadSource returns an error for a cancellation alone, and collects every other failure.
func (l *loader) loadSource(ctx context.Context, sourceID location.SourceID, content []byte) (Schema, error) {
	l.loadingSchemas[sourceID] = true
	r := l.read[sourceID]
	r.Host = l.hostPaths[sourceID]
	l.read[sourceID] = r

	defer func() {
		delete(l.loadingSchemas, sourceID)
	}()

	if err := ctx.Err(); err != nil {
		return Schema{}, fmt.Errorf("load cancelled: %w", err)
	}

	// The collector is shared across the load, so a schema is judged on the errors that it and its imports
	// add.
	gate := newErrorGate(l.collector)

	// A nested load that leaked its aliases would corrupt the parent's bindings.
	parentImports := l.imports
	l.imports = newImportBindings()
	defer func() {
		l.imports = parentImports
	}()

	if _, ok := l.sourceContent[sourceID]; !ok {
		if err := l.sourceRegistry.Register(sourceID, content); err != nil {
			l.collector.Collect(diag.NewIssue(diag.Fatal, diag.E_INTERNAL,
				fmt.Sprintf("register source %s: %v", sourceID, err)).Build())
			return Schema{}, nil
		}
		l.sourceContent[sourceID] = content
	}

	parser := newParser(sourceID, l.collector)
	m := parser.Parse(content)

	if m == nil {
		return Schema{}, nil
	}

	// A rejected import is never probed, and analysis proceeds so the source's other findings surface too.
	if l.rejectDisallowedImports(m) {
		l.markUnboundImportsFailed(m.Imports)
	} else if err := l.loadImports(ctx, sourceID, m); err != nil {
		return Schema{}, err
	}

	// The name is judged before completion, so two schemas of one name never meet in one completion.
	if prior, taken := l.schemaByName[m.Name]; taken {
		l.collector.Collect(duplicateSchemaIssue(m.Name, m.Span, prior))
		return Schema{}, nil
	}

	// A failed import becomes a deferred entry, so a reference through it draws no second report.
	resolvedImports := make(resolvedImportMap, len(l.imports.byAlias))
	for alias, decl := range l.imports.byAlias {
		if binding := l.imports.byDecl[decl]; binding.failed {
			resolvedImports[alias] = importResolution{deferred: true}
		} else {
			resolvedImports[alias] = importResolution{sourceID: binding.sourceID}
		}
	}

	s := completeModel(m, sourceID, l.collector, l.loadedSchemas, resolvedImports)

	if s.IsZero() {
		return Schema{}, nil
	}

	// The completer builds an Import only for an alias the loader bound.
	for imp := range s.Imports() {
		imp.setSchema(l.imports.byDecl[l.imports.byAlias[imp.Alias()]].schema)
	}

	// A failed import fails its importer too.
	if gate.tripped() {
		return Schema{}, nil
	}

	// A synthetic root is the root this load resolved module-style imports against.
	s.setSources(newSources(l.sourceRegistry))
	if l.syntheticRoot != "" {
		s.setModuleRoot(l.syntheticRoot)
	} else {
		s.setModuleRoot(l.moduleRoot)
	}

	s.seal()

	l.loadedSchemas[sourceID] = s
	l.schemaByName[s.Name()] = s

	return s, nil
}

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

// rejectDisallowedImports reports whether m declares an import in a load that takes none, and draws one
// E_IMPORT_NOT_ALLOWED when it does.
func (l *loader) rejectDisallowedImports(m *model) bool {
	if l.disallowImports && len(m.Imports) > 0 {
		l.collector.Collect(diag.NewIssue(diag.Error, diag.E_IMPORT_NOT_ALLOWED,
			"import declarations are not allowed in this context").
			WithSpan(m.Imports[0].Span).
			WithDetail(diag.DetailKeyImportCount, strconv.Itoa(len(m.Imports))).Build())
		return true
	}
	return false
}

// loadImports collects each import's failure at its declaration, and returns an error for a cancellation
// alone.
func (l *loader) loadImports(ctx context.Context, sourceID location.SourceID, m *model) error {
	if !l.hasImportRoot() && len(m.Imports) > 0 {
		// Without a root, only a file-based source resolves an import, a relative one.
		if !sourceID.IsFilePath() {
			root, origin := l.loaderRoot()
			l.collector.Collect(importResolveIssue(root, origin,
				"cannot resolve imports without a module root", nil))
			l.markUnboundImportsFailed(m.Imports)
			return nil
		}
	}

	for _, imp := range m.Imports {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("load cancelled: %w", err)
		}
		// A later declaration of a bound alias is not loaded, since the completer's duplicate-alias issue is
		// its report.
		if l.aliasBound(imp.Alias) {
			continue
		}
		if imp.PathRefused {
			l.markImportFailed(imp)
			continue
		}
		if err := l.loadImport(ctx, sourceID, imp); err != nil {
			return err
		}
	}

	// Two import paths may resolve to one file.
	l.validateResolvedImports(m.Imports)

	return nil
}

func (l *loader) aliasBound(alias string) bool {
	_, ok := l.imports.byAlias[alias]
	return ok
}

// markImportFailed binds a declaration whose import failed before it resolved to a file. The alias stays
// bound, so the completer defers references through it.
func (l *loader) markImportFailed(imp *importDecl) {
	l.imports.bind(importBinding{decl: imp, failed: true})
}

func (l *loader) markUnboundImportsFailed(imports []*importDecl) {
	for _, imp := range imports {
		if !l.aliasBound(imp.Alias) {
			l.markImportFailed(imp)
		}
	}
}

// reportFailedCompile fails imp and collects the importer's own E_UPSTREAM_FAIL. The binding keeps sourceID,
// so validateResolvedImports still sees two declarations that name one broken file.
func (l *loader) reportFailedCompile(imp *importDecl, sourceID location.SourceID) {
	l.imports.bind(importBinding{decl: imp, failed: true, sourceID: sourceID})
	l.collector.Collect(declarationDetails(diag.NewIssue(diag.Error, diag.E_UPSTREAM_FAIL,
		fmt.Sprintf("import %q failed to compile", imp.Path)), imp).Build())
}

// validateResolvedImports reports each declaration that resolves to a file an earlier one names, in source
// order.
func (l *loader) validateResolvedImports(imports []*importDecl) {
	seenSourceIDs := make(map[location.SourceID]importBinding)
	for _, imp := range imports {
		binding, found := l.imports.byDecl[imp]
		if !found || binding.sourceID.IsZero() {
			// A later declaration of a bound alias, or a failure before the file was known.
			continue
		}
		if existing, dup := seenSourceIDs[binding.sourceID]; dup {
			l.collector.Collect(duplicateImportIssue(existing.decl, binding.decl, binding.sourceID))
			continue
		}
		seenSourceIDs[binding.sourceID] = binding
	}
}

// bindIfKnown binds imp to the schema this load compiled for sourceID, or reports why that source fails imp.
// It returns false when sourceID is not yet known.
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

// failImportCycle fails imp, which closes a cycle through sourceID. A second declaration of that source draws
// a duplicate import, not a second cycle.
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

// loadImport collects imp's failure at its declaration, and returns an error for a cancellation alone.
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

	if _, exists := l.sourceContent[importSourceID]; !exists {
		if err := l.sourceRegistry.Register(importSourceID, content); err != nil {
			l.collector.Collect(diag.NewIssue(diag.Fatal, diag.E_INTERNAL,
				fmt.Sprintf("register import source: %v", err)).Build())
			l.markImportFailed(imp)
			return nil
		}
		l.sourceContent[importSourceID] = content
	}

	s, err := l.loadSource(ctx, importSourceID, content)
	if err != nil {
		return err
	}
	if s.IsZero() {
		l.failedCompiles[importSourceID] = struct{}{}
		l.reportFailedCompile(imp, importSourceID)
		return nil
	}

	l.imports.bind(importBinding{
		sourceID: importSourceID,
		schema:   s,
		decl:     imp,
	})

	return nil
}

// errNoHostPath reports a file-backed source the loader never recorded reading.
var errNoHostPath = errors.New("no host path recorded for the importing source")

// resolveImportToRelative resolves an import path to a path under the load's root, or to an absolute one when
// the load has none. importPath has passed [source.CheckImportPath].
func (l *loader) resolveImportToRelative(sourceID location.SourceID, importPath string) (string, error) {
	if strings.HasPrefix(importPath, "./") || strings.HasPrefix(importPath, "../") {
		// Under a synthetic root a relative import resolves against the source's key, as text.
		if key, ok := l.syntheticKey(sourceID); ok {
			return source.ImportKeyText(key, importPath), nil
		}
		if !sourceID.IsFilePath() {
			return "", errors.New("relative imports require a file-based source or a synthetic root")
		}
		// NFC and the separator rewrite can leave the identity's bytes naming no file.
		importer, ok := l.hostPaths[sourceID]
		if !ok {
			return "", fmt.Errorf("%w: %s", errNoHostPath, sourceID)
		}
		// The path resolves as text, so one that climbs above the root and comes back in by the root's name
		// still leaves it, and the sandbox refuses it.
		if l.moduleRoot != "" {
			place, err := filepath.Rel(l.moduleRoot, importer)
			if err != nil {
				return "", fmt.Errorf("compute relative path: %w", err)
			}
			return filepath.FromSlash(source.ImportKeyText(filepath.ToSlash(place), importPath)), nil
		}

		return source.ImportFileName(filepath.Join(filepath.Dir(importer), importPath)), nil
	}

	if !l.hasImportRoot() {
		return "", errors.New("module-style imports require a module root")
	}

	return importPath, nil
}

// syntheticKey returns the key a synthetic-root load registered id under, its identity past the root.
func (l *loader) syntheticKey(id location.SourceID) (string, bool) {
	if l.syntheticRoot == "" || id.IsFilePath() {
		return "", false
	}
	return strings.CutPrefix(id.String(), l.syntheticRoot+"/")
}

// findImport finds the source candidate names: a schema the load knows, content it holds, or a file under the
// root. The sandbox judges candidate first, so a path it refuses is refused whatever the load holds for it.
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
		// The identity follows the disk's spelling, whichever source then binds the import.
		if onDisk {
			if err := sandbox.spell.check(candidate, imp.Path); err != nil {
				return nil, location.SourceID{}, false, err
			}
		}
	} else if l.syntheticRoot == "" && filepath.IsAbs(candidate) {
		// With no root the import binds only from memory, and its identity still follows the disk. A stat the
		// filesystem refuses leaves the spelling unknown, so it fails the import.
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
		return nil, location.SourceID{}, false, &pathEscapeError{path: candidate}
	}

	id, host, idErr := l.inMemorySource(candidate)
	if idErr == nil {
		l.namedBy(id, candidate)
		if l.bindIfKnown(imp, id) {
			return nil, id, true, nil
		}
		if content, ok := l.sourceContent[id]; ok {
			return content, id, false, nil
		}
	}

	switch {
	case l.cfg.sourcesOnly:
		return nil, location.SourceID{}, false, errors.New("not among the pre-registered sources")
	case sandbox == nil:
		return nil, location.SourceID{}, false, errors.New(
			"not among the pre-registered sources, and no module root is in play")
	case sandbox.absent != nil:
		return nil, location.SourceID{}, false, fmt.Errorf("import file %q not found: the module root is not on disk", candidate)
	case !onDisk:
		return nil, location.SourceID{}, false, fmt.Errorf("import file %q not found", candidate)
	case idErr != nil:
		// The file is there and the load cannot name it.
		return nil, location.SourceID{}, false, &importReadError{err: idErr}
	}
	content, err = sandbox.readFile(candidate)
	if err != nil {
		return nil, location.SourceID{}, false, err
	}
	l.hostPaths[id] = host
	return content, id, false, nil
}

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
	if _, ok := errors.AsType[*rootOpenError](err); ok {
		if !l.rootReported {
			l.rootReported = true
			l.collector.Collect(readFailureIssue(fmt.Sprintf("cannot open the module root %q for import %q: %v", l.rootName, imp.Path, rootCause(err)), imp))
		}
		return
	}
	if _, ok := errors.AsType[*importReadError](err); ok {
		l.collector.Collect(readFailureIssue(fmt.Sprintf("cannot read import %q: %v", imp.Path, err), imp))
		return
	}
	l.collector.Collect(importResolveIssue(root, origin,
		fmt.Sprintf("cannot read import %q: %v", imp.Path, err), imp))
}

// resolvedSource is a path's identity and its spelling on disk.
type resolvedSource struct {
	id   location.SourceID
	host string
}

// resolveSource resolves p once per load, so every identity derived from p is one answer of the filesystem.
func (l *loader) resolveSource(p string) (location.SourceID, string, error) {
	if r, ok := l.resolved[p]; ok {
		return r.id, r.host, nil
	}
	id, host, err := location.ResolveSourcePath(p)
	if err != nil {
		return location.SourceID{}, "", err //nolint:wrapcheck // the refusal names p
	}
	l.resolved[p] = resolvedSource{id: id, host: host}
	return id, host, nil
}

func (l *loader) inMemorySourceID(key string) (location.SourceID, error) {
	id, _, err := l.inMemorySource(key)
	return id, err
}

// namedBy records candidate, an import's path on the host, as a path that names id.
func (l *loader) namedBy(id location.SourceID, candidate string) {
	if l.syntheticRoot != "" {
		return
	}
	if !filepath.IsAbs(candidate) {
		candidate = filepath.Join(l.moduleRoot, candidate)
	}
	r := l.read[id]
	if !slices.Contains(r.Paths, candidate) {
		r.Paths = append(r.Paths, candidate)
	}
	l.read[id] = r
}

// inMemorySource returns the identity of a source key or an import candidate, and the host path it was
// derived from. The host path is empty for a synthetic key.
func (l *loader) inMemorySource(key string) (location.SourceID, string, error) {
	if l.syntheticRoot != "" {
		normalized, err := source.NormalizeSyntheticKey(key)
		if err != nil {
			return location.SourceID{}, "", fmt.Errorf("under synthetic root %s: %w", l.syntheticRoot, err)
		}
		// path.Clean would collapse the root's "//".
		id, err := location.NewSourceID(l.syntheticRoot + "/" + normalized)
		if err != nil {
			return location.SourceID{}, "", fmt.Errorf("under synthetic root %s: %w", l.syntheticRoot, err)
		}
		return id, "", nil
	}

	switch {
	case key == "":
		return location.SourceID{}, "", location.ErrEmptyPath
	case hostpath.NamesDirectory(key), slices.Contains([]string{".", "..", string(filepath.Separator)}, filepath.Base(key)):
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

// normalizeSyntheticRoot returns the one form of cfg's synthetic root, or "" when the option was not passed.
// A root makes the load sources-only.
func normalizeSyntheticRoot(cfg *loadConfig) (string, error) {
	if !cfg.syntheticRootSet {
		return "", nil
	}
	root, err := syntheticRootForm(cfg.syntheticRoot)
	if err != nil {
		return "", fmt.Errorf("schema.LoadSourcesWithEntry: WithSyntheticRoot(%s): want a root of the form scheme://authority, such as embedded://app: %w",
			diag.QuoteValue(cfg.syntheticRoot), err)
	}
	cfg.sourcesOnly = true
	return root, nil
}

// stringScheme is the scheme of the identity [LoadString] mints.
const stringScheme = "string"

// syntheticRootForm returns the one form of root, with its scheme in lower case, its text in NFC and its path
// cleaned.
func syntheticRootForm(root string) (string, error) {
	scheme, rest, ok := strings.Cut(root, "://")
	if !ok || !isURIScheme(scheme) {
		return "", errors.New("the root names no scheme")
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
	// NFC comes first, since it can make a refused character.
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

// rootMarks are the unreserved marks and the sub-delims of RFC 3986.
const rootMarks = "-._~!$&'()*+,;="

// rootCharacterFault describes the first character a root cannot hold, or returns "". Unlike RFC 3986 it
// admits no percent escape, and admits a printable character past ASCII.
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

// isURIScheme reports whether s is a URI scheme as RFC 3986 section 3.1 spells one.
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
