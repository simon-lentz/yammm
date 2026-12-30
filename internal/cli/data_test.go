package cli_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/graph/snapshot"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/cli"
	"github.com/simon-lentz/yammm/internal/cli/clitest"
	"github.com/simon-lentz/yammm/internal/schematest"
	"github.com/simon-lentz/yammm/location"
)

// A diagnostic and a snapshot must agree on which file they name, however the operator spells it.
func TestAssembleGraph_AnInstanceNamesItsFileAsTheLoaderDoes(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "testdata/valid.yammm")
	path := clitest.WriteFile(t, "data.json", `{"Person": [{"id": "a", "name": "A"}]}`)
	want, _, err := location.ResolveSourcePath(path)
	require.NoError(t, err)
	require.True(t, want.IsFilePath())
	dir := filepath.Dir(path)
	for _, typed := range []string{path, dir + "/../" + filepath.Base(dir) + "/data.json"} {
		got := assemble(t.Context(), s, nil, typed)
		require.NoError(t, got.err)
		person, ok := s.Type("Person")
		require.True(t, ok)
		held, ok := got.graph.Snapshot().InstanceByKey(person.ID(), `["a"]`)
		require.True(t, ok, got.result)
		assert.Equal(t, want, held.Provenance().Span().Source, typed)
	}
}

func TestAssembleGraph_RefusesAPathItCannotRead(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "testdata/valid.yammm")
	for name, path := range map[string]string{
		"an empty path":               "",
		"a path under a regular file": filepath.Join(clitest.WriteFile(t, "data.json", "{}"), "inner.json"),
		"a missing file":              filepath.Join(t.TempDir(), "nope", "data.json"),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got := assemble(t.Context(), s, nil, path)
			require.ErrorContains(t, got.err, "read data file")
			assert.Zero(t, got.result.Len(), got.result)
		})
	}
}

// The kernel reads the file through two links, and its resolved form is past darwin's PATH_MAX, so it has no
// identity.
func TestAssembleGraph_NamesAFileWithNoIdentityOnce(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "darwin" {
		t.Skip("the PATH_MAX bound belongs to darwin's realpath(3)")
	}
	base := t.TempDir()
	chain := filepath.Join(slices.Repeat([]string{strings.Repeat("d", 200)}, 4)...)
	root, err := os.OpenRoot(base)
	require.NoError(t, err)
	defer root.Close()
	require.NoError(t, root.MkdirAll(filepath.Join(chain, chain), 0o750))
	for _, link := range []string{"hop", filepath.Join(chain, "hop")} {
		require.NoError(t, root.Symlink(chain, link))
	}
	require.NoError(t, root.WriteFile(filepath.Join(chain, chain, "d.json"), []byte(`{"A": []}`), 0o600))
	typed := filepath.Join(base, "hop", "hop", "d.json")
	_, err = os.ReadFile(typed)
	require.NoError(t, err, "the kernel must read the file")

	got := assemble(t.Context(), loadSchema(t, "testdata/valid.yammm"), nil, typed)
	require.ErrorIs(t, got.err, syscall.ENAMETOOLONG)
	assert.Equal(t, 1, strings.Count(got.err.Error(), "d.json"), got.err)
}

// No ending selects a format: text that is not JSON draws a parse failure, never a usage refusal.
func TestDataFile_IsReadAsJSONWhateverItsName(t *testing.T) {
	t.Parallel()
	const doc = `{"Person": [{"id": "a", "name": "A"}]}`
	for _, c := range []struct {
		name, content string
		code          int
		want          []string
	}{
		{"data", doc, cli.ExitOK, []string{}},
		{"data.txt", doc, cli.ExitOK, []string{}},
		{"data.csv", doc, cli.ExitOK, []string{}},
		{"table.csv", "id\na\n", cli.ExitValidation, []string{"E_DATA_PARSE"}},
		{"table.tsv", "id\ta\n", cli.ExitValidation, []string{"E_DATA_PARSE"}},
		{"list.json", `[{"id": "a"}]`, cli.ExitValidation, []string{"E_DATA_PARSE"}},
		{"saved.ys", `{"yammm_snapshot": {}, "types": []}`, cli.ExitValidation, []string{"E_INVALID_TYPE_TAG", "E_INVALID_TYPE_TAG"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := clitest.Run(t, "--json", "check", "testdata/valid.yammm", clitest.WriteFile(t, c.name, c.content))
			assert.Equal(t, c.code, r.Code, r.Stderr)
			assert.Equal(t, c.want, clitest.Codes(r.Issues(t)), r.Stderr)
		})
	}
}

