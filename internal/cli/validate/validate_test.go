package validate_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/cli"
	"github.com/simon-lentz/yammm/internal/cli/clitest"
)

// An import that is a directory is the filesystem's refusal. One that names no file is the schema's to correct.
func TestValidate_AnImportItCannotReadExitsAsTheEntry(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]int{"a directory": cli.ExitRuntime, "a missing file": cli.ExitValidation} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			entry := clitest.WriteFile(t, "main.yammm", "schema \"main\"\n\nimport \"./dep\" as d\n\ntype T {\n\tid String primary\n}\n")
			if want == cli.ExitRuntime {
				require.NoError(t, os.Mkdir(filepath.Join(filepath.Dir(entry), "dep.yammm"), 0o750))
			}
			r := clitest.Run(t, "validate", entry)
			assert.Equal(t, want, r.Code, r.Stderr)
		})
	}
}

func TestValidate_PrintsEveryLoadWarning(t *testing.T) {
	t.Parallel()
	var base, doc strings.Builder
	for i := range 130 {
		fmt.Fprintf(&base, "    p%03d Timestamp @writeOnce\n", i)
		fmt.Fprintf(&doc, "    p%03d Timestamp\n", i)
	}
	r := clitest.Run(t, "validate", clitest.WriteFile(t, "many.yammm",
		"schema \"many\"\n\nabstract type Base {\n    id String primary\n"+base.String()+"}\n\ntype Doc extends Base {\n"+doc.String()+"}\n"))
	assert.Equal(t, cli.ExitOK, r.Code)
	assert.Equal(t, 130, strings.Count(r.Stderr, "warning[W_ANNOTATION_SHADOWED]"))
	assert.NotContains(t, r.Stderr, "dropped at an issue limit")
}
