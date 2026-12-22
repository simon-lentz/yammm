package cli_test

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/internal/cli"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/schema"
)

// shadowedSchema loads clean with one W_ANNOTATION_SHADOWED.
const shadowedSchema = "testdata/annotation_shadowed.yammm"

func loadSchema(t *testing.T, path string) schema.Schema {
	t.Helper()
	s, err := schema.Load(t.Context(), path)
	require.NoError(t, err)
	return s
}

// oneIssue returns the result that holds one issue alone.
func oneIssue(severity diagnostic.Severity, code diagnostic.Code, message string) diagnostic.Result {
	c := diagnostic.NewCollector(diagnostic.NoLimit)
	c.Collect(diagnostic.NewIssue(severity, code, message).Build())
	return c.Result()
}

// diagnose runs run under [cli.WithDiagnostics], as a command with the streams stdout and stderr.
func diagnose(ctx context.Context, stdout, stderr io.Writer, asJSON bool, run func(*cobra.Command, []string, *cli.DiagnosticSink) error) error {
	cmd := &cobra.Command{Use: "c"}
	cmd.Flags().Bool("json", asJSON, "")
	cmd.Flags().Bool("no-color", true, "")
	cmd.SetOut(stdout)
	cmd.SetErr(stderr)
	cmd.SetContext(ctx)
	return cli.WithDiagnostics(run)(cmd, nil) //nolint:contextcheck // cmd holds ctx
}

// assembly is what one [cli.AssembleGraph] call returned and diagnosed.
type assembly struct {
	graph  *graph.Graph
	result diagnostic.Result
	err    error
}

func assemble(ctx context.Context, s schema.Schema, base *graph.Graph, paths ...string) assembly {
	cmd := &cobra.Command{}
	cmd.SetContext(ctx)
	sink := cli.NewDiagnosticSink(io.Discard, cli.FormatText, true, false)
	g, err := cli.AssembleGraph(cmd, sink, s, paths, base) //nolint:contextcheck // cmd holds ctx
	return assembly{graph: g, result: sink.Result(), err: err}
}

// assembleCancelled assembles paths once for each context check a whole run makes, cancelled at that check.
func assembleCancelled(t *testing.T, s schema.Schema, paths ...string) []assembly {
	t.Helper()
	var whole assembly
	checks := yammmtest.CountChecks(t.Context(), func(ctx context.Context) { whole = assemble(ctx, s, nil, paths...) })
	require.NoError(t, whole.err)
	require.False(t, whole.result.HasCode(diagnostic.E_CONTEXT_CANCELLED), whole.result)
	require.Positive(t, checks)
	runs := make([]assembly, checks)
	for i := range runs {
		runs[i] = assemble(yammmtest.NewCheckContext(t.Context(), int64(i)+1), s, nil, paths...)
		require.NoError(t, runs[i].err)
	}
	return runs
}

// dataCommands returns, by its name, the arguments of each command that reads data, under --json.
func dataCommands(t *testing.T, schemaPath string, dataPaths ...string) map[string][]string {
	t.Helper()
	out := filepath.Join(t.TempDir(), "out.ys")
	return map[string][]string{
		"check":         append([]string{"check", "--json", schemaPath}, dataPaths...),
		"snapshot save": append([]string{"snapshot", "save", "--json", "-o", out, schemaPath}, dataPaths...),
	}
}

const (
	sep     = string(filepath.Separator)
	payload = "payload\n"
	seed    = "old\n"
)

// entry is one entry of a directory tree: its type, and a regular file's content or a link's target.
type entry struct {
	Type fs.FileMode
	Body string
}

// tree returns every entry under root by its slash-separated path from root.
func tree(t *testing.T, root string) map[string]entry {
	t.Helper()
	entries := make(map[string]entry)
	require.NoError(t, filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		e := entry{Type: d.Type()}
		switch {
		case e.Type&fs.ModeSymlink != 0:
			e.Body, err = os.Readlink(p)
		case e.Type.IsRegular():
			var content []byte
			content, err = os.ReadFile(p)
			e.Body = string(content)
		}
		entries[filepath.ToSlash(rel)] = e
		return err
	}))
	return entries
}

// plant writes each file, holding [seed] at its mode, and each link under dir.
func plant(t *testing.T, dir string, files map[string]fs.FileMode, links map[string]string) {
	t.Helper()
	for name, mode := range files {
		path := filepath.Join(dir, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o750))
		require.NoError(t, os.WriteFile(path, []byte(seed), 0o600))
		require.NoError(t, os.Chmod(path, mode))
	}
	for name, target := range links {
		path := filepath.Join(dir, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o750))
		symlink(t, target, path)
	}
}

// symlink makes link name target. It skips where Windows withholds the privilege to make a link.
func symlink(t *testing.T, target, link string) {
	t.Helper()
	const privilegeNotHeld = syscall.Errno(1314)
	err := os.Symlink(target, link)
	if runtime.GOOS == "windows" && errors.Is(err, privilegeNotHeld) {
		t.Skipf("symlinks unavailable: %v", err)
	}
	require.NoError(t, err)
}

// linkedDir makes dir/real/deep/x and a link dir/link to it, so dir/link/.. is dir on the text and
// dir/real/deep to a Unix kernel.
func linkedDir(t *testing.T, dir string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "real", "deep", "x"), 0o750))
	symlink(t, filepath.Join("real", "deep", "x"), filepath.Join(dir, "link"))
}

// seal makes dir refuse new entries until the test ends.
func seal(t *testing.T, dir string) {
	t.Helper()
	require.NoError(t, os.Chmod(dir, 0o550))                      //nolint:gosec // a directory the test must not be able to write
	t.Cleanup(func() { assert.NoError(t, os.Chmod(dir, 0o750)) }) //nolint:gosec // so the directory can be removed
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(path)
	require.NoError(t, err)
	return string(content)
}

func absPath(t *testing.T, path string) string {
	t.Helper()
	abs, err := filepath.Abs(path)
	require.NoError(t, err)
	return abs
}
