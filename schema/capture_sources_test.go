package schema_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/loadopt"
	"github.com/simon-lentz/yammm/internal/yammmtest"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

func TestCaptureSources_KeepsAFailedLoadsSources(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	p := filepath.Join(dir, "bad.yammm")
	const content = "schema \"bad\"\n\ntype T {\n\tid String primary\n\tname Strin\n}\n"
	writeHostPathFile(t, p, content)

	var captured schema.Sources
	s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.Load(t.Context(), p, schema.WithModuleRoot(dir), loadopt.CaptureSources[schema.Option](&captured), schema.WithWarnings(warn))
	})
	if !s.IsZero() || (diagtest.Err(res) == nil) {
		t.Fatalf("the fixture loaded: schema %v, result %v", s, res)
	}
	var issue diag.Issue
	for is := range res.Issues() {
		if is.Code() == diag.E_UNKNOWN_TYPE && is.HasSpan() {
			issue = is
		}
	}
	if !issue.HasSpan() {
		t.Fatalf("no spanned E_UNKNOWN_TYPE in %v", issueCodes(res))
	}
	if captured.IsZero() {
		t.Fatal("the load captured no sources")
	}
	if got, ok := captured.Content(issue.Span()); !ok || string(got) != content {
		t.Errorf("the captured sources serve %q, %t for the failure's span; want the file's content", got, ok)
	}
}

func TestCaptureSources_AnUnreadableEntryLeavesThisLoadsEmptyRegistry(t *testing.T) {
	t.Parallel()

	rows := []struct {
		name  string
		entry func(t *testing.T, dir string) string
	}{
		{"a directory named as the entry", func(t *testing.T, dir string) string {
			t.Helper()
			p := filepath.Join(dir, "dir.yammm")
			if err := os.Mkdir(p, 0o750); err != nil {
				t.Fatal(err)
			}
			return p
		}},
		{"a missing entry", func(_ *testing.T, dir string) string {
			return filepath.Join(dir, "missing.yammm")
		}},
	}

	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			var captured schema.Sources
			captureOneSource(t, dir, &captured)

			s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
				return schema.Load(t.Context(), row.entry(t, dir), schema.WithModuleRoot(dir), loadopt.CaptureSources[schema.Option](&captured), schema.WithWarnings(warn))
			})
			if !s.IsZero() || !res.HasFatal() {
				t.Fatalf("the entry loaded: schema %v, result %v", s, res)
			}
			if captured.IsZero() {
				t.Fatal("the failed load captured no sources")
			}
			if ids := captured.SourceIDs(); len(ids) != 0 {
				t.Errorf("the failed load's capture holds %v; want an empty registry", ids)
			}
		})
	}
}

func TestCaptureSources_AnEmptySourcesMapLeavesThisLoadsEmptyRegistry(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	var captured schema.Sources
	captureOneSource(t, dir, &captured)

	s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{}, "main.yammm", loadopt.CaptureSources[schema.Option](&captured), schema.WithModuleRoot(dir), schema.WithWarnings(warn))
	})
	if !s.IsZero() || !res.HasFatal() {
		t.Fatalf("the empty map loaded: schema %v, result %v", s, res)
	}
	if captured.IsZero() {
		t.Fatal("the refused load captured no sources")
	}
	if ids := captured.SourceIDs(); len(ids) != 0 {
		t.Errorf("the refused load's capture holds %v; want an empty registry", ids)
	}
}

func TestCaptureSources_LoadStringCapturesTheString(t *testing.T) {
	t.Parallel()

	rows := []struct {
		name, source string
		loads        bool
	}{
		{"a string that loads", "schema \"main\"\n\ntype T {\n\tid String primary\n}\n", true},
		{"a string that fails to parse", "schema \"main\"\n\ntype T {\n", false},
	}
	want := yammmtest.Must(location.NewSourceID("string://main.yammm"))

	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()

			var captured schema.Sources
			s, err := schema.LoadString(t.Context(), row.source, "main.yammm", loadopt.CaptureSources[schema.Option](&captured))
			if loaded := !s.IsZero() && err == nil; loaded != row.loads {
				t.Fatalf("schema loaded: %t, result %v; want loaded %t", loaded, err, row.loads)
			}
			if captured.IsZero() {
				t.Fatal("the load captured no sources")
			}
			if ids := captured.SourceIDs(); len(ids) != 1 || ids[0] != want {
				t.Errorf("the capture holds %v; want %v alone", ids, want)
			}
			if got, ok := captured.ContentBySource(want); !ok || string(got) != row.source {
				t.Errorf("the capture serves %q, %t for the string; want its content", got, ok)
			}
		})
	}
}

// captureOneSource leaves a registry of one source in dst, so a later load through dst does not start from an
// empty one.
func captureOneSource(t *testing.T, dir string, dst *schema.Sources) {
	t.Helper()
	p := filepath.Join(dir, "ok.yammm")
	writeHostPathFile(t, p, "schema \"ok\"\n\ntype T {\n\tid String primary\n}\n")
	id, _, err := location.ResolveSourcePath(p)
	if err != nil {
		t.Fatal(err)
	}

	s, res := schema.Load(t.Context(), p, schema.WithModuleRoot(dir), loadopt.CaptureSources[schema.Option](dst))
	if s.IsZero() || res != nil {
		t.Fatalf("the fixture failed to load: %v", res)
	}
	if ids := dst.SourceIDs(); len(ids) != 1 || ids[0] != id {
		t.Fatalf("the fixture's capture holds %v; want %v alone", ids, id)
	}
}

func TestCaptureSources_NilCapturesNothing(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	p := filepath.Join(dir, "ok.yammm")
	writeHostPathFile(t, p, "schema \"ok\"\n\ntype T {\n\tid String primary\n}\n")

	s, err := schema.Load(t.Context(), p, schema.WithModuleRoot(dir), loadopt.CaptureSources[schema.Option]((*schema.Sources)(nil)))
	if s.IsZero() || err != nil {
		t.Fatalf("a load with CaptureSources(nil) failed: %v", err)
	}
}
