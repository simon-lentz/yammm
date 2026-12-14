package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/location"
)

func writeDataFile(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "data.json")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// wantSourceID is the identity the loader mints for path.
func wantSourceID(t *testing.T, path string) location.SourceID {
	t.Helper()
	id, _, err := location.ResolveSourcePath(path)
	if err != nil {
		t.Fatalf("resolve %q: %v", path, err)
	}
	return id
}

// A data file gets the file-backed identity the schema loader gives, not a synthetic one.
func TestLoadAndParseJSON_MintsTheLoadersIdentity(t *testing.T) {
	t.Parallel()
	p := writeDataFile(t, `{"Anchor": [{"id": "a1"}]}`)

	parsed, res, err := LoadAndParseJSON(t.Context(), p)
	if err != nil {
		t.Fatalf("LoadAndParseJSON: %v", err)
	}
	if diagtest.Err(res) != nil {
		t.Fatalf("parse: %s", res)
	}

	want := wantSourceID(t, p)
	span := parsed["Anchor"].Elements[0].Provenance.Span()
	if span.Source != want {
		t.Errorf("span source %q, want %q", span.Source, want)
	}
	if !span.Source.IsFilePath() {
		t.Errorf("identity %q is not file-backed", span.Source)
	}
}

// A diagnostic and a snapshot must agree on which file they name.
func TestLoadAndParse_OneSpellingOfOneFileGivesOneIdentity(t *testing.T) {
	t.Parallel()
	p := writeDataFile(t, `{"Anchor": [{"id": "a1"}]}`)
	// A synthetic identity would keep this uncleaned spelling verbatim.
	dir := filepath.Dir(p)
	indirect := dir + "/../" + filepath.Base(dir) + "/data.json"

	first, _, err := LoadAndParseJSON(t.Context(), p)
	if err != nil {
		t.Fatalf("LoadAndParseJSON: %v", err)
	}
	second, _, err := LoadAndParseJSON(t.Context(), indirect)
	if err != nil {
		t.Fatalf("LoadAndParseJSON: %v", err)
	}

	a := first["Anchor"].Elements[0].Provenance.Span().Source
	b := second["Anchor"].Elements[0].Provenance.Span().Source
	if a != b {
		t.Errorf("two spellings gave two identities: %q and %q", a, b)
	}
}

func TestLoadAndParse_RefusesAPathThatNamesNoFile(t *testing.T) {
	t.Parallel()
	regular := writeDataFile(t, `{"Anchor": [{"id": "a1"}]}`)
	for name, path := range map[string]string{
		"empty path":                  "",
		"a path under a regular file": filepath.Join(regular, "inner.json"),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, _, err := LoadAndParseJSON(t.Context(), path)
			if err == nil || !strings.Contains(err.Error(), "read data file") {
				t.Errorf("LoadAndParseJSON(%q): %v, want the read's refusal", path, err)
			}
		})
	}
}

func TestLoadAndParse_ReadsAMissingFileThroughTheReadArm(t *testing.T) {
	t.Parallel()
	missing := filepath.Join(t.TempDir(), "nope", "data.json")

	_, _, err := LoadAndParseJSON(t.Context(), missing)
	if err == nil {
		t.Fatalf("LoadAndParseJSON accepted a missing file")
	}
	if !strings.Contains(err.Error(), "read data file") {
		t.Errorf("LoadAndParseJSON: %v, want the read arm", err)
	}
}

func TestLoadAndParseJSON_StopsAtACancelledContext(t *testing.T) {
	t.Parallel()
	p := writeDataFile(t, `{"Anchor": [{"id": "a1"}], "Other": []}`)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	parsed, res, err := LoadAndParseJSON(ctx, p)
	if err != nil {
		t.Fatalf("LoadAndParseJSON: %v", err)
	}
	if !res.HasFatal() || !res.HasCode(diag.E_CONTEXT_CANCELLED) {
		t.Errorf("a cancelled context drew %s, want a fatal E_CONTEXT_CANCELLED", res)
	}
	if len(parsed) != 0 {
		t.Errorf("a cancelled parse returned %d types, want none", len(parsed))
	}
}

// The kernel reads the file through two links, and its resolved form is past darwin's PATH_MAX, so it has no
// identity.
func TestLoadAndParseJSON_NamesARefusedPathOnce(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "darwin" {
		t.Skip("the PATH_MAX bound belongs to darwin's realpath(3)")
	}
	base := t.TempDir()
	chain := filepath.Join(slices.Repeat([]string{strings.Repeat("d", 200)}, 4)...)
	root, err := os.OpenRoot(base)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := root.MkdirAll(filepath.Join(chain, chain), 0o750); err != nil {
		t.Fatal(err)
	}
	for _, link := range []string{"hop", filepath.Join(chain, "hop")} {
		if err := root.Symlink(chain, link); err != nil {
			t.Fatal(err)
		}
	}
	if err := root.WriteFile(filepath.Join(chain, chain, "d.json"), []byte(`{"A": []}`), 0o600); err != nil {
		t.Fatal(err)
	}
	typed := filepath.Join(base, "hop", "hop", "d.json")
	if _, err := os.ReadFile(typed); err != nil {
		t.Fatalf("the kernel must read the file: %v", err)
	}
	_, _, err = LoadAndParseJSON(t.Context(), typed)
	if !errors.Is(err, syscall.ENAMETOOLONG) {
		t.Fatalf("LoadAndParseJSON(%q) = %v; want the speller's ENAMETOOLONG", typed, err)
	}
	if n := strings.Count(err.Error(), "d.json"); n != 1 {
		t.Errorf("the refusal names the operand %d times: %v", n, err)
	}
}
