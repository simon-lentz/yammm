package lsp_test

import (
	"os"
	"path/filepath"
	"testing"

	lsp "github.com/simon-lentz/yammm/internal/lsp"
)

// ApplyDefaults makes a relative module root absolute against the working
// directory and cleans an absolute one, as the command line's --module-root
// does, a link or a regular file included: each analysis judges the root,
// never the start.
func TestConfigApplyDefaults_MakesARelativeRootAbsoluteAndJudgesNothing(t *testing.T) {
	t.Parallel()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	rows := []struct{ typed, want string }{
		{"lib", filepath.Join(wd, "lib")},
		{file, file},
		{filepath.Join(file, "missing"), filepath.Join(file, "missing")},
		{"", ""},
	}
	for _, row := range rows {
		cfg := lsp.Config{ModuleRoot: row.typed}
		cfg.ApplyDefaults()
		if cfg.ModuleRoot != row.want || cfg.Version != "dev" {
			t.Errorf("ApplyDefaults(%q) = (%q, %q), want (%q, \"dev\")", row.typed, cfg.ModuleRoot, cfg.Version, row.want)
		}
	}
}
