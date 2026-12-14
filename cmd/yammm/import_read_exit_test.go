package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/cmd/yammm/internal/cli"
)

// An import that is a directory is the filesystem's refusal, exit 3. One that names no file is the schema's
// to correct, exit 1.
func TestValidate_AnImportTheFilesystemCannotReadExitsAsTheEntry(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		directory bool
		want      int
	}{
		"a directory":    {true, cli.ExitRuntime},
		"a missing file": {false, cli.ExitValidation},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			entry := filepath.Join(dir, "main.yammm")
			writeFixture(t, entry, "schema \"main\"\n\nimport \"./dep\" as d\n\ntype T {\n\tid String primary\n}\n")
			if c.directory {
				if err := os.Mkdir(filepath.Join(dir, "dep.yammm"), 0o750); err != nil {
					t.Fatal(err)
				}
			}
			if got := executeCmd(t, "validate", entry); got != c.want {
				t.Errorf("validate exited %d; want %d", got, c.want)
			}
		})
	}
}

func TestModuleRoot_ARootThatIsNotUTF8IsNamedOnce(t *testing.T) {
	code, _, stderr := runCLI(t, "validate", "--module-root", "r\xff", "testdata/valid.yammm")
	if code != cli.ExitUsage {
		t.Errorf("exit %d, want %d", code, cli.ExitUsage)
	}
	if n := strings.Count(stderr, `"r\xff"`); n != 1 {
		t.Errorf("stderr %q names the root %d times, want once", stderr, n)
	}
}
