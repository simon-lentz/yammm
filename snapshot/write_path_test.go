package snapshot_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/snapshot"
)

// linkedFixture builds dir/link -> real/deep/x and returns dir. A ".." after
// link names dir on the text and dir/real/deep on disk.
func linkedFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "real", "deep", "x"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("real", "deep", "x"), filepath.Join(dir, "link")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	return dir
}

// readOrMissing returns the content of path, or "<missing>".
func readOrMissing(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return "<missing>"
	}
	return string(b)
}

// A symbolic link at the path survives, and the file it names is written,
// through a chain of links and through a dangling one.
func TestWriteFile_FollowsALinkAtThePath(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	links := map[string]string{
		"one.ys":      "real.ys",
		"two.ys":      "one.ys",
		"dangling.ys": "absent.ys",
	}
	if err := os.WriteFile(filepath.Join(dir, "real.ys"), []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, target := range links {
		if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
	}
	for _, c := range []struct{ link, reached string }{
		{"one.ys", "real.ys"},
		{"two.ys", "real.ys"},
		{"dangling.ys", "absent.ys"},
	} {
		payload := "through " + c.link
		if err := snapshot.WriteFile(filepath.Join(dir, c.link), []byte(payload)); err != nil {
			t.Fatalf("WriteFile(%s): %v", c.link, err)
		}
		if got := readOrMissing(filepath.Join(dir, c.reached)); got != payload {
			t.Errorf("WriteFile(%s): %s holds %q, want %q", c.link, c.reached, got, payload)
		}
	}
	for name, target := range links {
		if got, err := os.Readlink(filepath.Join(dir, name)); err != nil || got != target {
			t.Errorf("%s is no longer a link to %s (%q, %v)", name, target, got, err)
		}
	}
	assertNoStagingFiles(t, dir)
}

// A ".." in the path cancels the element before it, so a ".." after a linked
// directory names the file beside the link, and the staging file is made in
// that file's directory.
func TestWriteFile_EvaluatesADotDotOnThePathsText(t *testing.T) {
	t.Parallel()
	dir := linkedFixture(t)
	sep := string(filepath.Separator)
	if err := snapshot.WriteFile(dir+sep+"link"+sep+".."+sep+"w.ys", []byte("text")); err != nil {
		t.Fatal(err)
	}
	if got := readOrMissing(filepath.Join(dir, "w.ys")); got != "text" {
		t.Errorf("the file beside the link holds %q, want %q", got, "text")
	}
	if got := readOrMissing(filepath.Join(dir, "real", "deep", "w.ys")); got != "<missing>" {
		t.Errorf("the file the kernel reaches was written: %q", got)
	}
	assertNoStagingFiles(t, dir)
}

// A link whose target climbs out of a linked directory is written where the
// kernel reaches it, and staged beside that file. On Unix the directory the
// target's text names is sealed, so a staging file made there fails. Windows
// evaluates the target's ".." on its text, so there the file the text names is
// the one written, with no staging file left beside either.
func TestWriteFile_StagesBesideTheFileALinkReaches(t *testing.T) {
	t.Parallel()
	dir := linkedFixture(t)
	sep := string(filepath.Separator)
	if err := os.Symlink("link"+sep+".."+sep+"e.ys", filepath.Join(dir, "u.ys")); err != nil {
		t.Fatal(err)
	}
	reached, other := filepath.Join(dir, "real", "deep", "e.ys"), filepath.Join(dir, "e.ys")
	if runtime.GOOS == "windows" {
		reached, other = other, reached
	} else {
		if os.Geteuid() == 0 {
			t.Skip("root ignores the write bit")
		}
		if err := os.Chmod(dir, 0o550); err != nil { //nolint:gosec // a directory the test must not be able to write
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o750) }) //nolint:gosec // restoring the test's own directory
	}
	if err := snapshot.WriteFile(filepath.Join(dir, "u.ys"), []byte("reached")); err != nil {
		t.Fatalf("WriteFile through u.ys: %v", err)
	}
	if got := readOrMissing(reached); got != "reached" {
		t.Errorf("the file the link reaches, %s, holds %q, want %q", reached, got, "reached")
	}
	if got := readOrMissing(other); got != "<missing>" {
		t.Errorf("%s, which the host does not reach, holds %q", other, got)
	}
	assertNoStagingFiles(t, dir)
}

