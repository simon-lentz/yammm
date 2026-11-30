package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// TestWriteFile_FollowsAsManyLinksAsTheKernel holds the write to the chain the
// kernel follows: a chain as long as the host's bound is written, and one link
// more is refused, as cat refuses it. darwin and Linux set different bounds,
// so the bound is measured, never assumed.
func TestWriteFile_FollowsAsManyLinksAsTheKernel(t *testing.T) {
	t.Parallel()
	const chain = 300
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "end.dat"), []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	prev := "end.dat"
	for i := 1; i <= chain; i++ {
		name := fmt.Sprintf("l%d", i)
		if err := os.Symlink(prev, filepath.Join(dir, name)); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		prev = name
	}
	bound := 0
	for bound < chain {
		if _, err := os.Stat(filepath.Join(dir, fmt.Sprintf("l%d", bound+1))); err != nil {
			break
		}
		bound++
	}
	if bound == chain {
		t.Fatalf("the kernel followed a chain of %d links", chain)
	}
	if err := WriteFile(filepath.Join(dir, fmt.Sprintf("l%d", bound)), []byte("new")); err != nil {
		t.Fatalf("a chain of %d links: %v", bound, err)
	}
	err := WriteFile(filepath.Join(dir, fmt.Sprintf("l%d", bound+1)), []byte("x"))
	if !errors.Is(err, syscall.ELOOP) {
		t.Errorf("a chain of %d links, past the kernel's %d: error %v, want ELOOP", bound+1, bound, err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "end.dat")); string(got) != "new" {
		t.Errorf("the chain's end holds %q, want the bound's write and nothing after", got)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".yammm-") {
			t.Errorf("left behind: %q", e.Name())
		}
	}
}

// TestWriteFile_ReplacesTheFileALongFinalLinkNames holds a final link whose
// target, joined to the link's directory, passes the host's path limit to the
// file the kernel opens through it: the kernel reads the target from the
// link's directory, so only the target counts against the limit.
func TestWriteFile_ReplacesTheFileALongFinalLinkNames(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	link, joined := longFinalLink(t, dir, "x.dat")
	if err := os.WriteFile(filepath.Join(dir, "x.dat"), []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(link); err != nil || string(got) != "old" {
		t.Fatalf("the kernel does not read the file through the link: %q, %v", got, err)
	}
	if _, err := os.Lstat(joined); !errors.Is(err, syscall.ENAMETOOLONG) {
		t.Fatalf("the joined target %d bytes long stats as %v, want ENAMETOOLONG", len(joined), err)
	}
	for range 3 {
		if err := WriteFile(link, []byte("new")); err != nil {
			t.Fatalf("WriteFile through a %d-byte link target = %v", len(joined), err)
		}
	}
	if got, err := os.ReadFile(filepath.Join(dir, "x.dat")); err != nil || string(got) != "new" {
		t.Errorf("the file the link names holds %q, %v; want the written bytes", got, err)
	}
	if !isSymlink(link) {
		t.Error("the link was replaced by a regular file")
	}
	assertNoDebris(t, dir, "L", "x.dat")
}

// longFinalLink makes dir/L a link to base, spelled with enough "./" elements
// that the target fits the host's path limit and the target joined to dir does
// not. It returns the link and that joined text, and skips off darwin and
// Linux, whose limits it knows.
func longFinalLink(t *testing.T, dir, base string) (link, joined string) {
	t.Helper()
	limit := map[string]int{"darwin": 1024, "linux": 4096}[runtime.GOOS]
	if limit == 0 {
		t.Skipf("the path limit of %s is not known here", runtime.GOOS)
	}
	target := strings.Repeat("./", (limit-len(base)-16)/2) + base
	link = filepath.Join(dir, "L")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	return link, dir + string(filepath.Separator) + target
}

// TestWriteFile_QuotesAPathThatIsNotUTF8 holds a failed write's error to the
// operand as [Open] names it: quoted, since a JSON document writes an invalid
// byte as U+FFFD and the operator could not read the path back.
func TestWriteFile_QuotesAPathThatIsNotUTF8(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "absent\xff", "out.json")
	err := WriteFile(path, []byte("x"))
	if err == nil {
		t.Fatal("a write under a missing directory reported success")
	}
	if text := err.Error(); !strings.Contains(text, strconv.Quote(path)) || strings.Contains(text, path) {
		t.Errorf("error %q must name %s quoted, never raw", text, strconv.Quote(path))
	}
}

