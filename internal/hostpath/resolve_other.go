//go:build !darwin && !windows

package hostpath

import (
	"io/fs"
	"path/filepath"
)

// spellOnDisk returns the existing path p as filepath.EvalSymlinks spells it, which keeps the typed case, so
// each spelling of a file on a case-folding filesystem has its own answer. Its error names p and the cause
// alone.
func spellOnDisk(p string) (string, error) {
	resolved, err := filepath.EvalSymlinks(p)
	if err != nil {
		return "", &fs.PathError{Op: "evalsymlinks", Path: p, Err: pathCause(err)}
	}
	return resolved, nil
}