// The type's array is empty, holds only refused elements, or follows an earlier file's refused elements.
func TestDataFile_ATypeIssueStandsAtTheRootOfTheFirstFileThatStatesTheType(t *testing.T) {
	t.Parallel()
	schematest.RequireNoModuleRoot(t)
	unknown := clitest.Issue{Severity: "error", Code: "E_INSTANCE_TYPE_NOT_FOUND", Message: `type "Nope" not found`}
	abstract := clitest.Issue{Severity: "error", Code: "E_ABSTRACT_TYPE", Message: `cannot instantiate abstract type "Base"`}
	for _, c := range []struct {
		name  string
		files []string // each file's content, in operand order
		want  clitest.Issue
	}{
		{"unknown type, every element refused", []string{`{"Nope":[{"id":"\ud800"}]}`}, unknown},
		{"unknown type, empty array", []string{`{"Nope":[]}`}, unknown},
		{"abstract type, every element refused", []string{`{"Base":[{"id":"\ud800"}]}`}, abstract},
		{"abstract type, empty array", []string{`{"Base":[]}`}, abstract},
		{"unknown type, the first file's elements refused", []string{`{"Nope":[{"id":"\ud800"}]}`, `{"Nope":[{"id":"x"}]}`}, unknown},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			schema := clitest.CopyFile(t, shadowedSchema)
			args := []string{"check", "--json", schema}
			for i, content := range c.files {
				data := filepath.Join(filepath.Dir(schema), fmt.Sprintf("data%d.json", i))
				require.NoError(t, os.WriteFile(data, []byte(content), 0o600))
				args = append(args, data)
			}
			first, err := location.SourceIDFromPath(args[3])
			require.NoError(t, err)
			c.want.Span = &clitest.Span{Source: first.String()}
			c.want.SourceName, c.want.Path = "data0.json", "$"

			var got []clitest.Issue
			for _, i := range clitest.Run(t, args...).Issues(t) {
				if i.Code == c.want.Code {
					got = append(got, i)
				}
			}
			assert.Equal(t, []clitest.Issue{c.want}, got)
		})
	}
}

func TestFailureIssues(t *testing.T) {
	t.Parallel()
	held := diagnostic.NewCollector(diagnostic.NoLimit)
	held.Collect(diagnostic.NewIssue(diagnostic.Error, instance.E_CONSTRAINT_FAIL, "first").Build())
	held.Collect(diagnostic.NewIssue(diagnostic.Fatal, snapshot.E_SNAPSHOT_MALFORMED, "second").Build())
	two := slices.Collect(held.Result().Issues())
	for _, c := range []struct {
		name string
		err  error
		want []diagnostic.Issue
	}{
		{"a nil error is the empty result", nil, nil},
		{"a ResultError is the result it holds", held.Err(), two},
		{"a wrapped ResultError is the result it holds", fmt.Errorf("call: %w", held.Err()), two},
		{"any other error is one Fatal E_INTERNAL", errors.New("x"), []diagnostic.Issue{diagnostic.NewIssue(diagnostic.Fatal, diagnostic.E_INTERNAL, "x").Build()}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got := cli.FailureIssues(c.err)
			assert.Equal(t, c.want, slices.Collect(got.Issues()))
			assert.False(t, got.LimitReached())
			assert.Zero(t, got.DroppedCount())
		})
	}
}

func TestLoadSnapshotFile_ARefusedDocumentHasNoHeader(t *testing.T) {
	t.Parallel()
	path := clitest.WriteFile(t, "a.ys", strings.Replace(readFile(t, "testdata/valid_snapshot.ys"), `"name":"Bob"`, `"name":"Rob"`, 1))
	_, header, err := cli.LoadSnapshotFile(t.Context(), path, loadSchema(t, "testdata/valid.yammm"))
	_, ok := errors.AsType[*diagnostic.ResultError](err)
	assert.True(t, ok, "%T: %v", err, err)
	assert.Nil(t, header)
}
