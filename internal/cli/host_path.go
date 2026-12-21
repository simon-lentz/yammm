package cli

import (
	"bytes"
	"context"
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

// ReadFile reads the file [HostPath] gives for path, as [ReadOperand] reads it.
func ReadFile(ctx context.Context, path string) ([]byte, error) {
	return ReadOperand(ctx, path, readAll)
}

// ReadOperand opens the file [HostPath] gives for path and returns what read makes of it. read gets the
// file's size when it is a regular file, else 0. When ctx ends first, the error is a
// *[diagnostic.ResultError] holding one E_CONTEXT_CANCELLED issue. An error names path as the operator
// spelled it.
func ReadOperand[T any](ctx context.Context, path string, read func(r io.Reader, size int64) (T, error)) (T, error) {
	type result struct {
		v   T
		err error
	}
	res, stop := untilDone(ctx, func() result {
		f, err := open(path)
		if err != nil {
			return result{err: err}
		}
		defer f.Close()
		v, err := read(spelledReader{f: f, path: path}, regularSize(f))
		return result{v, err}
	})
	if stop != nil {
		return res.v, stopped("read", operandName(path), stop)
	}
	return res.v, res.err
}

// readAll reads r whole into one buffer of size, which grows for a stream or a size too large for one buffer.
func readAll(r io.Reader, size int64) ([]byte, error) {
	if size >= int64(math.MaxInt-bytes.MinRead) {
		size = 0
	}
	buf := bytes.NewBuffer(make([]byte, 0, int(size)+bytes.MinRead))
	_, err := buf.ReadFrom(r)
	return buf.Bytes(), err
}

// regularSize returns a regular file's size, or 0 for any other file: a pipe's Size counts its unread bytes.
func regularSize(f *os.File) int64 {
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return 0
	}
	return info.Size()
}

// open opens the file [HostPath] gives for path for reading, as [hostpath.OpenFile] opens it. An error names
// path as the operator spelled it.
func open(path string) (*os.File, error) {
	host, err := HostPath(path)
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: operandName(path), Err: err}
	}
	f, err := hostpath.OpenFile(host, os.O_RDONLY)
	return f, NameOperand(err, path)
}

// spelledReader reads f, which [open] opened for path, and its errors name path as the operator spelled it.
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
