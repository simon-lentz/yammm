package schema_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/schema"
)

// TestLoad_AnImportIsReadAsTheEntryIsRead holds an import's failed read to the
// class an entry's takes. A path that names nothing is the schema's to
// correct, an Error E_IMPORT_RESOLVE; a file the filesystem cannot read is the
// filesystem's, a Fatal E_LOAD_IO_FAILURE at the declaration, as the entry's
// failed read is.
func TestLoad_AnImportIsReadAsTheEntryIsRead(t *testing.T) {
	t.Parallel()
	rows := []struct {
		name     string
		setup    func(t *testing.T, dir string)
		code     diag.Code
		severity diag.Severity
	}{
		{"a missing file", func(*testing.T, string) {}, diag.E_IMPORT_RESOLVE, diag.Error},
		{"a path under a regular file", func(t *testing.T, dir string) {
			t.Helper()
			writeHostPathFile(t, filepath.Join(dir, "sub"), "x")
		}, diag.E_IMPORT_RESOLVE, diag.Error},
		{"a directory", func(t *testing.T, dir string) {
			t.Helper()
			if err := os.MkdirAll(filepath.Join(dir, "sub", "dep.yammm"), 0o750); err != nil {
				t.Fatal(err)
			}
		}, diag.E_LOAD_IO_FAILURE, diag.Fatal},
		{"a file the process may not read", func(t *testing.T, dir string) {
			t.Helper()
			if runtime.GOOS == "windows" || os.Geteuid() == 0 {
				t.Skip("the host lets this process read a file of mode 0")
			}
			p := filepath.Join(dir, "sub", "dep.yammm")
			writeHostPathFile(t, p, sandboxedZone)
			if err := os.Chmod(p, 0); err != nil {
				t.Fatal(err)
			}
		}, diag.E_LOAD_IO_FAILURE, diag.Fatal},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			entry := filepath.Join(dir, "main.yammm")
			writeHostPathFile(t, entry, importerOf("main", [2]string{"./sub/dep", "Zone"}))
			row.setup(t, dir)
			s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
				return schema.Load(t.Context(), entry, schema.WithWarnings(warn))
			})
			if !s.IsZero() {
				t.Fatal("the import loaded")
			}
			wantCounts(t, res, map[diag.Code]int{row.code: 1})
			for issue := range res.Issues() {
				if issue.Severity() != row.severity || issue.Span().Start.Line != 3 {
					t.Errorf("got %v at line %d; want %v at the declaration, line 3", issue.Severity(), issue.Span().Start.Line, row.severity)
				}
			}
		})
	}
}

// TestLoad_AnImportSpelledOtherThanTheDiskIsRefused holds an import to the
// spelling the disk holds. On a case-insensitive filesystem "./Common" finds
// common.yammm, and a load that took it would key one file under two names;
// it is refused at its declaration, naming the disk's spelling.
func TestLoad_AnImportSpelledOtherThanTheDiskIsRefused(t *testing.T) {
	t.Parallel()
	probe := t.TempDir()
	writeHostPathFile(t, filepath.Join(probe, "x.yammm"), "")
	if _, err := os.Stat(filepath.Join(probe, "X.yammm")); err != nil {
		t.Skip("the filesystem is case-sensitive, so no other spelling finds a file")
	}
	for name, c := range map[string]struct{ path, typed, disk string }{
		"a file":      {"./Common", "Common.yammm", "common.yammm"},
		"a directory": {"./Lib/common", "Lib", "lib"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			writeHostPathFile(t, filepath.Join(dir, "common.yammm"), sandboxedZone)
			writeHostPathFile(t, filepath.Join(dir, "lib", "common.yammm"), sandboxedZone)
			entry := filepath.Join(dir, "main.yammm")
			writeHostPathFile(t, entry, importerOf("main", [2]string{"./common", "Zone"}, [2]string{c.path, "Zone"}))
			s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
				return schema.Load(t.Context(), entry, schema.WithWarnings(warn))
			})
			if !s.IsZero() {
				t.Fatalf("import %q loaded", c.path)
			}
			wantCounts(t, res, map[diag.Code]int{diag.E_IMPORT_RESOLVE: 1})
			want := `spells "` + c.typed + `", which the disk spells "` + c.disk + `"`
			for issue := range res.Issues() {
				if issue.Span().Start.Line != 4 || !strings.Contains(issue.Message(), want) {
					t.Errorf("got %q at line %d; want %s at line 4", issue.Message(), issue.Span().Start.Line, want)
				}
			}
		})
	}
}

