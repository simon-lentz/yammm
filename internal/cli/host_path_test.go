package cli

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/simon-lentz/yammm/internal/hostpath"
	"github.com/simon-lentz/yammm/internal/raceskip"

	"github.com/simon-lentz/yammm/snapshot"
)

// In order: a directory, a relative and an absolute link to a directory in another branch, "..", ".", a name
// nothing answers to, and a regular file.
var hostPathComponents = []string{"d", "lr", "la", "..", ".", "m", "f"}

// In order: absent, a regular file, a relative link to a sibling, a relative link that climbs out of a linked
// directory ("lr/../e.json"), and an absolute link into the other branch.
var hostPathFiles = []string{"n.json", "e.json", "r.json", "u.json", "a.json"}

// hostPathFixture returns a root and a start three down a chain of "d" six deep, so three climbs stay inside.
// The links reach a second branch, b1/b2/far, and "m" and "n.json" exist nowhere.
func hostPathFixture(t *testing.T) (root, start string) {
	t.Helper()
	root = t.TempDir()
	sep := string(filepath.Separator)
	far := root + sep + "b1" + sep + "b2" + sep + "far"
	var nodes []string
	for _, base := range []string{root, far} {
		p := base
		for range 7 {
			nodes = append(nodes, p)
			p += sep + "d"
		}
	}
	nodes = append(nodes, root+sep+"b1", root+sep+"b1"+sep+"b2")
	for _, n := range nodes {
		if err := os.MkdirAll(n, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	for _, n := range nodes {
		if err := os.WriteFile(n+sep+"f", []byte("file\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(n+sep+"e.json", []byte("old "+n+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		rel, err := filepath.Rel(n, far)
		if err != nil {
			t.Fatal(err)
		}
		for name, target := range map[string]string{
			"lr":     rel,
			"la":     far,
			"r.json": "e.json",
			"u.json": "lr" + sep + ".." + sep + "e.json",
			"a.json": far + sep + "e.json",
		} {
			if err := os.Symlink(target, n+sep+name); err != nil {
				t.Skipf("symlinks unavailable: %v", err)
			}
		}
	}
	return root, root + sep + "d" + sep + "d" + sep + "d"
}

// hostPathEntry is one entry of a fixture: its kind, and a regular file's content or a link's target.
type hostPathEntry struct {
	kind fs.FileMode
	body string
}

func hostPathTree(t *testing.T, root string) map[string]hostPathEntry {
	t.Helper()
	tree := make(map[string]hostPathEntry)
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		tree[rel], err = readHostPathEntry(p, d.Type())
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

func readHostPathEntry(p string, kind fs.FileMode) (hostPathEntry, error) {
	e := hostPathEntry{kind: kind}
	var err error
	switch {
	case kind&fs.ModeSymlink != 0:
		e.body, err = os.Readlink(p)
	case kind.IsRegular():
		var b []byte
		b, err = os.ReadFile(p)
		e.body = string(b)
	}
	return e, err
}

// hostPathSite is one fixture that serves every case of a test: each case is measured against the pristine
// tree and then restored to it. prefix is what a generated spelling is appended to, and disk is the root as
// the resolver spells it.
type hostPathSite struct {
	root, prefix, disk string
	pristine           map[string]hostPathEntry
	measured           bool // changes ran and restore has not
}

func newHostPathSite(t *testing.T, place hostPathPlace) *hostPathSite {
	t.Helper()
	root, prefix := place(t)
	return &hostPathSite{root: root, prefix: prefix, disk: diskRoot(t, root), pristine: hostPathTree(t, root)}
}

// changes lists the entries that differ from the pristine tree. It refuses a site measured and not restored,
// since a leftover could hide a writer that wrote nothing.
func (s *hostPathSite) changes(t *testing.T) []string {
	t.Helper()
	if err := s.claim(); err != nil {
		t.Fatal(err)
	}
	return hostPathChanges(s.pristine, hostPathTree(t, s.root))
}

// claim marks the site measured, and refuses one not restored since its last measure.
func (s *hostPathSite) claim() error {
	if s.measured {
		return errors.New("the site was measured and not restored")
	}
	s.measured = true
	return nil
}

// restore removes every path changed lists, deepest first, and makes again each the pristine tree holds,
// shallowest first.
func (s *hostPathSite) restore(t *testing.T, changed []string) {
	t.Helper()
	s.measured = false
	paths := make([]string, 0, len(changed))
	for _, c := range changed {
		paths = append(paths, strings.TrimPrefix(c, "-"))
	}
	depth := func(p string) int { return strings.Count(p, string(filepath.Separator)) }
	slices.SortFunc(paths, func(a, b string) int { return depth(b) - depth(a) })
	for _, p := range paths {
		if err := os.RemoveAll(filepath.Join(s.root, p)); err != nil {
			t.Fatalf("restore %s: %v", p, err)
		}
	}
	for _, p := range slices.Backward(paths) {
		e, ok := s.pristine[p]
		if !ok {
			continue
		}
		full := filepath.Join(s.root, p)
		var err error
		switch {
		case e.kind&fs.ModeSymlink != 0:
			err = os.Symlink(e.body, full)
		case e.kind.IsDir():
			err = os.Mkdir(full, 0o750)
		default:
			err = os.WriteFile(full, []byte(e.body), 0o600)
		}
		if err != nil {
			t.Fatalf("restore %s: %v", p, err)
		}
	}
}

func TestHostPathSite_RestoresEveryKindOfChange(t *testing.T) {
	t.Parallel()
	if runtimeCannotLink(t) {
		t.Skip("symlinks unavailable")
	}
	site := newHostPathSite(t, absoluteStart)
	d := filepath.Join(site.root, "d")
	for _, step := range []func() error{
		func() error {
			//nolint:gosec // the mode snapshot.WriteFile's staging file takes under a 022 umask, renamed over the file
			return os.WriteFile(filepath.Join(d, "e.json.tmp"), []byte("new\n"), 0o644)
		},
		func() error { return os.Rename(filepath.Join(d, "e.json.tmp"), filepath.Join(d, "e.json")) },
		func() error { return os.WriteFile(filepath.Join(d, "n.json"), []byte("new\n"), 0o600) },
		func() error { return os.MkdirAll(filepath.Join(d, "m", "x"), 0o750) },
		func() error { return os.WriteFile(filepath.Join(d, "m", "x", "Order.json"), []byte("new\n"), 0o600) },
		func() error { return os.Remove(filepath.Join(d, "f")) },
		func() error { return os.Remove(filepath.Join(d, "r.json")) },
		func() error { return os.WriteFile(filepath.Join(d, "r.json"), []byte("new\n"), 0o600) },
		func() error { return os.Remove(filepath.Join(d, "lr")) },
		func() error { return os.Symlink(".", filepath.Join(d, "lr")) },
		func() error { return os.RemoveAll(filepath.Join(d, "d", "d", "d", "d", "d")) },
	} {
		if err := step(); err != nil {
			t.Fatal(err)
		}
	}
	changed := site.changes(t)
	if len(changed) != 16 {
		t.Fatalf("changes = %q, want the 16 entries the steps touched: seven, d/lr, and the removed directory with its 7 entries", changed)
	}
	site.restore(t, changed)
	if left := site.changes(t); len(left) != 0 {
		t.Errorf("restore left %q", left)
	}
	fixture, err := os.Stat(filepath.Join(d, "d", "e.json"))
	if err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(filepath.Join(d, "e.json")); err != nil || info.Mode().Perm() != fixture.Mode().Perm() {
		t.Errorf("restore remade d/e.json with %v (%v), where the fixture made d/d/e.json with %v", info.Mode().Perm(), err, fixture.Mode().Perm())
	}
	fixtureDir, err := os.Stat(filepath.Join(d, "d"))
	if err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(filepath.Join(d, "d", "d", "d", "d", "d")); err != nil || info.Mode().Perm() != fixtureDir.Mode().Perm() {
		t.Errorf("restore remade d/d/d/d/d/d with %v (%v), where the fixture made d/d with %v", info.Mode().Perm(), err, fixtureDir.Mode().Perm())
	}
}

// A step's leftover must not reach the next step's comparison.
func TestHostPathSite_EveryStepRestoresItsSite(t *testing.T) {
	t.Parallel()
	var bare hostPathSite
	if err := bare.claim(); err != nil {
		t.Fatalf("a fresh site refused its first measure: %v", err)
	}
	if err := bare.claim(); err == nil {
		t.Error("a site measured twice without a restore between was not refused")
	}
	bare.restore(t, nil)
	if err := bare.claim(); err != nil {
		t.Errorf("a restored site refused its next measure: %v", err)
	}
	if runtimeCannotLink(t) {
		t.Skip("symlinks unavailable")
	}
	site := newHostPathSite(t, absoluteStart)
	sep := string(filepath.Separator)
	var f hostPathFailures
	checkWriteLandsWhereTheLoaderReads(t, &f, writeFile(t), site, site.prefix+sep+"m"+sep+"n.json", "/m/n.json")
	if len(f.list) != 0 {
		t.Fatalf("the checks failed: %q", f.list)
	}
	if left := site.changes(t); len(left) != 0 {
		t.Errorf("the checks left %q", left)
	}
	site.restore(t, nil)
}

func hostPathChanges(before, after map[string]hostPathEntry) []string {
	var changed []string
	for p, e := range after {
		if b, ok := before[p]; !ok || b != e {
			changed = append(changed, p)
		}
	}
	for p := range before {
		if _, ok := after[p]; !ok {
			changed = append(changed, "-"+p)
		}
	}
	slices.Sort(changed)
	return changed
}

// hostPathSpellings returns every spelling of one to depth components, with prefix first. Each is
// concatenated, since filepath.Join would clean it.
func hostPathSpellings(prefix string, depth int) []string {
	sep := string(filepath.Separator)
	out := []string{prefix}
	frontier := []string{prefix}
	for range depth - 1 {
		var next []string
		for _, s := range frontier {
			for _, c := range hostPathComponents {
				next = append(next, s+sep+c)
			}
		}
		out = append(out, next...)
		frontier = next
	}
	return out
}

// diskRoot returns root as the resolver spells it.
func diskRoot(t *testing.T, root string) string {
	t.Helper()
	r, err := hostpath.Resolve(root)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// hostPathFailures collects a generated test's failures and reports the first ten.
type hostPathFailures struct {
	cases int
	list  []string
}

func (f *hostPathFailures) add(spelling, format string, args ...any) {
	f.list = append(f.list, spelling+": "+fmt.Sprintf(format, args...))
}

func (f *hostPathFailures) report(t *testing.T) {
	t.Helper()
	t.Logf("%d spellings, %d failures", f.cases, len(f.list))
	for i, msg := range f.list {
		if i == 10 {
			t.Errorf("... and %d more", len(f.list)-10)
			return
		}
		t.Error(msg)
	}
}

// writeFile is [WriteFile] under t's context.
func writeFile(t *testing.T) func(string, []byte) error {
	t.Helper()
	return func(path string, data []byte) error { return WriteFile(t.Context(), path, data) }
}

// checkWriteLandsWhereTheLoaderReads holds a write to typed to [hostpath.Resolve]: it succeeds exactly when
// the file the resolver names sits in a directory that exists, and it changes that file alone. It restores
// the site.
func checkWriteLandsWhereTheLoaderReads(t *testing.T, f *hostPathFailures, write func(string, []byte) error, site *hostPathSite, typed, shown string) {
	t.Helper()
	f.cases++
	want, rerr := hostpath.Resolve(typed)
	parentIsDir := false
	if rerr == nil {
		info, err := os.Stat(filepath.Dir(want))
		parentIsDir = err == nil && info.IsDir()
	}
	err := write(typed, []byte(targetPayload))
	changed := site.changes(t)
	defer site.restore(t, changed)
	if !parentIsDir {
		if err == nil {
			f.add(shown, "written, where the loader's resolver names no writable place (%v)", rerr)
		}
		if len(changed) != 0 {
			f.add(shown, "a refused write changed %q", changed)
		}
		return
	}
	if err != nil {
		f.add(shown, "refused (%v), where the loader reads %s", err, want)
		return
	}
	rel, rerr := filepath.Rel(site.disk, want)
	if rerr != nil {
		f.add(shown, "the loader reads %s, outside the fixture", want)
		return
	}
	if !slices.Equal(changed, []string{rel}) {
		f.add(shown, "changed %q, where the loader reads %s", changed, rel)
		return
	}
	if got, _ := os.ReadFile(want); !bytes.Equal(got, []byte(targetPayload)) {
		f.add(shown, "the file the loader reads holds %q", got)
	}
}

// Every spelling of up to two components is tried before each file name, 285 in all.
func TestWriteFile_LandsWhereTheLoaderReads(t *testing.T) {
	t.Parallel()
	if runtimeCannotLink(t) {
		t.Skip("symlinks unavailable")
	}
	for _, name := range hostPathFiles {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var f hostPathFailures
			site := newHostPathSite(t, absoluteStart)
			for _, rel := range hostPathSpellings("", 3) {
				typed := site.prefix + rel + string(filepath.Separator) + name
				checkWriteLandsWhereTheLoaderReads(t, &f, writeFile(t), site, typed, rel+"/"+name)
			}
			f.report(t)
		})
	}
}

// Every absolute spelling of up to two components is tried before each file name, 285 in all.
func TestSnapshotWriteFile_LandsWhereTheLoaderReads(t *testing.T) {
	t.Parallel()
	if runtimeCannotLink(t) {
		t.Skip("symlinks unavailable")
	}
	for _, name := range hostPathFiles {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var f hostPathFailures
			site := newHostPathSite(t, absoluteStart)
			for _, rel := range hostPathSpellings("", 3) {
				typed := site.prefix + rel + string(filepath.Separator) + name
				checkWriteLandsWhereTheLoaderReads(t, &f, snapshot.WriteFile, site, typed, rel+"/"+name)
			}
			f.report(t)
		})
	}
}

// hostPathPlace builds a fixture and returns its root and the prefix a generated spelling is appended to.
type hostPathPlace func(t *testing.T) (root, prefix string)

func absoluteStart(t *testing.T) (string, string) {
	t.Helper()
	return hostPathFixture(t)
}

// logicalStart enters the fixture's start through a link two levels below the root in the other branch, and
// spells every path relative to it. Two climbs reach the root from the link, and root/d from the start.
func logicalStart(t *testing.T) (string, string) {
	t.Helper()
	root, start := hostPathFixture(t)
	sep := string(filepath.Separator)
	lw := root + sep + "b1" + sep + "lw"
	if err := os.Symlink(start, lw); err != nil {
		t.Fatal(err)
	}
	t.Chdir(lw)
	return root, "."
}

// A ".." that climbs out of the working directory climbs from its logical spelling, as [filepath.Abs] does,
// and not from the directory the link reached.
func TestWriteFile_RelativeSpellingsLandWhereTheLoaderReads(t *testing.T) {
	if runtimeCannotLink(t) {
		t.Skip("symlinks unavailable")
	}
	sep := string(filepath.Separator)
	var f hostPathFailures
	site := newHostPathSite(t, logicalStart)
	for _, rel := range hostPathSpellings("", 3) {
		for _, name := range hostPathFiles {
			checkWriteLandsWhereTheLoaderReads(t, &f, writeFile(t), site, site.prefix+rel+sep+name, "."+rel+"/"+name)
		}
	}
	f.report(t)
}

// runtimeCannotLink reports whether this host refuses to create a symlink, as Windows does without developer
// mode.
func runtimeCannotLink(t *testing.T) bool {
	t.Helper()
	probe := filepath.Join(t.TempDir(), "probe")
	return os.Symlink(".", probe) != nil
}

// The link's target climbs out of a linked directory. The directory its text names is sealed, so a write
// staged there fails.
func TestWriteFile_StagesBesideTheFileALinkReaches(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip(noDirPermissionsOnWindows)
	}
	if os.Geteuid() == 0 {
		t.Skip("root ignores the write bit")
	}
	sep := string(filepath.Separator)
	dir := unsealedTempDir(t)
	if err := os.MkdirAll(filepath.Join(dir, "real", "deep", "x"), 0o750); err != nil {
		t.Fatal(err)
	}
	for name, target := range map[string]string{
		"link":   filepath.Join("real", "deep", "x"),
		"u.json": "link" + sep + ".." + sep + "t.json",
	} {
		if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
	}
	reached := filepath.Join(dir, "real", "deep", "t.json")
	if err := sealDir(dir); err != nil {
		t.Fatal(err)
	}
	if err := WriteFile(t.Context(), filepath.Join(dir, "u.json"), []byte(targetPayload)); err != nil {
		t.Fatalf("write through u.json: %v", err)
	}
	if got := expectPayload(reached); got != "" {
		t.Error(got)
	}
	assertNoDebris(t, filepath.Join(dir, "real", "deep"), reached, "x")
}

// /dev/fd/N stats as the regular file its descriptor holds, and a rename over it would leave the descriptor
// writing to a file no path reaches. The kernel climbs the target from /usr to the root.
func TestWriteFile_ALinkIntoDevThroughALinkedDotDotIsWrittenThrough(t *testing.T) {
	t.Parallel()
	if resolved, err := filepath.EvalSymlinks("/usr"); err != nil || resolved != "/usr" {
		t.Skip("/usr is not a directory directly under /")
	}
	f, spellings := heldDescriptor(t)
	fdPath := spellings[0]
	dir := t.TempDir()
	sep := string(filepath.Separator)
	if err := os.Symlink("/usr", filepath.Join(dir, "u")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	out := filepath.Join(dir, "out")
	if err := os.Symlink("u"+sep+".."+fdPath, out); err != nil {
		t.Fatal(err)
	}
	if err := WriteFile(t.Context(), out, []byte(targetPayload)); err != nil {
		t.Fatalf("WriteFile(t.Context(), %s -> u/..%s): %v", out, fdPath, err)
	}
	if got, _ := os.ReadFile(f.Name()); string(got) != earlierOutput+targetPayload {
		t.Errorf("the descriptor's file holds %q, want %q", got, earlierOutput+targetPayload)
	}
}

func TestReadFile_NamesThePathAsSpelled(t *testing.T) {
	t.Parallel()
	sep := string(filepath.Separator)
	typed := t.TempDir() + sep + "d" + sep + ".." + sep + "missing.yammm"
	if _, err := ReadFile(t.Context(), typed); err == nil || !strings.Contains(err.Error(), typed) {
		t.Errorf("ReadFile(t.Context(), %q) error %v does not name the path as typed", typed, err)
	}
	if _, err := open(typed); err == nil || !strings.Contains(err.Error(), typed) {
		t.Errorf("open(%q) error %v does not name the path as typed", typed, err)
	}
	// A directory opens and fails at its read, which names the path too.
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "d.json"), 0o750); err != nil {
		t.Fatal(err)
	}
	typedDir := dir + sep + "d" + sep + ".." + sep + "d.json"
	if _, err := ReadFile(t.Context(), typedDir); err == nil || !strings.Contains(err.Error(), typedDir) {
		t.Errorf("ReadFile(t.Context(), %q) error %v does not name the path as typed", typedDir, err)
	}
}

