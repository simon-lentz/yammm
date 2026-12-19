package lsp_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/cli"
	"github.com/simon-lentz/yammm/internal/cli/clitest"
)

// Each case ends before the server reads its input.
func TestLSP_ExitsBeforeTheSessionStarts(t *testing.T) {
	t.Parallel()
	r := clitest.Run(t, "lsp", "--version")
	assert.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Equal(t, "yammm version "+clitest.Version+"\n", r.Stdout)

	r = clitest.Run(t, "lsp", "--help")
	assert.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Contains(t, r.Stdout, "--log-level")

	for _, tt := range []struct {
		args []string
		code int
		says string
	}{
		{[]string{"--no-such-flag"}, cli.ExitUsage, "unknown flag: --no-such-flag"},
		{[]string{"operand"}, cli.ExitUsage, `unknown command "operand"`},
		{[]string{"--log-level", "verbose"}, cli.ExitUsage, `invalid --log-level "verbose": must be error, warn, info, debug or trace`},
		{[]string{"--debounce-delay", "soon"}, cli.ExitUsage, "--debounce-delay"},
		{[]string{"--json"}, cli.ExitUsage, "takes no --json"},
		{[]string{"--log-file", filepath.Join(t.TempDir(), "missing", "server.log")}, cli.ExitRuntime, "open log file"},
	} {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			t.Parallel()
			r := clitest.Run(t, append([]string{"lsp"}, tt.args...)...)
			assert.Equal(t, tt.code, r.Code)
			assert.Contains(t, r.Stderr, tt.says)
			assert.Empty(t, r.Stdout)
		})
	}
}

// The server reads os.Stdin to its end and closes os.Stdout, so the test swaps both and must not run in
// parallel.
func TestLSP_LogsTheProgramsVersion(t *testing.T) {
	serve := func(t *testing.T, args ...string) clitest.Result {
		t.Helper()
		null, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
		require.NoError(t, err)
		defer null.Close()
		stdin, stdout := os.Stdin, os.Stdout
		os.Stdin, os.Stdout = null, null
		defer func() { os.Stdin, os.Stdout = stdin, stdout }()
		return clitest.Run(t, append([]string{"lsp"}, args...)...)
	}
	const version = `"version":"` + clitest.Version + `"`

	r := serve(t)
	assert.Equal(t, cli.ExitOK, r.Code)
	assert.Contains(t, r.Stderr, version)

	path := clitest.WriteFile(t, "server.log", "existing\n")
	r = serve(t, "--log-file", path)
	assert.Equal(t, cli.ExitOK, r.Code)
	assert.Empty(t, r.Stderr)
	log, err := os.ReadFile(path)
	require.NoError(t, err)
	appended, kept := strings.CutPrefix(string(log), "existing\n")
	assert.True(t, kept, "the file's own text is gone:\n%s", log)
	assert.Contains(t, appended, version)
}
