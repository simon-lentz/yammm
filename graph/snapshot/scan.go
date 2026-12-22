package snapshot

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"iter"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/internal/hostpath"
)

// ScanEntry is one file's state during a [ScanDir] iteration. Name and Path are set for a file that
// fails too, and the zero value stands beside an error that stops the scan.
type ScanEntry struct {
	// Name is the file's base name, such as "CA.ys".
	Name string
	// Path is Name joined to the directory the scan read. It is absolute when dir is absolute or climbs out
	// of the working directory.
	Path string
	// Header is nil whenever Err is not.
	Header *Header
	// Err is nil when the header parsed. Otherwise it is a *[diagnostic.ResultError]: a Fatal E_SNAPSHOT_IO
	// for a file that does not open, or a refusal [ReadHeader] makes.
	Err error
	// FileSize is the file's size in bytes, set also when the header did not parse. It is zero when the file
	// did not open or its stat failed.
	FileSize int64
	// ModTime is the file's modification time, set as FileSize is.
	ModTime time.Time
}

// ScanDir iterates over the .ys files in dir, in name order, and yields one entry per file with the header
// [ReadHeader] reads. A file that fails is reported in [ScanEntry.Err], and the scan goes on. The second
// value is non-nil only when the scan stops: an *[fs.PathError] naming dir when the directory does not open,
// or ctx's error, which ends the scan and takes the place of the entry being read.
func ScanDir(ctx context.Context, dir string) iter.Seq2[ScanEntry, error] {
	if ctx == nil {
		panic("snapshot.ScanDir: nil context")
	}
	return func(yield func(ScanEntry, error) bool) {
		if err := ctx.Err(); err != nil {
			yield(ScanEntry{}, err)
			return
		}
		listed, err := hostpath.Text(dir)
		if err != nil {
			yield(ScanEntry{}, &fs.PathError{Op: "open", Path: dir, Err: err})
			return
		}
		dirents, err := os.ReadDir(listed)
		if err != nil {
			yield(ScanEntry{}, &fs.PathError{Op: "open", Path: dir, Err: notDirectory(listed, err)})
			return
		}
		for _, dirent := range dirents {
			name := dirent.Name()
			if !strings.HasSuffix(name, ".ys") {
				continue
			}
			path := filepath.Join(listed, name)
			if !listedRegular(dirent, path) {
				continue
			}
			// A skipped name makes no check, so a cancellation after the last yield ends nothing.
			if err := ctx.Err(); err != nil {
				yield(ScanEntry{}, err)
				return
			}
			entry, ok := scanFile(name, path)
			if err := ctx.Err(); err != nil {
				yield(ScanEntry{}, err)
				return
			}
			if ok && !yield(entry, nil) {
				return
			}
		}
	}
}

// listedRegular reports whether path is a regular file or a link to one, without an open, which would release
// a writer that waits on a FIFO. A link whose stat fails passes, so the open reports it.
func listedRegular(dirent os.DirEntry, path string) bool {
	if dirent.Type()&os.ModeSymlink == 0 {
		return dirent.Type().IsRegular()
	}
	info, err := os.Stat(path)
	return err != nil || info.Mode().IsRegular()
}

// scanFile reads one file, and returns false for one that is not regular. The size comes from the open
// handle, since the DirEntry's lstat answers for a symbolic link.
func scanFile(name, path string) (ScanEntry, bool) {
	f, err := hostpath.OpenRegular(
		func(flag int) (*os.File, error) { return os.OpenFile(path, flag, 0) },
		func() (fs.FileInfo, error) { return os.Stat(path) },
	)
	if errors.Is(err, hostpath.ErrNotRegularFile) {
		return ScanEntry{}, false
	}
	if err != nil {
		return ScanEntry{Name: name, Path: path, Err: failure(
			diagnostic.NewIssue(diagnostic.Fatal, E_SNAPSHOT_IO,
				fmt.Sprintf("open %q: %v", path, err)).
				WithDetail(diagnostic.DetailKeyFilePath, path).
				WithDetail(diagnostic.DetailKeyDetail, err.Error()).
				WithCause(err).
				Build(),
		)}, true
	}
	defer f.Close()

	entry := ScanEntry{Name: name, Path: path}
	if info, statErr := f.Stat(); statErr == nil {
		entry.FileSize = info.Size()
		entry.ModTime = info.ModTime()
	}
	entry.Header, entry.Err = readHeader(f)
	return entry, true
}

// notDirectory returns the cause of err, a read of listed as a directory. Windows answers a read of a file as
// a missing path, so a file there is classified as [hostpath.ErrNotDirectory].
func notDirectory(listed string, err error) error {
	cause := err
	if pe, ok := errors.AsType[*fs.PathError](err); ok {
		cause = pe.Err
	}
	if listed == "" || !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) {
		return cause
	}
	if !errors.Is(hostpath.Classify(listed+string(filepath.Separator), err), hostpath.ErrNotDirectory) {
		return cause
	}
	return hostpath.ErrNotDirectory
}
