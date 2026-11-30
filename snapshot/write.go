package snapshot

import (
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/simon-lentz/yammm/internal/hostpath"
)

// TmpSuffix ends the name of every staging file [WriteFile] creates, and
// [ScanDir] skips a file whose name ends in it. A crashed write can leave such
// a file beside its target. A sweep that removes that residue keys on this
// constant, not on the literal ".tmp".
const TmpSuffix = ".tmp"

// WriteFile writes data to path atomically: it stages the bytes beside the file
// it replaces, fsyncs and closes the staging file, then renames it into place.
// A ".." in path is evaluated on its text first, as the schema loader evaluates
// it, and a symbolic link at it is then followed, so the link survives and the
// file it names is written. A path that ends in a separator or a "." element
// names a directory: when its last element is a file, sits under one, or does
// not exist in an existing directory, WriteFile refuses it before staging with
// an error matching syscall.ENOTDIR. On an error, WriteFile
// removes its own staging file and returns the error wrapped with the failing
// step. The package
// documentation states the staging name, the file mode, the durability limits
// and what a crash leaves behind.
func WriteFile(path string, data []byte) error {
	text, err := hostpath.Text(path)
	if err != nil {
		return fmt.Errorf("resolve target: %w", err)
	}
	if err := hostpath.RefusedWrite(text); err != nil {
		return fmt.Errorf("resolve target: %w", &fs.PathError{Op: "stat", Path: path, Err: err})
	}
	walk, err := followFinalLinks(text)
	if err != nil {
		return fmt.Errorf("resolve target: %w", err)
	}
	stage, err := createStaging(walk)
	if err != nil {
		return fmt.Errorf("create temp: %w", err)
	}
	f := stage.File
	if _, err := f.Write(data); err != nil {
		stage.Discard()
		return fmt.Errorf("write temp: %w", err)
	}
	if err := f.Sync(); err != nil {
		stage.Discard()
		return fmt.Errorf("sync temp: %w", err)
	}
	if err := f.Close(); err != nil {
		stage.Discard()
		return fmt.Errorf("close temp: %w", err)
	}
	if err := stage.Commit(); err != nil {
		stage.Discard()
		return fmt.Errorf("rename temp to final: %w", err)
	}
	return nil
}

// followFinalLinks walks the chain of symbolic links at path as the kernel
// follows it ([hostpath.WalkLinks]), each target read uncleaned from its link's
// own directory, which the walk holds, so the staging file and the rename name
// one directory. A target in directory form is judged as the path itself is
// ([hostpath.RefusedWrite]). An element that is not a link, or cannot be
// examined, ends the walk, and staging reports why.
func followFinalLinks(path string) (*hostpath.LinkWalk, error) {
	walk, err := hostpath.WalkLinks(path)
	if err != nil {
		return nil, err //nolint:wrapcheck // WriteFile wraps the error with the failing step
	}
	for {
		info, err := walk.Lstat()
		if err != nil || info.Mode()&fs.ModeSymlink == 0 {
			return walk, nil //nolint:nilerr // staging reports a path that cannot be examined
		}
		if err := walk.Follow(); err != nil {
			walk.Close()
			return nil, err //nolint:wrapcheck // WriteFile wraps the error with the failing step
		}
		if err := hostpath.RefusedWrite(walk.Name()); err != nil {
			walk.Close()
			return nil, &fs.PathError{Op: "stat", Path: walk.Name(), Err: err}
		}
	}
}

// createStaging creates a staging file for the element walk reached that no
// other call shares, in the directory the walk holds: the target's stem, a
// token, then its extension and [TmpSuffix].
func createStaging(walk *hostpath.LinkWalk) (*hostpath.Staging, error) {
	base := filepath.Base(walk.Name())
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	return walk.Stage(0o666, func(token string) string { return stem + "." + token + ext + TmpSuffix }) //nolint:wrapcheck // WriteFile wraps the error with the failing step
}
