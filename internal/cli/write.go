package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"syscall"

	"github.com/simon-lentz/yammm/graph/snapshot"
	"github.com/simon-lentz/yammm/internal/hostpath"
)

// NewFileMode is the mode [WriteFile] gives a file that does not exist yet. It is owner-only, because a
// snapshot carries every value the graph held.
const NewFileMode fs.FileMode = 0o600

// stagingName names a staging file. Its length does not depend on the target's name, which can be near the
// limit, and [snapshot.ScanDir] skips its suffix, so a file a crash leaves is never scanned.
func stagingName(token string) string { return ".yammm-" + token + snapshot.TmpSuffix }

// writeTarget is where a write to an operator-named path lands, and how.
type writeTarget struct {
	path    string      // the file a replacement lands on, symlinks followed
	mode    fs.FileMode // the mode a replacement carries
	through bool        // written through the named path, not replaced
	fd      int         // the descriptor the write goes through, when ownFD
	ownFD   bool
	names   []string           // the named path, then each link destination the write follows
	walk    *hostpath.LinkWalk // for a replacement, the walk that reached path, holding its directory
}

func (t writeTarget) close() {
	if t.walk != nil {
		t.walk.Close()
	}
}

// resolveWriteTarget decides how a [WriteFile] of path lands: an absent or regular file is replaced, and a
// descriptor path, a FIFO or a device is written through. The caller closes the target.
func resolveWriteTarget(path string) (writeTarget, error) {
	host, err := HostPath(path)
	if err != nil {
		return writeTarget{}, err
	}
	if err := hostpath.RefusedWrite(host); err != nil {
		return writeTarget{}, err
	}
	w, err := hostpath.WalkLinks(host)
	if err != nil {
		return writeTarget{}, bare(err)
	}
	t, err := resolveWalk(w)
	if err != nil || t.walk == nil {
		w.Close()
	}
	return t, err
}

// resolveWalk is [resolveWriteTarget] over the walk w. A replacement keeps w.
func resolveWalk(w *hostpath.LinkWalk) (writeTarget, error) {
	path := w.Name()
	for {
		resolved := w.Name()
		if n, own, ok := w.Descriptor(); ok {
			return writeTarget{path: path, through: true, fd: n, ownFD: own, names: w.Names()}, nil
		}
		info, err := w.Lstat()
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return writeTarget{path: resolved, mode: NewFileMode, names: w.Names(), walk: w}, nil
		case err != nil:
			return writeTarget{}, bare(err)
		case info.Mode()&fs.ModeSymlink != 0:
			if err := w.Follow(); err != nil {
				return writeTarget{}, bare(err)
			}
			if err := hostpath.RefusedWrite(w.Name()); err != nil {
				return writeTarget{}, err
			}
		case info.IsDir():
			return writeTarget{}, syscall.EISDIR
		case !info.Mode().IsRegular():
			// Opening a FIFO to test permission would block until a reader attaches.
			return writeTarget{path: path, through: true, names: w.Names()}, nil
		default:
			// A rename needs no write permission on the file, so a read-only file would become replaceable.
			f, err := w.OpenFile(os.O_WRONLY)
			if err != nil {
				return writeTarget{}, bare(err)
			}
			f.Close() //nolint:gosec // opened only to test permission
			return writeTarget{path: resolved, mode: info.Mode().Perm(), names: w.Names(), walk: w}, nil
		}
	}
}

// WriteFile writes data to the file [HostPath] gives for path, its symlinks followed, and never leaves a file
// it replaces half-written. A regular or absent file is replaced by a rename, and a FIFO, a device,
// /dev/stdin, /dev/stdout, /dev/stderr or /dev/fd/N is written through, a write ctx's end stops as
// [ReadOperand] stops a read. Anything else is refused, and so is a path that ends in a separator or a dot
// element. Every error names path once, as [ReadFile] names it.
func WriteFile(ctx context.Context, path string, data []byte) error {
	t, err := resolveWriteTarget(path)
	if err == nil {
		if t.through {
			var stop error
			if err, stop = untilDone(ctx, func() error { return writeThrough(t, data) }); stop != nil {
				return stopped("write", operandName(path), stop)
			}
		} else {
			err = replace(t, data)
		}
	}
	if err != nil {
		return &fs.PathError{Op: "write", Path: operandName(path), Err: err}
	}
	return nil
}