// descriptorChain makes dir/L a link whose target reaches name in a link to
// the process's descriptor table, /dev/fd, padded with "./" elements past the
// host's path limit when long is set, as [longFinalLink] pads one. It skips off
// darwin and Linux.
func descriptorChain(t *testing.T, dir, name string, long bool) string {
	t.Helper()
	limit := map[string]int{"darwin": 1024, "linux": 4096}[runtime.GOOS]
	if limit == 0 {
		t.Skipf("the path limit of %s is not known here", runtime.GOOS)
	}
	if err := os.Symlink("/dev/fd", filepath.Join(dir, "fdl")); err != nil {
		t.Fatal(err)
	}
	tail := "fdl/" + name
	target := tail
	if long {
		target = strings.Repeat("./", (limit-len(tail)-16)/2) + tail
	}
	link := filepath.Join(dir, "L")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if long {
		if _, err := os.Lstat(dir + string(filepath.Separator) + target); !errors.Is(err, syscall.ENAMETOOLONG) {
			t.Fatalf("the joined target stats as %v, want ENAMETOOLONG", err)
		}
	}
	return link
}

// TestWriteFile_ALinkToADescriptorContinuesItsStream holds a link chain that
// ends at one of the process's descriptors to that descriptor, as the kernel
// reaches it: the payload continues the stream at the descriptor's offset and
// the file the descriptor holds is not replaced, also when the chain's text
// passes the host's path limit.
func TestWriteFile_ALinkToADescriptorContinuesItsStream(t *testing.T) {
	t.Parallel()
	for _, long := range []bool{false, true} {
		f, _ := heldDescriptorOpened(t, os.O_TRUNC)
		link := descriptorChain(t, t.TempDir(), strconv.FormatUint(uint64(f.Fd()), 10), long)
		before, err := os.Stat(f.Name())
		if err != nil {
			t.Fatal(err)
		}
		if err := WriteFile(link, []byte(targetPayload)); err != nil {
			t.Errorf("long %v: WriteFile through a link to the descriptor: %v", long, err)
			continue
		}
		if _, err := f.WriteString("later output\n"); err != nil {
			t.Fatal(err)
		}
		after, err := os.Stat(f.Name())
		if err != nil {
			t.Fatal(err)
		}
		if !os.SameFile(before, after) {
			t.Errorf("long %v: the write replaced the file the descriptor holds", long)
		}
		if got, _ := os.ReadFile(f.Name()); string(got) != earlierOutput+targetPayload+"later output\n" {
			t.Errorf("long %v: the descriptor's file holds %q, want the payload between the earlier and later output", long, got)
		}
	}
}