// encoding/json turns an invalid byte into U+FFFD.
func TestReadFile_QuotesAnOperandThatIsNotUTF8(t *testing.T) {
	t.Parallel()
	sep := string(filepath.Separator)
	typed := t.TempDir() + sep + "b\xff" + sep + ".." + sep + "missing.json"
	_, err := ReadFile(t.Context(), typed)
	if err == nil || !strings.Contains(err.Error(), strconv.Quote(typed)) || !utf8.ValidString(err.Error()) {
		t.Errorf("ReadFile(t.Context(), %q) error %q; want the operand quoted", typed, err)
	}
}

func TestReadFile_AllocatesTheFileOnce(t *testing.T) {
	raceskip.Skip(t)
	for _, size := range []int{1 << 20, 4 << 20} {
		path := filepath.Join(t.TempDir(), "data.json")
		if err := os.WriteFile(path, bytes.Repeat([]byte{'x'}, size), 0o600); err != nil {
			t.Fatal(err)
		}
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		data, err := ReadFile(t.Context(), path)
		runtime.ReadMemStats(&after)
		if err != nil || len(data) != size {
			t.Fatalf("ReadFile = %d bytes, %v; want %d", len(data), err, size)
		}
		if got := after.TotalAlloc - before.TotalAlloc; got > uint64(size)+uint64(size)/4 {
			t.Errorf("ReadFile of %d bytes allocated %d bytes; want one buffer of the file's size", size, got)
		}
	}
}

// A pipe's Size counts its unread bytes.
func TestRegularSize_ReportsNoSizeForAPipe(t *testing.T) {
	t.Parallel()

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	defer r.Close()
	defer w.Close()
	if _, err := w.Write([]byte("unread bytes")); err != nil {
		t.Fatalf("write: %v", err)
	}
	if got := regularSize(r); got != 0 {
		t.Errorf("regularSize(pipe) = %d, want 0", got)
	}
}
