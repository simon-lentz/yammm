package cli

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"unicode/utf8"

	"github.com/simon-lentz/yammm/internal/hostpath"
	"github.com/simon-lentz/yammm/location"
)

// CheckOperand refuses an empty path operand as a usage error carrying location.ErrEmptyPath. what names the
// operand in the message.
func CheckOperand(what, path string) error {
	if path == "" {
		return Usagef("resolve %s %q: %w", what, path, location.ErrEmptyPath)
	}
	return nil
}

// CheckSourceOperand is [CheckOperand] for a path that names a source: a schema or data file or a module
// root. It also refuses a path that is not valid UTF-8 once its ".." elements are taken on the text, as a
// usage error carrying location.ErrInvalidUTF8Path.
func CheckSourceOperand(what, path string) error {
	if err := CheckOperand(what, path); err != nil {
		return err
	}
	if !utf8.ValidString(filepath.Clean(path)) {
		return Usagef("resolve %s %q: %w", what, path, location.ErrInvalidUTF8Path)
	}
	return nil
}

// HostPath returns the path the CLI reads and writes for a path the operator named. A ".." is evaluated on
// the text, as the schema loader evaluates it, and each symbolic link is left to the kernel.
func HostPath(p string) (string, error) {
	return hostpath.Text(p)
}

// ReadFile reads the file [HostPath] gives for path. An error names path as the operator spelled it.
func ReadFile(path string) ([]byte, error) {
	f, err := Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	// Sized from the file, so a read allocates it once. A stream, or a size too large for one buffer, reads
	// as it grows.
	size := 0
	if info, err := f.Stat(); err == nil && info.Mode().IsRegular() && info.Size() > 0 && info.Size() < int64(math.MaxInt-bytes.MinRead) {
		size = int(info.Size())
	}
	buf := bytes.NewBuffer(make([]byte, 0, size+bytes.MinRead))
	_, err = buf.ReadFrom(SpelledReader(f, path))
	return buf.Bytes(), err
}

// Open opens the file [HostPath] gives for path for reading, as [hostpath.OpenFile] opens it. An error names
// path as the operator spelled it.
func Open(path string) (*os.File, error) {
	host, err := HostPath(path)
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: operandName(path), Err: err}
	}
	f, err := hostpath.OpenFile(host, os.O_RDONLY)
	return f, NameOperand(err, path)
}

// SpelledReader returns a reader of f, which [Open] opened for path, whose errors name path as the operator
// spelled it.
func SpelledReader(f *os.File, path string) io.Reader {
	return spelledReader{f: f, path: path}
}

type spelledReader struct {
	f    *os.File
	path string
}

func (r spelledReader) Read(p []byte) (int, error) {
	n, err := r.f.Read(p)
	return n, NameOperand(err, r.path)
}

// NameOperand makes an [fs.PathError] name path as typed, or quoted when it is not valid UTF-8. Any other
// error is returned as it is.
func NameOperand(err error, path string) error {
	if pe, ok := errors.AsType[*fs.PathError](err); ok {
		return &fs.PathError{Op: pe.Op, Path: operandName(path), Err: pe.Err}
	}
	return err
}

// operandName is how an error names path: as typed, or quoted when it is not valid UTF-8, since a JSON wire
// writes an invalid byte as U+FFFD.
func operandName(path string) string {
	if utf8.ValidString(path) {
		return path
	}
	return strconv.Quote(path)
}
