package hostpath

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// chainLookups is one existing directory, dir, holding a chain of n dangling links l0, l1 and so on to end, a
// regular file when file is set. A stat of a link answers ENOENT, as a kernel's does within its own link
// bound.
type chainLookups struct {
	dir  string
	n    int
	file bool
}

func (c chainLookups) link(p string) (int, bool) {
	var i int
	if _, err := fmt.Sscanf(filepath.Base(p), "l%d", &i); err != nil || filepath.Dir(p) != c.dir || i >= c.n {
		return 0, false
	}
	return i, true
}

func (c chainLookups) Stat(p string) (fs.FileInfo, error) {
	switch p = filepath.Clean(p); {
	case p == c.dir:
		return os.Stat(os.TempDir())
	case c.file && p == filepath.Join(c.dir, "end"):
		return os.Stat(os.Args[0])
	}
	return nil, &fs.PathError{Op: "stat", Path: p, Err: fs.ErrNotExist}
}

func (c chainLookups) Lstat(p string) (fs.FileInfo, error) {
	if _, ok := c.link(filepath.Clean(p)); ok {
		return symlinkInfo{}, nil
	}
	return c.Stat(p)
}

func (c chainLookups) Readlink(p string) (string, error) {
	i, ok := c.link(filepath.Clean(p))
	switch {
	case !ok:
		return "", &fs.PathError{Op: "readlink", Path: p, Err: fs.ErrInvalid}
	case i == c.n-1:
		return "end", nil
	}
	return fmt.Sprintf("l%d", i+1), nil
}

type symlinkInfo struct{ fs.FileInfo }

func (symlinkInfo) Mode() fs.FileMode { return fs.ModeSymlink }

// cycleLookups answers as Windows was measured to answer a cycle of links at root/d1: a stat of d1 is
// refused, and one under it is missing. root/mid links to d1/y, and root/l1 to l2, a link to d1/y.
type cycleLookups struct{ root string }

func (c cycleLookups) Stat(p string) (fs.FileInfo, error) {
	switch p = filepath.Clean(p); {
	case p == c.root:
		return os.Stat(os.TempDir())
	case p == filepath.Join(c.root, "d1"):
		return nil, &fs.PathError{Op: "stat", Path: p, Err: syscall.ELOOP}
	}
	return nil, &fs.PathError{Op: "stat", Path: p, Err: fs.ErrNotExist}
}

func (c cycleLookups) Lstat(p string) (fs.FileInfo, error) {
	if _, ok := c.target(p); ok && !NamesDirectory(p) {
		return symlinkInfo{}, nil
	}
	return c.Stat(p)
}

func (c cycleLookups) Readlink(p string) (string, error) {
	if dest, ok := c.target(p); ok {
		return dest, nil
	}
	return "", &fs.PathError{Op: "readlink", Path: p, Err: fs.ErrInvalid}
}

func (c cycleLookups) target(p string) (string, bool) {
	switch filepath.Clean(p) {
	case filepath.Join(c.root, "mid"), filepath.Join(c.root, "l2"):
		return filepath.Join("d1", "y"), true
	case filepath.Join(c.root, "l1"):
		return "l2" + string(filepath.Separator), true
	}
	return "", false
}

func TestClassifyIn_FollowsTheLinkBoundAndKeepsTheErrorPastIt(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "c")
	missing := &fs.PathError{Op: "open", Path: filepath.Join(dir, "l0"), Err: fs.ErrNotExist}
	under := filepath.Join(dir, "l0", "x")
	require.ErrorIs(t, ClassifyIn(chainLookups{dir: dir, n: maxLinkHops, file: true}, under, missing), ErrNotDirectory)
	assert.Same(t, missing, ClassifyIn(chainLookups{dir: dir, n: maxLinkHops + 1, file: true}, under, missing))
}

// Only Windows calls loopUnder; cycleLookups gives every host the answers Windows gives for a cycle.
func TestLoopUnder_FindsAChainOfLinksOnTheWayToAMissingPath(t *testing.T) {
	t.Parallel()
	root := filepath.Join(t.TempDir(), "r")
	chain := filepath.Join(t.TempDir(), "c")
	for _, row := range []struct {
		l    Lookups
		p    string
		want bool
	}{
		{cycleLookups{root: root}, filepath.Join(root, "d1", "x.ys"), true},
		{cycleLookups{root: root}, filepath.Join(root, "d1", "sub", "x.ys"), true},
		{cycleLookups{root: root}, filepath.Join(root, "mid"), true},
		{cycleLookups{root: root}, filepath.Join(root, "mid", "sub", "x.ys"), true},
		{cycleLookups{root: root}, filepath.Join(root, "l1", "x.ys"), true},
		{cycleLookups{root: root}, filepath.Join(root, "x.ys"), false},
		{cycleLookups{root: root}, filepath.Join(root, "missing", "sub", "x.ys"), false},
		// No element up to the root exists.
		{cycleLookups{root: root}, filepath.Join(filepath.VolumeName(root)+string(filepath.Separator), "elsewhere", "x.ys"), false},
		{chainLookups{dir: chain, n: maxLinkHops + 1}, filepath.Join(chain, "l0"), false},
	} {
		assert.Equal(t, row.want, loopUnder(row.l, row.p), row.p)
	}
}
