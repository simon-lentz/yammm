package snapshot_test

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/graph/snapshot"
	"github.com/simon-lentz/yammm/internal/cli"
	"github.com/simon-lentz/yammm/internal/cli/clitest"
)

const (
	validSchema = "../testdata/valid.yammm"
	peopleData  = "../testdata/data.json"
	// carolData adds one instance to those of peopleData.
	carolData     = "../testdata/data_carol.json"
	validSnapshot = "../testdata/valid_snapshot.ys"
	// hashAlgoSnapshot states a schema hash algorithm this build does not read.
	hashAlgoSnapshot = "../testdata/hash_algo_unsupported.ys"
	// overflowSnapshot draws more header issues than a reader keeps.
	overflowSnapshot = "../testdata/header_issues_overflow.ys"
)

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	return string(data)
}

// writeDir writes files, which maps a name to its content, into a new directory.
func writeDir(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600))
	}
	return dir
}

// replaceIn replaces each from in doc, which must hold one.
func replaceIn(t *testing.T, doc, from, to string) string {
	t.Helper()
	require.Contains(t, doc, from)
	return strings.ReplaceAll(doc, from, to)
}

// symlinkOrSkip makes link name target, and skips where Windows makes no link.
func symlinkOrSkip(t *testing.T, target, link string) {
	t.Helper()
	err := os.Symlink(target, link)
	if runtime.GOOS == "windows" && err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	require.NoError(t, err)
}

var integrityMember = regexp.MustCompile(`"integrity_hash":"([^"]*)"`)

// seal sets doc's integrity hash to the hash of doc with that member empty, as the reader computes it.
func seal(t *testing.T, doc string) string {
	t.Helper()
	require.Len(t, integrityMember.FindAllString(doc, -1), 1)
	const empty = `"integrity_hash":""`
	unsigned := integrityMember.ReplaceAllLiteralString(doc, empty)
	return strings.Replace(unsigned, empty, fmt.Sprintf(`"integrity_hash":"sha256:%x"`, sha256.Sum256([]byte(unsigned))), 1)
}

// sealedWith returns the path of a sealed copy of [validSnapshot] whose header also holds members.
func sealedWith(t *testing.T, members string) string {
	t.Helper()
	doc := replaceIn(t, readFile(t, validSnapshot), `"features":[]`, members+`,"features":[]`)
	return clitest.WriteFile(t, "sealed.ys", seal(t, doc))
}

// statFile reads the snapshot at path, which must verify.
func statFile(t *testing.T, path string) *snapshot.Info {
	t.Helper()
	info, err := snapshot.Stat(t.Context(), []byte(readFile(t, path)))
	require.NoError(t, err)
	return info
}

// assertRefusesFile checks that args draw one issue, code, in the file name, in text and under --json. before
// is what the rendered path has before name: a line break when the path is name alone.
func assertRefusesFile(t *testing.T, code, before, name string, args ...string) {
	t.Helper()
	text := clitest.Run(t, args...)
	assert.Equal(t, cli.ExitValidation, text.Code, "%v", args)
	assert.Contains(t, "\n"+text.Stderr, before+name+": error["+code+"]: ", "%v", args)

	doc := clitest.Run(t, append([]string{"--json"}, args...)...)
	assert.Equal(t, cli.ExitValidation, doc.Code, "%v", args)
	issues := doc.Issues(t)
	require.Equal(t, []string{code}, clitest.Codes(issues), "%v", args)
	require.NotNil(t, issues[0].Span, "%v", args)
	assert.True(t, strings.HasSuffix(issues[0].Span.Source, name), "%v: %s", args, issues[0].Span.Source)
}