// CheckOutput refuses, under --json, an output path whose write reaches this process's standard error, which
// carries the diagnostics document: descriptor 2 by any name, and, unless descriptor 2 holds a character device
// such as a terminal, its file by any name or descriptor other than descriptor 1. A path that does not resolve,
// or that [WriteFile] refuses, is left to the write. Off Unix only the name is judged.
func CheckOutput(path string, format OutputFormat) error {
	if format != FormatJSON {
		return nil
	}
	if reachesStandardError(path) {
		return Usagef("invalid --output %q: under --json standard error carries the diagnostics document; write the payload to another file", path)
	}
	return nil
}

// reachesStandardError reports whether a [WriteFile] of path reaches standard error, as [CheckOutput] judges it.
func reachesStandardError(path string) bool {
	t, err := resolveWriteTarget(path)
	if err != nil {
		return false
	}
	defer t.close()
	if t.ownFD && t.fd == 2 {
		return true
	}
	// A write through a duplicate of descriptor 1 shares its offset, so it lands where standard output does.
	if t.ownFD && t.fd == 1 {
		return false
	}
	stderr, ok := descriptorInfo(2)
	if !ok || stderr.Mode()&fs.ModeCharDevice != 0 {
		return false
	}
	var target fs.FileInfo
	switch {
	case t.ownFD:
		target, ok = descriptorInfo(t.fd)
	case t.through:
		target, ok = streamInfo(t.path)
	default:
		target, err = os.Stat(t.path)
		ok = err == nil
	}
	return ok && os.SameFile(target, stderr)
}

// WrittenNames returns the names another process reaches the file a [WriteFile] of path writes by: the path
// [HostPath] gives, then each symlink destination it follows. A write through one of this process's
// descriptors is reached by the held file's name alone, none when no name reaches it
// ([hostpath.DescriptorName]). A path WriteFile refuses is refused with the write's cause.
func WrittenNames(path string) ([]string, error) {
	t, err := resolveWriteTarget(path)
	if err != nil {
		return nil, err
	}
	t.close()
	if !t.ownFD {
		return t.names, nil
	}
	if name, ok := hostpath.DescriptorName(t.fd); ok {
		return []string{name}, nil
	}
	return nil, nil
}

// replace stages data beside t.path and renames it over t.path. A staging failure is a refusal: a write in
// place would turn a full disk into a truncated file.
func replace(t writeTarget, data []byte) (retErr error) {
	stage, err := t.walk.Stage(t.mode, stagingName)
	if err != nil {
		return fmt.Errorf("stage replacement: %w", bare(err))
	}
	defer func() {
		if retErr != nil {
			stage.Discard()
		}
	}()
	if err := writeSyncChmodClose(stage.File, data, t.mode); err != nil {
		return err
	}
	if err := stage.Commit(); err != nil {
		return fmt.Errorf("rename into place: %w", bare(err))
	}
	return nil
}

// writeThrough continues the stream t names. This process's descriptor is written through a duplicate, which
// shares its offset: Linux reopens /dev/stdout at offset 0, over what the file holds.
func writeThrough(t writeTarget, data []byte) (retErr error) {
	var f *os.File
	var err error
	if t.ownFD {
		f, err = dupDescriptor(t.fd)
	} else {
		f, err = os.OpenFile(t.path, os.O_WRONLY|os.O_APPEND, 0)
	}
	if err != nil {
		return bare(err)
	}
	defer func() {
		if err := f.Close(); err != nil && retErr == nil {
			retErr = bare(err)
		}
	}()
	if _, err := f.Write(data); err != nil {
		return bare(err)
	}
	return nil
}

// bare strips the path err names, so a cause met on a staging file or a resolved link is reported against the
// operator's path.
func bare(err error) error {
	if pe, ok := errors.AsType[*fs.PathError](err); ok {
		return pe.Err
	}
	if le, ok := errors.AsType[*os.LinkError](err); ok {
		return le.Err
	}
	return err
}

// writeSyncChmodClose writes, flushes, chmods and closes f, and keeps the close error. f was created at mode
// under the umask, and the chmod sets the bits the umask cleared before the rename.
func writeSyncChmodClose(f *os.File, data []byte, mode fs.FileMode) (retErr error) {
	defer func() {
		if err := f.Close(); err != nil && retErr == nil {
			retErr = fmt.Errorf("close: %w", bare(err))
		}
	}()
	if _, err := f.Write(data); err != nil {
		return fmt.Errorf("write: %w", bare(err))
	}
	if err := f.Sync(); err != nil {
		return fmt.Errorf("sync: %w", bare(err))
	}
	if err := f.Chmod(mode); err != nil {
		return fmt.Errorf("chmod: %w", bare(err))
	}
	return nil
}
