package snapshot_test

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/graph/snapshot"
	"github.com/simon-lentz/yammm/internal/cli"
	"github.com/simon-lentz/yammm/internal/cli/clitest"
	"github.com/simon-lentz/yammm/internal/raceskip"
)

func TestUpdateMetadata_RefusesItsFlagsBeforeAnyRead(t *testing.T) {
	t.Parallel()
	path := clitest.CopyFile(t, validSnapshot)
	before := readFile(t, path)
	for _, c := range []struct {
		name string
		args []string
		want string
	}{
		{"no flag", []string{path}, "at least one --set or --unset is required"},
		{"a pair with no =", []string{"-s", "no_equals_sign", path}, `invalid metadata "no_equals_sign": expected key=value format`},
		{"an empty pair", []string{"--set", "", path}, `invalid metadata "": expected key=value format`},
		{"a key that is not UTF-8", []string{"--set", "k\xff=v", path}, `invalid metadata "k\xff=v": key is not valid UTF-8`},
		{"a value that is not UTF-8", []string{"--set", "k=\xff", path}, `invalid metadata "k=\xff": value is not valid UTF-8`},
		{"a repeated key", []string{"--set", "k=1", "--set", "k=1", path}, `metadata key "k" is given more than once`},
		{"an unset key that is not UTF-8", []string{"--unset", "k\xff", path}, `invalid --unset "k\xff": key is not valid UTF-8`},
		{"a second unset key that is not UTF-8", []string{"--unset", "ok", "--unset", "k\xff", path}, `invalid --unset "k\xff": key is not valid UTF-8`},
		{"a bad key beside no file", []string{"--unset", "k\xff", path + ".missing"}, `invalid --unset "k\xff": key is not valid UTF-8`},
		{"a key both set and unset", []string{"-s", "env=staging", "--unset", "env", path}, `--set and --unset both name "env"; pass one or the other`},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := clitest.Run(t, append([]string{"snapshot", "update-metadata"}, c.args...)...)
			assert.Equal(t, cli.ExitUsage, r.Code)
			assert.Empty(t, r.Stdout)
			assert.Equal(t, "error: "+c.want+"\n", r.Stderr)
			assert.Equal(t, before, readFile(t, path))
		})
	}
}

func TestUpdateMetadata_RewritesTheHeader(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, metadata string
		args           []string
		want           map[string]string
	}{
		{
			"sets and overrides", `{"phase":"extract"}`,
			[]string{"-s", "env=prod", "-s", "owner=simon", "-s", "phase=load"},
			map[string]string{"env": "prod", "owner": "simon", "phase": "load"},
		},
		{
			"unsets", `{"env":"prod","owner":"simon","phase":"extract"}`,
			[]string{"--unset", "env", "--unset", "owner"},
			map[string]string{"phase": "extract"},
		},
		{"sets a value as typed", `{}`, []string{"--set", "k=a\r\nb"}, map[string]string{"k": "a\r\nb"}},
		{"unsets the empty key", `{"":"x","keep":"1"}`, []string{"--unset", ""}, map[string]string{"keep": "1"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			path := sealedWith(t, `"metadata":`+c.metadata)
			r := clitest.Run(t, append(append([]string{"snapshot", "update-metadata"}, c.args...), path)...)
			assert.Equal(t, clitest.Result{Code: cli.ExitOK}, r)
			assert.Equal(t, c.want, statFile(t, path).Metadata)
		})
	}
}

// [snapshot.ReadHeader] refuses a header past [snapshot.MaxHeaderSize], and the command must not.
func TestUpdateMetadata_UpdatesAHeaderPastTheHeaderCap(t *testing.T) {
	t.Parallel()
	// The 16 MiB header is read on one goroutine, and the detector multiplies each byte.
	raceskip.Skip(t)
	want := map[string]string{"big": strings.Repeat("x", snapshot.MaxHeaderSize), "k": "v"}
	path := clitest.Save(t, "-m", "big="+want["big"], validSchema, peopleData)
	r := clitest.Run(t, "snapshot", "update-metadata", "-s", "k=v", path)
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	got := statFile(t, path).Metadata
	assert.True(t, maps.Equal(want, got), "metadata keys %v", slices.Sorted(maps.Keys(got)))
}

// The command checks the hash and the document's shape alone, so it updates a body info refuses.
func TestUpdateMetadata_UpdatesASealedBodyItDoesNotCheck(t *testing.T) {
	t.Parallel()
	path := clitest.WriteFile(t, "dup.ys", seal(t, replaceIn(t, readFile(t, validSnapshot), `"bob"`, `"alice"`)))
	require.Equal(t, cli.ExitValidation, clitest.Run(t, "snapshot", "info", path).Code)

	r := clitest.Run(t, "snapshot", "update-metadata", "-s", "k=v", path)
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	header, err := snapshot.ReadHeader(t.Context(), strings.NewReader(readFile(t, path)))
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"k": "v"}, header.Metadata)
}