// A cycle of links is refused rather than followed, and nothing is written.
func TestWriteFile_RefusesALinkCycle(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.Symlink("b.ys", filepath.Join(dir, "a.ys")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.Symlink("a.ys", filepath.Join(dir, "b.ys")); err != nil {
		t.Fatal(err)
	}
	err := snapshot.WriteFile(filepath.Join(dir, "a.ys"), []byte("x"))
	if !errors.Is(err, syscall.ELOOP) {
		t.Fatalf("WriteFile over a cycle: error %v, want ELOOP", err)
	}
	if !strings.Contains(err.Error(), "resolve target") {
		t.Errorf("error %q does not name the failing step", err)
	}
	for _, name := range []string{"a.ys", "b.ys"} {
		if info, err := os.Lstat(filepath.Join(dir, name)); err != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Errorf("%s is no longer a link (%v)", name, err)
		}
	}
	assertNoStagingFiles(t, dir)
}

// A chain of as many links as the kernel follows is written through, and one
// link more is refused, as the kernel refuses it: darwin and Linux set different
// bounds, so the bound is measured on the host, never assumed.
func TestWriteFile_FollowsAsManyLinksAsTheKernel(t *testing.T) {
	t.Parallel()
	const chain = 300
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "end.ys"), []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	prev := "end.ys"
	for i := 1; i <= chain; i++ {
		name := fmt.Sprintf("l%d.ys", i)
		if err := os.Symlink(prev, filepath.Join(dir, name)); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		prev = name
	}
	bound := 0
	for bound < chain {
		if _, err := os.Stat(filepath.Join(dir, fmt.Sprintf("l%d.ys", bound+1))); err != nil {
			break
		}
		bound++
	}
	if bound == chain {
		t.Fatalf("the kernel followed a chain of %d links", chain)
	}
	if err := snapshot.WriteFile(filepath.Join(dir, fmt.Sprintf("l%d.ys", bound)), []byte("new")); err != nil {
		t.Fatalf("a chain of %d links: %v", bound, err)
	}
	if got := readOrMissing(filepath.Join(dir, "end.ys")); got != "new" {
		t.Errorf("the end of a chain of %d links holds %q, want %q", bound, got, "new")
	}
	err := snapshot.WriteFile(filepath.Join(dir, fmt.Sprintf("l%d.ys", bound+1)), []byte("x"))
	if !errors.Is(err, syscall.ELOOP) {
		t.Errorf("a chain of %d links, past the kernel's %d: error %v, want ELOOP", bound+1, bound, err)
	}
	if got := readOrMissing(filepath.Join(dir, "end.ys")); got != "new" {
		t.Errorf("a refused chain wrote the end: it holds %q", got)
	}
	assertNoStagingFiles(t, dir)
}

// ScanDir reads the directory its yielded paths name: a ".." after a linked
// directory cancels the element before it, so the scan lists the directory
// beside the link and opens each file it lists.
func TestScanDir_ReadsTheDirectoryItsPathsName(t *testing.T) {
	t.Parallel()
	dir := linkedFixture(t)
	if err := os.WriteFile(filepath.Join(dir, "only_text.ys"), []byte("not a snapshot"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "real", "deep", "only_kernel.ys"), []byte("not a snapshot"), 0o600); err != nil {
		t.Fatal(err)
	}
	sep := string(filepath.Separator)
	scanned := dir + sep + "link" + sep + ".."
	var names []string
	for entry, err := range snapshot.ScanDir(t.Context(), scanned) {
		if err != nil {
			t.Fatalf("scan: %v", err)
		}
		names = append(names, entry.Name)
		if want := filepath.Join(scanned, entry.Name); entry.Path != want {
			t.Errorf("%s: Path %q, want %q", entry.Name, entry.Path, want)
		}
		if errors.Is(entry.Err, diag.E_SNAPSHOT_IO) {
			t.Errorf("%s could not be opened: %s", entry.Name, entry.Err)
		}
	}
	if !slices.Equal(names, []string{"only_text.ys"}) {
		t.Errorf("ScanDir(%s) listed %q, want the directory beside the link", scanned, names)
	}
}

// A relative path that climbs out of a working directory entered through a
// symbolic link is written where the loader reads it, beside the link's own
// directory, and not beside the directory the link reached.
func TestWriteFile_ClimbsFromTheWorkingDirectoryAsSpelled(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "phys", "inner"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "logical"), 0o750); err != nil {
		t.Fatal(err)
	}
	cwd := filepath.Join(root, "logical", "cwd")
	if err := os.Symlink(filepath.Join(root, "phys", "inner"), cwd); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	t.Chdir(cwd)
	if err := snapshot.WriteFile(".."+string(filepath.Separator)+"x.ys", []byte("logical")); err != nil {
		t.Fatal(err)
	}
	if got := readOrMissing(filepath.Join(root, "logical", "x.ys")); got != "logical" {
		t.Errorf("the file the loader reads holds %q, want %q", got, "logical")
	}
	if got := readOrMissing(filepath.Join(root, "phys", "x.ys")); got != "<missing>" {
		t.Errorf("the file beside the directory the link reached was written: %q", got)
	}
}