// TestWriteFile_ADescriptorOpenForReadingRefusesTheWrite holds a write through
// a descriptor open only for reading to a failure that leaves its file as it
// was, as `-o /dev/stdin < file` is.
func TestWriteFile_ADescriptorOpenForReadingRefusesTheWrite(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no descriptor paths")
	}
	path := filepath.Join(t.TempDir(), "in.txt")
	if err := os.WriteFile(path, []byte("held\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	fd := fmt.Sprintf("/dev/fd/%d", f.Fd())
	if err := WriteFile(fd, []byte(targetPayload)); err == nil {
		t.Errorf("WriteFile(%s) through a read-only descriptor reported success", fd)
	}
	if got, _ := os.ReadFile(path); string(got) != "held\n" {
		t.Errorf("the descriptor's file holds %q, want it unchanged", got)
	}
}

// TestCheckOutput_RefusesStandardErrorUnderJSONAlone holds CheckOutput to
// standard error under --json, by any spelling the write reaches it through,
// and to nothing else: text output, standard output, a FIFO named stderr and a
// path the write refuses in directory form all pass to the write.
func TestCheckOutput_RefusesStandardErrorUnderJSONAlone(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no descriptor paths")
	}
	dir := t.TempDir()
	fifo := filepath.Join(dir, "stderr")
	if out, err := exec.CommandContext(t.Context(), "mkfifo", fifo).CombinedOutput(); err != nil {
		t.Skipf("mkfifo: %v: %s", err, out)
	}
	linkDir := t.TempDir()
	if err := os.Symlink("/dev/stderr", filepath.Join(linkDir, "x")); err != nil {
		t.Fatal(err)
	}
	if names, _, err := WrittenNames(filepath.Join(linkDir, "x") + "/"); !errors.Is(err, syscall.ENOTDIR) {
		t.Errorf("WrittenNames of a link to /dev/stderr in directory form = %q, %v, want ENOTDIR, RefusedWrite's answer for that spelling", names, err)
	}
	refused := []string{"/dev/stderr", "/dev/fd/2", descriptorChain(t, t.TempDir(), "2", true)}
	for _, path := range refused {
		if err := CheckOutput(path, FormatJSON); ExitForError(err) != ExitUsage {
			t.Errorf("CheckOutput(%s, json) = %v, want a usage error", path, err)
		}
	}
	for _, c := range []struct {
		path   string
		format OutputFormat
	}{
		{"/dev/stderr", FormatText},
		{"/dev/stdout", FormatJSON},
		{fifo, FormatJSON},
		{"/dev/stderr/", FormatJSON},
		{"/dev/fd/2/.", FormatJSON},
		{filepath.Join(linkDir, "x") + "/", FormatJSON},
	} {
		if err := CheckOutput(c.path, c.format); err != nil {
			t.Errorf("CheckOutput(%s, %v) = %v, want the path left to the write", c.path, c.format, err)
		}
	}
}

// TestWriteFile_ALongLinkIntoABadDirectoryNamesItsCause holds a final link
// whose target fits the host's path limit, though its text joined to the
// link's directory does not, to the kernel's answer when the target's
// directory part is missing or a regular file: ENOENT or ENOTDIR, not the
// length of a text no lookup needs.
func TestWriteFile_ALongLinkIntoABadDirectoryNamesItsCause(t *testing.T) {
	t.Parallel()
	for base, want := range map[string]error{"missing/x.ys": syscall.ENOENT, "file.txt/x.ys": syscall.ENOTDIR} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "file.txt"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		link, _ := longFinalLink(t, dir, base)
		if err := WriteFile(link, []byte(targetPayload)); !errors.Is(err, want) {
			t.Errorf("%s: WriteFile = %v, want %v", base, err, want)
		}
	}
}

// TestWriteFile_ALongLinkToALinkReplacesTheFile holds a long link that is not
// the chain's last to the same lookup as the last one: each link is read in
// the directory the walk reached.
func TestWriteFile_ALongLinkToALinkReplacesTheFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.Symlink("x.ys", filepath.Join(dir, "M")); err != nil {
		t.Fatal(err)
	}
	link, _ := longFinalLink(t, dir, "M")
	if err := WriteFile(link, []byte(targetPayload)); err != nil {
		t.Fatalf("WriteFile through a long link to a link: %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "x.ys")); string(got) != targetPayload {
		t.Errorf("the file the chain names holds %q, want the payload", got)
	}
}

