//go:build !darwin && !windows

package hostpath

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

// A path that stat reaches through links can resolve to a form longer than
// PATH_MAX, which filepath.EvalSymlinks refuses. Resolve's refusal names the
// typed path once, with the cause, and each speller's error under it names
// the path it spelled, never the resolved form: the typed path itself, a
// dangling link's directory, and a link target's.
func TestResolve_NamesAPathPastPathMaxOnce(t *testing.T) {
	t.Parallel()
	// base/hop and chain/hop each name the relative chain below them, so
	// base/hop/hop resolves to base/chain/chain, past Linux's PATH_MAX of 4096,
	// while each link's target is under it.
	base := diskSpelling(t, t.TempDir())
	chain := filepath.Join(slices.Repeat([]string{strings.Repeat("d", 200)}, 11)...)
	root, err := os.OpenRoot(base)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := root.MkdirAll(filepath.Join(chain, chain), 0o750); err != nil {
		t.Fatal(err)
	}
	links := map[string]string{
		"hop":                                chain,
		filepath.Join(chain, "hop"):          chain,
		filepath.Join(chain, chain, "inner"): "nothing",
		"dl":                                 "hop/hop/../m.yammm",
	}
	for link, target := range links {
		if err := root.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
	}
	hop := filepath.Join(base, "hop", "hop")
	if info, err := os.Stat(hop); err != nil || !info.IsDir() {
		t.Fatalf("stat(%q) through the links = %v, %v; want a directory", hop, info, err)
	}

	tooLong := syscall.ENAMETOOLONG.Error()
	for typed, want := range map[string]string{
		hop:                         "resolve " + hop + ": " + tooLong,
		filepath.Join(hop, "inner"): "resolve " + filepath.Join(hop, "inner") + ": spell the link's directory: evalsymlinks " + hop + ": " + tooLong,
		filepath.Join(base, "dl"):   "resolve " + filepath.Join(base, "dl") + `: link target "hop/hop/../m.yammm": evalsymlinks ` + hop + "/..: " + tooLong,
	} {
		_, err := Resolve(typed)
		if !errors.Is(err, syscall.ENAMETOOLONG) {
			t.Errorf("Resolve(%q) = %v; want ENAMETOOLONG", typed, err)
			continue
		}
		if err.Error() != want {
			t.Errorf("Resolve's error = %q, want %q", err, want)
		}
	}
}
