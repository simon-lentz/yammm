package hostpath

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
)

// TestLinkWalk_RefusesAChainRewrittenPastItsBound holds the hand walk to its
// own bound: a link the kernel's check passed and that is rewritten into a
// cycle before the walk follows it is refused with ELOOP, not followed forever.
func TestLinkWalk_RefusesAChainRewrittenPastItsBound(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	link, other := filepath.Join(dir, "L"), filepath.Join(dir, "M")
	if err := os.WriteFile(filepath.Join(dir, "f"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("f", link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	w, err := WalkLinks(link)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("M", link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("L", other); err != nil {
		t.Fatal(err)
	}
	for range 4 * maxLinkHops {
		if err = w.Follow(); err != nil {
			break
		}
	}
	if !errors.Is(err, syscall.ELOOP) {
		t.Errorf("the walk over a rewritten cycle ended with %v, want ELOOP", err)
	}
	if got := len(w.Names()); got != maxLinkHops+1 {
		t.Errorf("the walk followed %d links, want its bound %d", got-1, maxLinkHops)
	}
}

// TestLinkWalk_StageHandsItsDirectoryToTheStagingFile holds Stage to closing
// the walk: a Close after it releases nothing the staging file holds, so the
// staging file still commits, and a second Stage panics.
func TestLinkWalk_StageHandsItsDirectoryToTheStagingFile(t *testing.T) {
	t.Parallel()
	target := filepath.Join(t.TempDir(), "x.ys")
	w, err := WalkLinks(target)
	if err != nil {
		t.Fatal(err)
	}
	s, err := w.Stage(0o600, func(token string) string { return "x." + token + ".tmp" })
	if err != nil {
		t.Fatal(err)
	}
	w.Close()
	if _, err := s.File.WriteString("new"); err != nil {
		t.Fatal(err)
	}
	if err := s.File.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.Commit(); err != nil {
		t.Errorf("Commit after the walk's Close: %v", err)
	}
	if got, _ := os.ReadFile(target); string(got) != "new" {
		t.Errorf("the target holds %q, want %q", got, "new")
	}
	defer func() {
		if recover() == nil {
			t.Error("Stage after Stage did not panic")
		}
	}()
	_, _ = w.Stage(0o600, func(token string) string { return token })
}

// TestLinkWalk_StageAfterClosePanics holds a closed walk to staging nothing.
func TestLinkWalk_StageAfterClosePanics(t *testing.T) {
	t.Parallel()
	w, err := WalkLinks(filepath.Join(t.TempDir(), "x.ys"))
	if err != nil {
		t.Fatal(err)
	}
	w.Close()
	defer func() {
		if recover() == nil {
			t.Error("Stage after Close did not panic")
		}
	}()
	_, _ = w.Stage(0o600, func(token string) string { return token })
}

// TestLinkWalk_LstatAgreesWithTheOS holds the walk's Lstat to os.Lstat's
// answer for each kind of file: its type, permission and special bits, and
// its size.
func TestLinkWalk_LstatAgreesWithTheOS(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := func(name string) string { return filepath.Join(dir, name) }
	if err := os.WriteFile(path("file"), []byte("12345"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, mode := range map[string]fs.FileMode{"setuid": fs.ModeSetuid | 0o755, "setgid": fs.ModeSetgid | 0o755} {
		if err := os.WriteFile(path(name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path(name), mode); err != nil {
			t.Fatal(err)
		}
	}
	for name, mode := range map[string]fs.FileMode{"dir": 0o750, "sticky": fs.ModeSticky | 0o777, "setgid_dir": fs.ModeSetgid | 0o750} {
		if err := os.Mkdir(path(name), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path(name), mode); err != nil {
			t.Fatal(err)
		}
	}
	names := []string{path("file"), path("setuid"), path("setgid"), path("dir"), path("sticky"), path("setgid_dir")}
	if err := os.Symlink("file", path("link")); err == nil {
		names = append(names, path("link"))
	}
	if runtime.GOOS != "windows" {
		names = append(names, "/dev/null")
	}
	for _, block := range []string{"/dev/disk0", "/dev/vda", "/dev/sda", "/dev/loop0"} {
		if _, err := os.Lstat(block); err == nil {
			names = append(names, block)
			break
		}
	}
	for _, name := range names {
		want, err := os.Lstat(name)
		if err != nil {
			t.Fatal(err)
		}
		w, err := WalkLinks(name)
		if err != nil {
			t.Fatal(err)
		}
		got, err := w.Lstat()
		w.Close()
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if got.Mode() != want.Mode() || got.Size() != want.Size() || got.IsDir() != want.IsDir() {
			t.Errorf("%s: mode %v size %d, want mode %v size %d", name, got.Mode(), got.Size(), want.Mode(), want.Size())
		}
	}
}

// TestStage_NoUnusedNameIsAPathError holds a staging file that finds no unused
// name to an [fs.PathError] that names the target once and is an
// [fs.ErrExist], so a caller that names its operand can drop the target.
func TestStage_NoUnusedNameIsAPathError(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	target := filepath.Join(dir, "x.ys")
	if err := os.WriteFile(filepath.Join(dir, "taken"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Stage(target, 0o600, func(string) string { return "taken" })
	var pe *fs.PathError
	if !errors.As(err, &pe) || pe.Path != target || !errors.Is(err, fs.ErrExist) {
		t.Fatalf("Stage with every name taken = %v, want a path error on %s that is fs.ErrExist", err, target)
	}
	if strings.Contains(pe.Err.Error(), target) {
		t.Errorf("the cause %q names the target again", pe.Err)
	}
}

// TestLinkWalk_ASecondCloseReleasesNothing holds Close to releasing the
// directory once: a second Close leaves alone the descriptor the kernel gave
// the next open, which may reuse the walk's number.
func TestLinkWalk_ASecondCloseReleasesNothing(t *testing.T) {
	// Not parallel: the test needs the next open to take the descriptor the
	// first Close freed, which a parallel test's open would take first.
	dir := t.TempDir()
	w, err := WalkLinks(filepath.Join(dir, "x.ys"))
	if err != nil {
		t.Fatal(err)
	}
	w.Close()
	f, err := os.Create(filepath.Join(dir, "after"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	w.Close()
	if _, err := f.WriteString("still open"); err != nil {
		t.Errorf("a second Close released the next open's descriptor: %v", err)
	}
}

// TestLinkWalk_RefusesACycleInADirectory holds a walk to ELOOP for a path under
// a cycle of links, one level or two below it, reached directly, through a
// final link, or through a link in a directory of the path: Windows answers a
// lookup under the cycle as missing and refuses only the cyclic element, so its
// first stat alone does not see the cycle.
func TestLinkWalk_RefusesACycleInADirectory(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.Symlink("d2", filepath.Join(dir, "d1")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.Symlink("d1", filepath.Join(dir, "d2")); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "to-cycle")
	if err := os.Symlink(filepath.Join("d1", "snap.ys"), link); err != nil {
		t.Fatal(err)
	}
	deep := filepath.Join(dir, "to-deep")
	if err := os.Symlink(filepath.Join("d1", "sub", "snap.ys"), deep); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("d1", "y"), filepath.Join(dir, "mid")); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{
		filepath.Join(dir, "d1", "snap.ys"), filepath.Join(dir, "d1", "sub", "snap.ys"),
		link, deep, filepath.Join(dir, "mid", "snap.ys"),
	} {
		if err := walkToFile(p); !errors.Is(err, syscall.ELOOP) {
			t.Errorf("a walk from %s ended with %v, want ELOOP", p, err)
		}
	}
}

// TestLinkWalk_FollowRefusesALinkRewrittenIntoACycle holds Follow to ELOOP
// for a link the walk's first stat passed and that is rewritten, before Follow,
// to a path under a cycle of links: the refusal comes from the target's
// directory, held by a descriptor or looked up by its text.
func TestLinkWalk_FollowRefusesALinkRewrittenIntoACycle(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "f"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "L")
	if err := os.Symlink("f", link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	w, err := WalkLinks(link)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	for _, l := range [][2]string{{"d2", "d1"}, {"d1", "d2"}} {
		if err := os.Symlink(l[0], filepath.Join(dir, l[1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("d1", "snap.ys"), link); err != nil {
		t.Fatal(err)
	}
	if err := w.Follow(); !errors.Is(err, syscall.ELOOP) {
		t.Errorf("Follow of a link rewritten into a cycle = %v, want ELOOP", err)
	}
}

// walkToFile walks the links at p to the first element that is no link and
// returns the error that ends the walk early.
func walkToFile(p string) error {
	w, err := WalkLinks(p)
	if err != nil {
		return err
	}
	defer w.Close()
	for {
		info, err := w.Lstat()
		if err != nil {
			return err
		}
		if info.Mode()&fs.ModeSymlink == 0 {
			return nil
		}
		if err := w.Follow(); err != nil {
			return err
		}
	}
}

// TestLinkWalk_EnterRefusesADirectoryTheKernelRefusesAsALoop holds enter to
// ELOOP, naming the element, when its directory's open answers the kernel's
// loop refusal: ELOOP, or on Windows ERROR_CANT_RESOLVE_FILENAME. Any other
// failure is kept for the lookups to report.
func TestLinkWalk_EnterRefusesADirectoryTheKernelRefusesAsALoop(t *testing.T) {
	t.Parallel()
	causes := []error{syscall.ELOOP}
	if runtime.GOOS == "windows" {
		causes = append(causes, cantResolveFilename)
	}
	for _, cause := range causes {
		w := &LinkWalk{name: filepath.Join("d", "x.ys")}
		err := w.enter("d", "x.ys", func() (stageDir, error) {
			return stageDir{}, &fs.PathError{Op: "stat", Path: "d", Err: cause}
		})
		if !errors.Is(err, syscall.ELOOP) || !strings.Contains(err.Error(), w.name) {
			t.Errorf("enter over a directory answering %v = %v, want ELOOP naming %s", cause, err, w.name)
		}
	}
	w := &LinkWalk{name: filepath.Join("d", "x.ys")}
	if err := w.enter("d", "x.ys", func() (stageDir, error) { return stageDir{}, fs.ErrPermission }); err != nil || !errors.Is(w.dirErr, fs.ErrPermission) {
		t.Errorf("enter over an unreadable directory = %v, dirErr %v; want nil and the open's error kept", err, w.dirErr)
	}
}

// cycleLookups answers as Windows was measured to answer a tree holding a
// cycle of links at root/d1: a stat of d1 is refused as a chain of links, a
// stat of a path under it answers missing, root/mid is a link to d1/y, and
// root/l1 is a link to "l2" in directory form, l2 a link to d1/y. Every other
// path under root is missing, and root is a directory. An lstat of a name in
// directory form follows its last link, as Windows' and Unix kernels' do.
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

// TestLoopUnder_FindsAChainOfLinksOnTheWayToAMissingPath holds loopUnder to a
// refusal on the way to a missing path, by its parents or through a dangling
// link, a target in directory form among them, and to none when the first
// element that answers exists, when no element up to the root exists, or past
// maxLinkHops dangling links, in trees answering as Windows answers a cycle
// and on this host's disk.
func TestLoopUnder_FindsAChainOfLinksOnTheWayToAMissingPath(t *testing.T) {
	t.Parallel()
	root := filepath.Join(t.TempDir(), "r")
	for p, want := range map[string]bool{
		filepath.Join(root, "d1", "x.ys"):             true,
		filepath.Join(root, "d1", "sub", "x.ys"):      true,
		filepath.Join(root, "mid"):                    true,
		filepath.Join(root, "mid", "sub", "x.ys"):     true,
		filepath.Join(root, "l1", "x.ys"):             true,
		filepath.Join(root, "x.ys"):                   false,
		filepath.Join(root, "missing", "sub", "x.ys"): false,
	} {
		if got := loopUnder(cycleLookups{root: root}, p); got != want {
			t.Errorf("loopUnder over the measured answers (%s) = %t, want %t", p, got, want)
		}
	}
	outside := filepath.Join(filepath.VolumeName(root)+string(filepath.Separator), "elsewhere", "x.ys")
	if loopUnder(cycleLookups{root: root}, outside) {
		t.Errorf("loopUnder(%s), no element up to the root existing, = true, want false", outside)
	}
	chain := filepath.Join(t.TempDir(), "c")
	if loopUnder(chainLookups{dir: chain, n: maxLinkHops + 1}, filepath.Join(chain, "l0")) {
		t.Errorf("loopUnder through %d dangling links = true, want false", maxLinkHops+1)
	}
	dir := t.TempDir()
	if err := os.Symlink("d2", filepath.Join(dir, "d1")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.Symlink("d1", filepath.Join(dir, "d2")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("d1", "y"), filepath.Join(dir, "mid")); err != nil {
		t.Fatal(err)
	}
	rows := map[string]bool{
		filepath.Join(dir, "d1", "x.ys"):             true,
		filepath.Join(dir, "d1", "sub", "x.ys"):      true,
		filepath.Join(dir, "mid", "sub", "x.ys"):     true,
		filepath.Join(dir, "x.ys"):                   false,
		filepath.Join(dir, "missing", "sub", "x.ys"): false,
	}
	if runtime.GOOS == "windows" {
		for l := 'Z'; l >= 'D'; l-- {
			if _, err := os.Stat(string(l) + `:\`); errors.Is(err, fs.ErrNotExist) {
				rows[string(l)+`:\missing\x.ys`] = false
				break
			}
		}
	}
	for p, want := range rows {
		if got := loopUnder(hostLookups{}, p); got != want {
			t.Errorf("loopUnder(%s) = %t, want %t", p, got, want)
		}
	}
}