// A climbing dir is listed where WriteFile writes and the loader reads, beside
// the link's own directory, and each yielded Path is absolute, so a caller that
// opens or writes it reaches the file listed from any working directory.
func TestScanDir_ClimbsFromTheWorkingDirectoryAsSpelled(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{filepath.Join("phys", "inner"), filepath.Join("phys", "snaps"), filepath.Join("logical", "snaps")} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "logical", "snaps", "logical.ys"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "phys", "snaps", "phys.ys"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	cwd := filepath.Join(root, "logical", "cwd")
	if err := os.Symlink(filepath.Join(root, "phys", "inner"), cwd); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	t.Chdir(cwd)
	var paths []string
	for entry, err := range snapshot.ScanDir(t.Context(), filepath.Join("..", "snaps")) {
		if err != nil {
			t.Fatalf("scan: %v", err)
		}
		paths = append(paths, entry.Path)
	}
	want := filepath.Join(root, "logical", "snaps", "logical.ys")
	if len(paths) != 1 || !sameFile(t, paths[0], want) || !filepath.IsAbs(paths[0]) {
		t.Errorf("ScanDir(../snaps) yields %q, want the absolute path of %s", paths, want)
	}
}

// sameFile reports whether a and b name one file.
func sameFile(t *testing.T, a, b string) bool {
	t.Helper()
	ai, err := os.Stat(a)
	if err != nil {
		return false
	}
	bi, err := os.Stat(b)
	if err != nil {
		t.Fatal(err)
	}
	return os.SameFile(ai, bi)
}

// TestWriteFile_ReplacesAFileReachedThroughALongLink holds a replacement to
// the file the kernel writes for the path: darwin counts a link's body and the
// rest of the path against MAXPATHLEN, so through a link of 1,014 bytes
// "/x.ys" fits and the staging name, longer, spelled through the link does not.
func TestWriteFile_ReplacesAFileReachedThroughALongLink(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("the link needs a Unix kernel's MAXPATHLEN arithmetic")
	}
	dir := t.TempDir()
	link := filepath.Join(dir, "L")
	if err := os.Symlink(strings.Repeat("./", 507), link); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(link, "x.ys")
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatalf("the target itself must be writable: %v", err)
	}
	if err := snapshot.WriteFile(path, []byte("new")); err != nil {
		t.Fatalf("WriteFile through a 1,014-byte link = %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(dir, "x.ys")); err != nil || string(got) != "new" {
		t.Errorf("the file the link reaches holds %q, %v; want the written bytes", got, err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 2 {
		t.Errorf("the directory holds %d entries, want the link and the file: %v", len(entries), entries)
	}
}

// A final link whose target, joined to the link's directory, passes the host's
// path limit is written as the kernel opens it: the kernel reads the target
// from the link's directory, so only the target counts against the limit.
func TestWriteFile_ReplacesTheFileALongFinalLinkNames(t *testing.T) {
	t.Parallel()
	limit := map[string]int{"darwin": 1024, "linux": 4096}[runtime.GOOS]
	if limit == 0 {
		t.Skipf("the path limit of %s is not known here", runtime.GOOS)
	}
	dir := t.TempDir()
	target := strings.Repeat("./", (limit-len("x.ys")-16)/2) + "x.ys"
	link := filepath.Join(dir, "L.ys")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "x.ys"), []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(link); err != nil || string(got) != "old" {
		t.Fatalf("the kernel does not read the file through the link: %q, %v", got, err)
	}
	if _, err := os.Lstat(dir + string(filepath.Separator) + target); !errors.Is(err, syscall.ENAMETOOLONG) {
		t.Fatalf("the joined target stats as %v, want ENAMETOOLONG", err)
	}
	if err := snapshot.WriteFile(link, []byte("new")); err != nil {
		t.Fatalf("WriteFile through a %d-byte link target: %v", len(target), err)
	}
	if got := readOrMissing(filepath.Join(dir, "x.ys")); got != "new" {
		t.Errorf("the file the link names holds %q, want %q", got, "new")
	}
	if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the link is no longer a link (%v)", err)
	}
	assertNoStagingFiles(t, dir)
}