// An update would seal an edited body under a fresh hash.
func TestUpdateMetadata_LeavesADocumentItRefuses(t *testing.T) {
	t.Parallel()
	valid := readFile(t, validSnapshot)
	for _, c := range []struct{ name, doc, code, message string }{
		{"not JSON", "not a yammm snapshot", "E_SNAPSHOT_MALFORMED", "expected JSON object"},
		{"text after the document", valid + "x", "E_SNAPSHOT_MALFORMED", ""},
		{"an edited body", replaceIn(t, valid, `"name":"Bob"`, `"name":"Rob"`), "E_SNAPSHOT_INTEGRITY_MISMATCH", ""},
		// A header-only read warns of the algorithm.
		{"an unsupported hash algorithm", readFile(t, hashAlgoSnapshot), "E_SNAPSHOT_UNSUPPORTED_HASH_ALGORITHM", ""},
		// The text rule is judged before the version, as [snapshot.UpdateMetadata] judges it.
		{
			"a lone surrogate in an unsupported version",
			replaceIn(t, replaceIn(t, valid, `"version":4`, `"version":3`), `"name":"Bob"`, `"name":"\ud800"`),
			"E_SNAPSHOT_MALFORMED", "the string at byte",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			path := clitest.WriteFile(t, "a.ys", c.doc)
			assertRefusesFile(t, c.code, "/", "a.ys", "snapshot", "update-metadata", "-s", "k=v", path)
			r := clitest.Run(t, "snapshot", "update-metadata", "-s", "k=v", path)
			assert.Contains(t, r.Stderr, "error["+c.code+"]: "+c.message)
			assert.Equal(t, c.doc, readFile(t, path))
		})
	}
}

// The file is named relative to the directory the command runs in.
func TestUpdateMetadata_NamesTheFileItRefuses(t *testing.T) {
	t.Chdir(writeDir(t, map[string]string{
		"bad.ys":      "{}",
		"tampered.ys": replaceIn(t, readFile(t, validSnapshot), `"name":"Bob"`, `"name":"Rob"`),
	}))
	assertRefusesFile(t, "E_SNAPSHOT_MALFORMED", "\n", "bad.ys", "snapshot", "update-metadata", "--set", "k=v", "bad.ys")
	assertRefusesFile(t, "E_SNAPSHOT_INTEGRITY_MISMATCH", "\n", "tampered.ys", "snapshot", "update-metadata", "--set", "k=v", "tampered.ys")
}

func TestUpdateMetadata_AFailedReadNamesThePathOnce(t *testing.T) {
	t.Parallel()
	missing := filepath.Join(t.TempDir(), "absent.ys")
	r := clitest.Run(t, "snapshot", "update-metadata", "--set", "k=v", missing)
	assert.Equal(t, cli.ExitRuntime, r.Code)
	assert.Contains(t, r.Stderr, "read snapshot file: ")
	assert.Equal(t, 1, strings.Count(r.Stderr, missing), r.Stderr)
}

func TestUpdateMetadata_AFailedWriteNamesThePathOnce(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a directory whose write bit holds")
	}
	path := clitest.CopyFile(t, validSnapshot)
	dir := filepath.Dir(path)
	require.NoError(t, os.Chmod(dir, 0o550))   //nolint:gosec // a directory the write must not be able to stage in
	t.Cleanup(func() { os.Chmod(dir, 0o750) }) //nolint:gosec // restores the directory for TempDir's removal
	r := clitest.Run(t, "snapshot", "update-metadata", "--set", "k=v", path)
	assert.Equal(t, cli.ExitRuntime, r.Code)
	assert.Contains(t, r.Stderr, "write snapshot file: ")
	assert.Equal(t, 1, strings.Count(r.Stderr, path), r.Stderr)
}

func TestUpdateMetadata_ACancelledRunIsOneCancellation(t *testing.T) {
	t.Parallel()
	path := clitest.CopyFile(t, validSnapshot)
	before := readFile(t, path)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	args := []string{"snapshot", "update-metadata", "-s", "k=v", path}
	assert.Equal(t, cli.ExitRuntime, clitest.RunContext(ctx, args...).Code)
	r := clitest.RunContext(ctx, append(args, "--json")...)
	assert.Equal(t, cli.ExitRuntime, r.Code)
	assert.Equal(t, []string{"E_CONTEXT_CANCELLED"}, clitest.Codes(r.Issues(t)))
	assert.Equal(t, before, readFile(t, path))
}
