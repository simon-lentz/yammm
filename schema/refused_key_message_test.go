package schema_test

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/schema"
)

func TestLoadSourcesWithEntry_ARefusedKeyNamesItsPathOnce(t *testing.T) {
	t.Parallel()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "f"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for key, c := range map[string]struct{ spelling, base string }{
		"f/a.yammm":   {filepath.Join(root, "f", "a.yammm"), "a.yammm"},
		"b\xff.yammm": {strconv.Quote(filepath.Join(root, "b\xff.yammm")), `b\xff.yammm`},
	} {
		_, err := schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{
			key:       []byte("schema \"a\"\n"),
			"m.yammm": []byte("schema \"m\"\n"),
		}, "m.yammm", schema.WithModuleRoot(root))
		re, ok := errors.AsType[*diag.ResultError](err)
		if !ok {
			t.Fatalf("key %q: %v, want a *diag.ResultError", key, err)
		}
		for issue := range re.Result.Issues() {
			if n := strings.Count(issue.Message(), c.base); n != 1 || !strings.Contains(issue.Message(), c.spelling) {
				t.Errorf("key %q: %q names the key %d times; want %s once", key, issue.Message(), n, c.spelling)
			}
		}
	}
}

func TestLoad_ARefusedModuleRootIsNamedOnce(t *testing.T) {
	t.Parallel()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	entry := filepath.Join(dir, "main.yammm")
	if err := os.WriteFile(entry, []byte("schema \"m\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "afile")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for name, root := range map[string]string{
		"not valid UTF-8":      filepath.Join(dir, "r\xff"),
		"a regular file":       file,
		"under a regular file": filepath.Join(file, "sub"),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, err := schema.Load(t.Context(), entry, schema.WithModuleRoot(root))
			if err == nil {
				t.Fatal("the load took the root")
			}
			msg := err.Error()
			if n := strings.Count(msg, strconv.Quote(root)); n != 1 {
				t.Errorf("message %q names %q %d times, want once", msg, root, n)
			}
			base := strconv.Quote(filepath.Base(root))
			if strings.Count(msg, base[1:len(base)-1]) != 1 {
				t.Errorf("message %q spells the root a second way", msg)
			}
		})
	}
}
