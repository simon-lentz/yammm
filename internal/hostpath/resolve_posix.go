//go:build !windows

package hostpath

import (
	"fmt"
	"path/filepath"
	"strings"
)

func linkTarget(dir, target string) (string, error) {
	return walkedTarget(dir, target)
}

// walkedTarget resolves the target of a link in the directory dir as a Unix kernel does: each dot-dot element
// takes the parent of the directory reached on disk. The speller's refusal of the part up to the last one
// refuses the target.
func walkedTarget(dir, target string) (string, error) {
	start := dir
	if filepath.IsAbs(target) {
		start = filepath.VolumeName(target) + string(filepath.Separator)
	}
	components := strings.FieldsFunc(target, isSeparator)
	cut := 0
	for i, c := range components {
		if c == ".." {
			cut = i + 1
		}
	}
	if cut == 0 {
		return filepath.Join(append([]string{start}, components...)...), nil
	}
	head := start + string(filepath.Separator) + strings.Join(components[:cut], string(filepath.Separator))
	spelled, err := spellOnDisk(head)
	if err != nil {
		return "", fmt.Errorf("link target %q: %w", target, err)
	}
	return filepath.Join(append([]string{spelled}, components[cut:]...)...), nil
}

func lookupName(p string) string { return p }