// TestWriteFile_AnAbsoluteLinkIntoAMissingDirectoryIsNotExist holds a link to
// an absolute path whose directory does not exist to ENOENT, from WriteFile
// and from WrittenNames.
func TestWriteFile_AnAbsoluteLinkIntoAMissingDirectoryIsNotExist(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	link := filepath.Join(dir, "L")
	if err := os.Symlink(filepath.Join(dir, "absent", "x.ys"), link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := WriteFile(link, []byte(targetPayload)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("WriteFile = %v, want ENOENT", err)
	}
	if names, _, err := WrittenNames(link); err != nil || len(names) != 2 {
		t.Errorf("WrittenNames = %q, %v, want the link and its target", names, err)
	}
}

// TestWrittenNames_RefusesWhatWriteFileRefuses holds WrittenNames to the
// refusal WriteFile gives a path in directory form: an absent element in an
// existing directory, a regular file, and, off Windows, a link to standard
// error, which macOS 26 follows through "x/".
func TestWrittenNames_RefusesWhatWriteFileRefuses(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	file := filepath.Join(dir, "f.ys")
	if err := os.WriteFile(file, []byte("f"), 0o600); err != nil {
		t.Fatal(err)
	}
	sep := string(filepath.Separator)
	paths := []string{filepath.Join(dir, "missing") + sep, file + sep}
	if runtime.GOOS != "windows" {
		link := filepath.Join(dir, "x")
		if err := os.Symlink("/dev/stderr", link); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, link+sep)
	}
	for _, p := range paths {
		if names, _, err := WrittenNames(p); !errors.Is(err, syscall.ENOTDIR) {
			t.Errorf("WrittenNames(%s) = %q, %v, want ENOTDIR", p, names, err)
		}
		if err := WriteFile(p, []byte(targetPayload)); !errors.Is(err, syscall.ENOTDIR) {
			t.Errorf("WriteFile(%s) = %v, want ENOTDIR", p, err)
		}
	}
	if got, _ := os.ReadFile(file); string(got) != "f" {
		t.Errorf("f.ys holds %q, want it unchanged", got)
	}
}

// TestWriteFile_ACycleInADirectoryIsRefused holds the write to ELOOP for a
// path one level or two below a cycle of links, a final link to one, a path
// through a link into the cycle and the cycle's directories in directory form,
// as the kernel refuses to follow them, and leaves no file in the directory.
func TestWriteFile_ACycleInADirectoryIsRefused(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.Symlink("d2", filepath.Join(dir, "d1")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.Symlink("d1", filepath.Join(dir, "d2")); err != nil {
		t.Fatal(err)
	}
	deep := filepath.Join(dir, "to-deep")
	if err := os.Symlink(filepath.Join("d1", "sub", "out.ys"), deep); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("d1", "y"), filepath.Join(dir, "mid")); err != nil {
		t.Fatal(err)
	}
	sep := string(filepath.Separator)
	for _, p := range []string{
		filepath.Join(dir, "d1", "out.ys"), filepath.Join(dir, "d1", "sub", "out.ys"),
		deep, filepath.Join(dir, "mid", "out.ys"),
		filepath.Join(dir, "d1") + sep, filepath.Join(dir, "d1", "sub") + sep,
	} {
		if err := WriteFile(p, []byte(targetPayload)); !errors.Is(err, syscall.ELOOP) {
			t.Errorf("WriteFile(%s) = %v, want ELOOP", p, err)
		}
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 4 {
		t.Errorf("the writes left %d entries, want the four links alone", len(entries))
	}
}

// TestWriteFile_AnOperandPastThePathLimitIsRefused holds the write to
// ENAMETOOLONG for a path past the host's limit whose directory fits it, as
// [Open] refuses a read of it, and leaves no file in the directory.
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
	if err := WriteFile(p, []byte(targetPayload)); !errors.Is(err, syscall.ENAMETOOLONG) {
		t.Errorf("WriteFile of a %d-byte path = %v, want ENAMETOOLONG", len(p), err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("the write left %d entries in its directory", len(entries))
	}
}