// A cycle of links in a directory of the path is refused before anything is
// staged, as the kernel refuses to follow it: a path one level or two below
// it, a final link to one, a path through a link into the cycle, and the
// cycle's directories in directory form.
func TestWriteFile_ACycleInADirectoryIsRefusedBeforeStaging(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.Symlink("d2", filepath.Join(dir, "d1")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.Symlink("d1", filepath.Join(dir, "d2")); err != nil {
		t.Fatal(err)
	}
	deep := filepath.Join(dir, "to-deep")
	if err := os.Symlink(filepath.Join("d1", "sub", "snap.ys"), deep); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("d1", "y"), filepath.Join(dir, "mid")); err != nil {
		t.Fatal(err)
	}
	sep := string(filepath.Separator)
	for _, p := range []string{
		filepath.Join(dir, "d1", "snap.ys"), filepath.Join(dir, "d1", "sub", "snap.ys"),
		deep, filepath.Join(dir, "mid", "snap.ys"),
		filepath.Join(dir, "d1") + sep, filepath.Join(dir, "d1", "sub") + sep,
	} {
		err := snapshot.WriteFile(p, []byte("x"))
		if !errors.Is(err, syscall.ELOOP) || !strings.HasPrefix(err.Error(), "resolve target: ") {
			t.Errorf("WriteFile(%s): error %v, want ELOOP tagged resolve target", p, err)
		}
	}
	assertNoStagingFiles(t, dir)
}

// A long final link into a missing directory or under a regular file is
// refused with the kernel's cause, ENOENT or ENOTDIR.
func TestWriteFile_ALongLinkIntoABadDirectoryNamesItsCause(t *testing.T) {
	t.Parallel()
	limit := map[string]int{"darwin": 1024, "linux": 4096}[runtime.GOOS]
	if limit == 0 {
		t.Skipf("the path limit of %s is not known here", runtime.GOOS)
	}
	for base, want := range map[string]error{"missing/x.ys": syscall.ENOENT, "file.txt/x.ys": syscall.ENOTDIR} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "file.txt"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(dir, "L.ys")
		if err := os.Symlink(strings.Repeat("./", (limit-len(base)-16)/2)+base, link); err != nil {
			t.Fatal(err)
		}
		if err := snapshot.WriteFile(link, []byte("new")); !errors.Is(err, want) {
			t.Errorf("%s: WriteFile = %v, want %v", base, err, want)
		}
		assertNoStagingFiles(t, dir)
	}
}

// A write through a chain of links, or one that fails at an empty link, leaves
// the process's descriptor count where it was.
func TestWriteFile_HoldsNoDescriptor(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no descriptor table to count")
	}
	dir := t.TempDir()
	for name, target := range map[string]string{"a.ys": "b.ys", "b.ys": "x.ys"} {
		if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	paths := []string{"a.ys"}
	if os.Symlink("", filepath.Join(dir, "e.ys")) == nil {
		paths = append(paths, "e.ys")
	}
	count := func() int {
		entries, err := os.ReadDir("/dev/fd")
		if err != nil {
			t.Skipf("/dev/fd cannot be read: %v", err)
		}
		return len(entries)
	}
	before := count()
	for range 32 {
		for _, p := range paths {
			_ = snapshot.WriteFile(filepath.Join(dir, p), []byte("x"))
		}
	}
	if after := count(); after > before+4 {
		t.Errorf("open descriptors went from %d to %d", before, after)
	}
}

// TestWriteFile_AnOperandPastThePathLimitIsRefused holds WriteFile to
// ENAMETOOLONG, tagged with the resolve step, for a path past the host's limit
// whose directory fits it, as a read of it through hostpath.OpenFile is refused.
func TestWriteFile_AnOperandPastThePathLimitIsRefused(t *testing.T) {
	t.Parallel()
	limit := map[string]int{"darwin": 1024, "linux": 4096}[runtime.GOOS]
	if limit == 0 {
		t.Skipf("the path limit of %s is not known here", runtime.GOOS)
	}
	dir := t.TempDir()
	for len(dir) < limit-200 {
		dir = filepath.Join(dir, strings.Repeat("a", 100))
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, strings.Repeat("n", 240)+".ys")
	err := snapshot.WriteFile(p, []byte("x"))
	if !errors.Is(err, syscall.ENAMETOOLONG) || !strings.HasPrefix(err.Error(), "resolve target: ") {
		t.Errorf("WriteFile of a %d-byte path = %v, want ENAMETOOLONG tagged resolve target", len(p), err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("WriteFile left %d entries in its directory", len(entries))
	}
}
