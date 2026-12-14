package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/cmd/yammm/internal/cli"
	"github.com/simon-lentz/yammm/internal/moduleroot"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/schema"
)

// A location renders relative to the module root ("bad.yammm:3:1") for every subcommand, whatever symlinks
// the typed path holds, and never as "." or an absolute path.
func TestDiagnosticsRoot_Relativizes(t *testing.T) {
	t.Parallel()

	// The only error is a missing primary key, at the type declaration on line 3.
	const badSchema = "schema \"bad\"\n\ntype Thing {\n\tname String\n}\n"

	t.Run("neo4j diff renders schema-load locations relative", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		path := filepath.Join(dir, "bad.yammm")
		if err := os.WriteFile(path, []byte(badSchema), 0o600); err != nil {
			t.Fatal(err)
		}

		code, stderr := executeCmdStderr(t, "neo4j", "diff", "--uri", "bolt://localhost:7687", path)
		if code != cli.ExitValidation {
			t.Errorf("exit code = %d, want %d", code, cli.ExitValidation)
		}
		if !strings.Contains(stderr, "bad.yammm:3") {
			t.Errorf("location should be root-relative, stderr:\n%s", stderr)
		}
		onDisk, err := yammmtest.DiskSpelling(dir)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(stderr, onDisk) {
			t.Errorf("location must not render absolute, stderr:\n%s", stderr)
		}
	})

	t.Run("gen with symlinked module root renders relative", func(t *testing.T) {
		t.Parallel()
		base := t.TempDir()
		real := filepath.Join(base, "real")
		if err := os.MkdirAll(real, 0o750); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(base, "ln")
		if err := os.Symlink("real", link); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		if err := os.WriteFile(filepath.Join(real, "bad.yammm"), []byte(badSchema), 0o600); err != nil {
			t.Fatal(err)
		}

		code, stderr := executeCmdStderr(t, "gen", "--to", "go", "--module-root", link, filepath.Join(link, "bad.yammm"))
		if code != cli.ExitValidation {
			t.Errorf("exit code = %d, want %d", code, cli.ExitValidation)
		}
		if !strings.Contains(stderr, "bad.yammm:3") {
			t.Errorf("location should be root-relative, stderr:\n%s", stderr)
		}
		onDisk, err := yammmtest.DiskSpelling(real)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(stderr, onDisk) {
			t.Errorf("location must not render absolute, stderr:\n%s", stderr)
		}
	})
}

// [schema.Schema.ModuleRoot] can report a synthetic root, and a scheme string is not a filesystem path.
func TestDiagRootFor_NeverReturnsASchemeString(t *testing.T) {
	t.Parallel()

	sources := map[string][]byte{
		"assets/main.yammm": []byte("schema \"main\"\n\ntype T {\n\tid String primary\n}\n"),
	}
	s, err := schema.LoadSourcesWithEntry(t.Context(), sources, "assets/main.yammm",
		schema.WithSyntheticRoot("embedded://app"), schema.WithSourcesOnly(true))
	if err != nil {
		t.Fatalf("synthetic load: %v", err)
	}
	if s.ModuleRoot() != "embedded://app" {
		t.Fatalf("fixture does not exercise the guard: ModuleRoot = %q", s.ModuleRoot())
	}

	entry := filepath.Join(t.TempDir(), "main.yammm")
	got := diagRootFor(s, "", entry)
	if strings.Contains(got, "://") {
		t.Errorf("diagRootFor = %q; a scheme string is not a path to relativize against", got)
	}
	if want := filepath.Dir(entry); !strings.HasPrefix(got, filepath.VolumeName(want)) || !filepath.IsAbs(got) {
		t.Errorf("diagRootFor = %q, want an absolute filesystem path", got)
	}
}

// A failed load returns no schema, so the renderer discovers the root itself and must find the loader's.
func TestDiagRootFor_DiscoversOnTheFailurePath(t *testing.T) {
	t.Parallel()
	yammmtest.RequireNoModuleRoot(t, moduleroot.Find)

	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, moduleroot.Marker), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(root, "sub")
	if err := os.MkdirAll(sub, 0o750); err != nil {
		t.Fatal(err)
	}
	onDisk, err := yammmtest.DiskSpelling(root)
	if err != nil {
		t.Fatal(err)
	}
	// The walk starts from the entry's directory when the entry is missing and when it does not parse.
	existing := filepath.Join(sub, "bad.yammm")
	if err := os.WriteFile(existing, []byte("not a schema\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, entry := range []string{filepath.Join(sub, "missing.yammm"), existing} {
		if got := diagRootFor(schema.Schema{}, "", entry); got != onDisk {
			t.Errorf("diagRootFor(%s) = %q, want the discovered root %q, not the entry directory", filepath.Base(entry), got, onDisk)
		}
	}
}

// A root typed through a link or in another case is returned as its directories list it.
func TestDiagRootFor_ResolvesAnExplicitRootOnTheFailurePath(t *testing.T) {
	t.Parallel()

	rows := []struct {
		name string
		// typed returns a spelling of real, which sits in base.
		typed func(t *testing.T, base string) string
	}{
		{
			name: "typed through a link",
			typed: func(t *testing.T, base string) string {
				t.Helper()
				link := filepath.Join(base, "ln")
				if err := os.Symlink("real", link); err != nil {
					t.Skipf("symlinks unavailable: %v", err)
				}
				return link
			},
		},
		{
			name: "typed in another case",
			typed: func(t *testing.T, base string) string {
				t.Helper()
				if !yammmtest.CaseFoldingFilesystem(t, base) {
					t.Skip("the filesystem is case-sensitive, so two spellings name two directories")
				}
				return filepath.Join(base, "REAL")
			},
		},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			base := t.TempDir()
			real := filepath.Join(base, "real")
			if err := os.Mkdir(real, 0o750); err != nil {
				t.Fatal(err)
			}
			typed := row.typed(t, base)

			got := diagRootFor(schema.Schema{}, typed, filepath.Join(typed, "bad.yammm"))
			onDisk, err := yammmtest.DiskSpelling(real)
			if err != nil {
				t.Fatal(err)
			}
			if got != onDisk {
				t.Errorf("diagRootFor(nil, %q, ...) = %q, want %q", typed, got, onDisk)
			}
		})
	}
}

// The resolver refuses "s.yammm/", and the fallback must not take the file itself for the root.
func TestDiagRootFor_ASchemaPathInDirectoryFormStartsFromTheFilesDirectory(t *testing.T) {
	t.Parallel()
	yammmtest.RequireNoModuleRoot(t, moduleroot.Find)

	dir := t.TempDir()
	file := filepath.Join(dir, "s.yammm")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	want, err := yammmtest.DiskSpelling(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := diagRootFor(schema.Schema{}, "", file+string(filepath.Separator)); got != want {
		t.Errorf("diagRootFor = %q, want %q", got, want)
	}
}
