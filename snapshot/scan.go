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

	"github.com/simon-lentz/yammm/diag"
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
	// Err is nil when the header parsed. Otherwise it is a *[diag.ResultError]: a Fatal E_SNAPSHOT_IO for a
	// file that does not open, or a refusal [ReadHeader] makes.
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
// or ctx's error. It panics if ctx is nil.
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
			if err := ctx.Err(); err != nil {
				yield(ScanEntry{}, err)
				return
			}
			name := dirent.Name()
			if !strings.HasSuffix(name, ".ys") {
				continue
			}
			path := filepath.Join(listed, name)
			if !isRegular(dirent, path) {
				continue
			}
			if strings.HasSuffix(name, TmpSuffix) {
				continue
			}
			entry := scanFile(ctx, name, path)
			if !yield(entry, nil) {
				return
			}
		}
	}
}

// isRegular reports whether path is a regular file or a link to one, since os.Open on a FIFO blocks until a
// writer appears. A link whose stat fails passes, so the open reports it.
func isRegular(dirent os.DirEntry, path string) bool {
	mode := dirent.Type()
	if mode.IsRegular() {
		return true
	}
	if mode&os.ModeSymlink == 0 {
		return false
	}
	info, err := os.Stat(path)
	if err != nil {
		return true
	}
	return info.Mode().IsRegular()
}

// scanFile reads the size from the open handle, which answers for the file that was opened. The DirEntry's
// lstat answers for a symbolic link.
func scanFile(ctx context.Context, name, path string) ScanEntry {
	f, err := os.Open(path)
	if err != nil {
		return ScanEntry{Name: name, Path: path, Err: failure(
			diag.NewIssue(diag.Fatal, diag.E_SNAPSHOT_IO,
				fmt.Sprintf("open %q: %v", path, err)).
				WithDetail(diag.DetailKeyFilePath, path).
				WithDetail(diag.DetailKeyDetail, err.Error()).
				Build(),
		)}
	}
	defer f.Close()

	var size int64
	var modTime time.Time
	if info, statErr := f.Stat(); statErr == nil {
		size = info.Size()
		modTime = info.ModTime()
	}

	header, err := ReadHeader(ctx, f)
	return ScanEntry{Name: name, Path: path, Header: header, Err: err, FileSize: size, ModTime: modTime}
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
