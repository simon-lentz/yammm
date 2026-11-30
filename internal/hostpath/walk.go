package hostpath

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
)

// LinkWalk follows the chain of symbolic links at a path a write lands on, one
// link at a time, as the kernel follows it. On darwin and Linux it holds the
// directory of the element it reached by a descriptor ([stageDir]), so a chain
// whose targets joined as text pass the host's path limit still reaches the
// kernel's file; elsewhere each lookup spells the whole path. A walk ends in
// [LinkWalk.Close] or [LinkWalk.Stage].
type LinkWalk struct {
	dir     stageDir
	dirErr  error // why dir could not be held: each lookup then spells name
	held    bool  // whether dir holds an open directory the walk owns
	base    string
	name    string
	names   []string
	hops    int
	invalid bool // closed, or handed to a staging file
}

// WalkLinks starts a walk at path, a path [Text] returned. It asks the kernel
// first: a path the kernel refuses as a chain of links, longer than the host's
// bound or a cycle, or with ENAMETOOLONG, is refused here, so a write reaches no
// name the kernel would not; a cycle above a directory the walk enters is
// refused there ([LinkWalk.Follow]). The hand walk's own bound, maxLinkHops, is
// for links rewritten while it runs.
func WalkLinks(path string) (*LinkWalk, error) {
	_, err := os.Stat(path)
	if kernelLoop(err) {
		return nil, &fs.PathError{Op: "stat", Path: path, Err: syscall.ELOOP}
	}
	// A walk looks its elements up from a directory it holds, where a name
	// the kernel refuses by its spelling's length would still be found; the
	// refusal keeps a write of path to what [OpenFile] reads at path.
	if errors.Is(err, syscall.ENAMETOOLONG) {
		return nil, &fs.PathError{Op: "stat", Path: path, Err: syscall.ENAMETOOLONG}
	}
	w := &LinkWalk{name: path, names: []string{path}}
	if err := w.enter(Parent(path), filepath.Base(path), func() (stageDir, error) { return openStageDir(Parent(path)) }); err != nil {
		return nil, err
	}
	return w, nil
}

// cantResolveFilename is Windows' ERROR_CANT_RESOLVE_FILENAME, its answer to a
// chain of more reparse points than it follows.
const cantResolveFilename = syscall.Errno(1921)

// kernelLoop reports whether a stat failed because the kernel refused a chain
// of links: ELOOP, or Windows' own refusal.
func kernelLoop(err error) bool {
	return errors.Is(err, syscall.ELOOP) || runtime.GOOS == "windows" && errors.Is(err, cantResolveFilename)
}

// enter makes base in the directory open returns the element the walk has
// reached, releasing the directory held before. A path in directory form is
// looked up by its whole spelling: its element's base name would name a link
// the kernel follows there. A directory the kernel refuses as a chain of links
// refuses the element with ELOOP, as does, on Windows, a missing one with such
// a refusal on the way to it ([loopUnder]): Windows answers a lookup under a
// cycle as missing, so only this open sees the cycle there.
func (w *LinkWalk) enter(dirName, base string, open func() (stageDir, error)) error {
	w.release()
	w.base = base
	w.dir, w.dirErr = stageDir{name: dirName}, nil
	if NamesDirectory(w.name) {
		w.dirErr = errSpelled
		return nil
	}
	d, err := open()
	if kernelLoop(err) || runtime.GOOS == "windows" && errors.Is(err, fs.ErrNotExist) && loopUnder(hostLookups{}, dirName) {
		return &fs.PathError{Op: "stat", Path: w.name, Err: syscall.ELOOP}
	}
	if err == nil {
		w.dir, w.held = d, true
	} else {
		w.dirErr = err
	}
	return nil
}

// errSpelled marks an element the walk looks up by its whole spelling.
var errSpelled = errors.New("looked up by its spelling")

// release closes the directory the walk holds.
func (w *LinkWalk) release() {
	if w.held {
		w.dir.close()
		w.held = false
	}
}

// Name is the path of the element the walk has reached: the path it began
// at, or the last link's target read from that link's directory uncleaned
// ([Hop]).
func (w *LinkWalk) Name() string { return w.name }

// Names is the path the walk began at, then each link target it followed.
func (w *LinkWalk) Names() []string { return w.names }