// TestLoad_AnImportIsJudgedOnTheElementsItSpells holds the spelling rule to the
// import's own text, with or without a module root: an importer reached through
// another spelling of its directory imports as the disk spells the import; a
// load with no root that binds an in-memory source through a file on disk is
// refused; an element that differs in case and normalization at once is named
// by the disk's spelling.
func TestLoad_AnImportIsJudgedOnTheElementsItSpells(t *testing.T) {
	t.Parallel()
	probe := t.TempDir()
	writeHostPathFile(t, filepath.Join(probe, "x.yammm"), "")
	if _, err := os.Stat(filepath.Join(probe, "X.yammm")); err != nil {
		t.Skip("the filesystem is case-sensitive, so no other spelling finds a file")
	}
	t.Run("the importer's directory spelled otherwise", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeHostPathFile(t, filepath.Join(dir, "sub", "dep.yammm"), sandboxedZone)
		writeHostPathFile(t, filepath.Join(dir, "sub", "main.yammm"), importerOf("main", [2]string{"./dep", "Zone"}))
		s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
			return schema.Load(t.Context(), filepath.Join(dir, "SUB", "main.yammm"), schema.WithModuleRoot(dir), schema.WithWarnings(warn))
		})
		if s.IsZero() || res.Len() != 0 {
			t.Fatalf("drew %v; the import spells only dep, as the disk does", issueCodes(res))
		}
	})
	t.Run("no module root", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeHostPathFile(t, filepath.Join(dir, "common.yammm"), sandboxedZone)
		entry := filepath.Join(dir, "main.yammm")
		sources := map[string][]byte{
			entry:                              []byte(importerOf("main", [2]string{"./Common", "Zone"})),
			filepath.Join(dir, "common.yammm"): []byte(sandboxedZone),
		}
		s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
			return schema.LoadSourcesWithEntry(t.Context(), sources, entry, schema.WithWarnings(warn))
		})
		if !s.IsZero() {
			t.Fatal(`import "./Common" loaded`)
		}
		wantCounts(t, res, map[diag.Code]int{diag.E_IMPORT_RESOLVE: 1})
		for issue := range res.Issues() {
			if want := `spells "Common.yammm", which the disk spells "common.yammm"`; !strings.Contains(issue.Message(), want) {
				t.Errorf("got %q; want %s", issue.Message(), want)
			}
		}
	})
	// A name that folds alike is printed escaped, so the Kelvin sign does not
	// read as K. x/text folds a Cherokee letter to the other case, where
	// CaseFolding.txt folds both to the capital.
	// A decoy is a name beside the file that does not match the typed spelling
	// caselessly, and sorts before the file.
	for _, row := range []struct{ name, disk, typed, decoy string }{
		{"full case folding, SS", "\u00df", "SS", ""},
		{"full case folding, ff", "\ufb00", "ff", ""},
		{"the Kelvin sign", "\u212a", "k", ""},
		{"Cherokee, the capital on disk", "\u13a0", "\uab70", ""},
		{"Cherokee, the small letter on disk", "\uab70", "\u13a0", ""},
		{"iota beside a mark that comes first", "\u03af", "\u038a", "\u0301\u03b9"},
		{"a canonical twin, decomposed before folding", "\u03ac", "\u1f71", ""},
	} {
		disk, typed, decoy := row.disk, row.typed, row.decoy
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			writeHostPathFile(t, filepath.Join(dir, disk+".yammm"), sandboxedZone)
			if decoy != "" {
				writeHostPathFile(t, filepath.Join(dir, decoy+".yammm"), sandboxedZone)
			}
			if _, err := os.Stat(filepath.Join(dir, typed+".yammm")); err != nil {
				t.Skip("the filesystem does not find the file under this spelling")
			}
			entry := filepath.Join(dir, "main.yammm")
			writeHostPathFile(t, entry, importerOf("main", [2]string{"./" + typed, "Zone"}))
			_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
				return schema.Load(t.Context(), entry, schema.WithWarnings(warn))
			})
			wantCounts(t, res, map[diag.Code]int{diag.E_IMPORT_RESOLVE: 1})
			for issue := range res.Issues() {
				want := "spells " + strconv.QuoteToASCII(typed+".yammm") + ", which the disk spells " + strconv.QuoteToASCII(disk+".yammm")
				if !strings.Contains(issue.Message(), want) {
					t.Errorf("got %q; want %s", issue.Message(), want)
				}
			}
		})
	}
	t.Run("normalization alone", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		disk := "cafe\u0301.yammm" // decomposed
		writeHostPathFile(t, filepath.Join(dir, disk), sandboxedZone)
		if _, err := os.Stat(filepath.Join(dir, "caf\u00e9.yammm")); err != nil {
			t.Skip("the filesystem tells the normalization forms apart")
		}
		entry := filepath.Join(dir, "main.yammm")
		writeHostPathFile(t, entry, importerOf("main", [2]string{"./caf\u00e9", "Zone"}))
		_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
			return schema.Load(t.Context(), entry, schema.WithWarnings(warn))
		})
		wantCounts(t, res, map[diag.Code]int{diag.E_IMPORT_RESOLVE: 1})
		for issue := range res.Issues() {
			if want := `spells "caf\u00e9.yammm", which the disk spells "cafe\u0301.yammm"`; !strings.Contains(issue.Message(), want) {
				t.Errorf("got %q; want %s", issue.Message(), want)
			}
		}
	})
	t.Run("case and normalization at once", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		disk := "Ét.yammm" // upper case, decomposed
		writeHostPathFile(t, filepath.Join(dir, disk), sandboxedZone)
		if _, err := os.Stat(filepath.Join(dir, "ét.yammm")); err != nil {
			t.Skip("the filesystem tells the spellings apart")
		}
		entry := filepath.Join(dir, "main.yammm")
		writeHostPathFile(t, entry, importerOf("main", [2]string{"./ét", "Zone"}))
		_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
			return schema.Load(t.Context(), entry, schema.WithWarnings(warn))
		})
		wantCounts(t, res, map[diag.Code]int{diag.E_IMPORT_RESOLVE: 1})
		for issue := range res.Issues() {
			if want := "which the disk spells " + strconv.QuoteToASCII(disk); !strings.Contains(issue.Message(), want) {
				t.Errorf("got %q; want %s", issue.Message(), want)
			}
		}
	})
}
