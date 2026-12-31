package doclint

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
)

// exportData finds the export data of the packages that the module at root can import.
type exportData struct {
	root string
	// files maps an import path to its file in the build cache, or to "" when it has none.
	files map[string]string
}

// open returns the export data of importPath. The go command builds what the cache does not hold.
func (d exportData) open(importPath string) (io.ReadCloser, error) {
	if _, listed := d.files[importPath]; !listed {
		d.files[importPath] = ""
		if err := d.list("./...", importPath); err != nil {
			return nil, err
		}
	}
	if d.files[importPath] == "" {
		return nil, errors.New("go list finds no package that builds")
	}
	return os.Open(d.files[importPath]) //nolint:wrapcheck // the type checker's error names the import
}

// list adds the packages that patterns name, and their dependencies. One that does not build hides no other.
func (d exportData) list(patterns ...string) error {
	args := append([]string{"list", "-e", "-export", "-deps", "-f", "{{with .Export}}{{$.ImportPath}}={{.}}{{end}}"}, patterns...)
	cmd := exec.CommandContext(context.Background(), "go", args...)
	cmd.Dir = d.root
	out, err := cmd.Output()
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		return fmt.Errorf("go list: %w: %s", err, exit.Stderr)
	}
	if err != nil {
		return fmt.Errorf("go list: %w", err)
	}
	for line := range strings.Lines(string(out)) {
		if importPath, file, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
			d.files[importPath] = file
		}
	}
	return nil
}