// Descriptor reports whether the element the walk reached is a descriptor
// path, as [Descriptor] judges one, with the number of this process's
// descriptor it names, as [DescriptorNumber] gives it. In a directory the walk
// holds, the element is judged by the name of that directory itself, so a chain
// whose text passes the host's path limit is judged where the kernel reaches.
func (w *LinkWalk) Descriptor() (n int, own, ok bool) {
	p := w.name
	if w.held {
		if dir, named := w.dir.ownName(); named {
			p = dir + string(filepath.Separator) + w.base
		}
	}
	if !Descriptor(p) {
		return 0, false, false
	}
	n, own = DescriptorNumber(p)
	return n, own, true
}

// unreached returns, for an element whose directory the walk could not open,
// an error naming the element with that open's cause. Its text may pass the
// host's path limit, so a lookup by text would answer for the length instead
// of for the directory.
func (w *LinkWalk) unreached(op string) error {
	if w.held || w.dirErr == nil || errors.Is(w.dirErr, errSpelled) {
		return nil
	}
	return &fs.PathError{Op: op, Path: w.name, Err: pathCause(w.dirErr)}
}

// Lstat returns the info of the element the walk has reached, its own link
// not followed. An error is an [fs.PathError] naming [LinkWalk.Name].
func (w *LinkWalk) Lstat() (fs.FileInfo, error) {
	if err := w.unreached("lstat"); err != nil {
		return nil, err
	}
	if !w.held {
		return os.Lstat(w.name) //nolint:wrapcheck // the path error names the element
	}
	info, err := w.dir.lstat(w.base)
	if err != nil {
		return nil, &fs.PathError{Op: "lstat", Path: w.name, Err: pathCause(err)}
	}
	return info, nil
}

// Follow moves the walk to the target of the link it has reached, read from
// the link's own directory as [Hop] reads it, and refuses with ELOOP the
// link past maxLinkHops and a target whose directory the kernel refuses as a
// chain of links. An error is an [fs.PathError] naming the link, or the target
// for a refused directory.
func (w *LinkWalk) Follow() error {
	if w.hops == maxLinkHops {
		return &fs.PathError{Op: "readlink", Path: w.name, Err: syscall.ELOOP}
	}
	if err := w.unreached("readlink"); err != nil {
		return err
	}
	if !w.held {
		next, err := Hop(w.name)
		if err != nil {
			return err
		}
		return w.step(next, Parent(next), filepath.Base(next), func() (stageDir, error) { return openStageDir(Parent(next)) })
	}
	dest, err := w.dir.readlink(w.base)
	if err != nil {
		return &fs.PathError{Op: "readlink", Path: w.name, Err: pathCause(err)}
	}
	if dest, err = nonEmptyTarget(w.name, dest); err != nil {
		return err
	}
	next := followLink(w.name, dest)
	// An absolute target's directory part is opened from the root: openat
	// ignores the held directory for it, and stage_path.go opens next's.
	from := w.dir
	w.held = false // the next directory is opened through it before it is closed
	err = w.step(next, Parent(next), filepath.Base(dest), func() (stageDir, error) { return from.openDir(Parent(dest), Parent(next)) })
	from.close()
	return err
}

// step records next as the element reached and enters its directory.
func (w *LinkWalk) step(next, dirName, base string, open func() (stageDir, error)) error {
	w.hops++
	w.name = next
	w.names = append(w.names, next)
	return w.enter(dirName, base, open)
}

// OpenFile opens the element the walk has reached with flag, following a link
// there as the kernel does. An error is an [fs.PathError] naming it.
func (w *LinkWalk) OpenFile(flag int) (*os.File, error) {
	if err := w.unreached("open"); err != nil {
		return nil, err
	}
	if !w.held {
		return os.OpenFile(w.name, flag, 0) //nolint:wrapcheck // the path error names the element
	}
	f, err := w.dir.open(w.base, flag, w.name)
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: w.name, Err: pathCause(err)}
	}
	return f, nil
}

// Stage creates a staging file beside the element the walk has reached, as
// [Stage] does for a target, in the directory the walk holds, and hands that
// directory to the staging file: the walk is closed. A directory the walk could
// not hold is refused with the error its open gave; a name in directory form,
// never held, is refused by [Stage].
func (w *LinkWalk) Stage(perm fs.FileMode, name func(token string) string) (*Staging, error) {
	if w.invalid {
		panic("hostpath: LinkWalk.Stage after Close")
	}
	w.invalid = true
	if !w.held {
		if w.dirErr != nil && !errors.Is(w.dirErr, errSpelled) {
			return nil, w.dirErr
		}
		return Stage(w.name, perm, name)
	}
	w.held = false
	return stageIn(w.dir, w.name, w.base, perm, name)
}

// Close releases the directory the walk holds. It does nothing after
// [LinkWalk.Stage] or a first Close.
func (w *LinkWalk) Close() {
	w.invalid = true
	w.release()
}
