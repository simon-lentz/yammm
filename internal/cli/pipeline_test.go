package cli_test

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/internal/cli"
	"github.com/simon-lentz/yammm/internal/cli/clitest"
)

// A schema that does not load, a data file with a finding and a merged file that does not exist draw nothing
// beside the usage error.
func TestDataCommands_RefuseAUsageErrorBeforeAnyRead(t *testing.T) {
	t.Parallel()
	const invalid = "testdata/invalid.yammm"
	faulted := clitest.WriteFile(t, "faulted.json", `{"Person": [{"id": "a", "id": "b", "name": "A"}]}`)
	into := []string{"snapshot", "save", "--json", "--into", filepath.Join(t.TempDir(), "missing.ys"), invalid, "bad\xff.json"}
	tests := map[string][]string{"snapshot save --into": into}
	for name, args := range dataCommands(t, invalid, "bad\xff.json") {
		tests[name+", a path that is not UTF-8"] = args
	}
	for name, args := range dataCommands(t, "testdata/valid.yammm", faulted, "bad\xff.json") {
		tests[name+", a second path that is not UTF-8"] = args
	}
	for name, args := range dataCommands(t, "testdata/valid.yammm", faulted, "") {
		tests[name+", a second path that is empty"] = args
	}
	for name, args := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := clitest.Run(t, args...)
			assert.Equal(t, cli.ExitUsage, r.Code)
			assert.Equal(t, []string{"E_COMMAND_FAILED"}, clitest.Codes(r.Issues(t)), r.Stderr)
		})
	}
}

func TestDataCommands_KeepAFilesFindingsWhenALaterFileCannotBeRead(t *testing.T) {
	t.Parallel()
	faulted := clitest.WriteFile(t, "faulted.json", `{"Person": [{"id": "a", "id": "b", "name": "A"}]}`)
	for name, args := range dataCommands(t, "testdata/valid.yammm", faulted, filepath.Join(t.TempDir(), "missing.json")) {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := clitest.Run(t, args...)
			assert.Equal(t, cli.ExitRuntime, r.Code)
			assert.Equal(t, []string{"E_DATA_PARSE", "E_COMMAND_FAILED"}, clitest.Codes(r.Issues(t)), r.Stderr)
		})
	}
}

func TestDataCommands_RefuseTheFlagsOfAnotherFormat(t *testing.T) {
	t.Parallel()
	for name, args := range dataCommands(t, "testdata/valid.yammm", "testdata/data.json") {
		for _, flag := range []string{"--from=json", "--type=Person", "--type-column=kind"} {
			t.Run(name+" "+flag, func(t *testing.T) {
				t.Parallel()
				r := clitest.Run(t, append(slices.Clip(args), flag)...)
				assert.Equal(t, cli.ExitUsage, r.Code, r.Stderr)
			})
		}
	}
}

func TestDataCommands_HelpNamesNoOtherFormat(t *testing.T) {
	t.Parallel()
	for _, command := range []string{"check --help", "snapshot save --help", "--help"} {
		r := clitest.Run(t, strings.Fields(command)...)
		require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
		for _, word := range []string{"csv", "tsv", "--from", "--type", "--output-dir"} {
			assert.NotContains(t, strings.ToLower(r.Stdout), word, command)
		}
	}
}

func TestAssembleGraph_ACancelledReadReturnsTheBaseGraph(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "testdata/valid.yammm")
	base := graph.New(s)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	got := assemble(ctx, s, base, "testdata/data.json")
	require.NoError(t, got.err)
	assert.Same(t, base, got.graph)
	assert.Equal(t, 1, got.result.Len(), got.result)
	assert.Equal(t, 1, got.result.CodeCounts(diagnostic.Fatal)[diagnostic.E_CONTEXT_CANCELLED], got.result)
}

// Each run is cancelled at one context check of the read, the validation, the build or the graph's check.
func TestAssembleGraph_ACancellationDrawsOneIssue(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "testdata/teams.yammm")
	for _, c := range []struct {
		name  string
		files []string
		// roots are the counts of instances the cancelled runs leave in the graph.
		roots []int
	}{
		{"two files with refused instances", []string{
			`{"Team": [{"id": "t1", "name": "A"}], "Person": [{"id": "p1"}]}`,
			`{"Team": [{"id": "t2", "name": "B"}], "Person": [{"id": "p2"}]}`,
		}, []int{0, 1, 2}},
		{"three valid instances", []string{
			`{"Team": [{"id": "t1", "name": "A"}, {"id": "t2", "name": "B"}, {"id": "t3", "name": "C"}]}`,
		}, []int{0, 1, 2, 3}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			var paths []string
			for _, content := range c.files {
				paths = append(paths, clitest.WriteFile(t, "data.json", content))
			}
			seen := map[int]bool{}
			for at, run := range assembleCancelled(t, s, paths...) {
				assert.Equal(t, 1, run.result.CodeCounts(diagnostic.Fatal)[diagnostic.E_CONTEXT_CANCELLED], "check %d: %s", at+1, run.result)
				if run.graph != nil {
					seen[len(slices.Collect(run.graph.Snapshot().Instances()))] = true
				}
			}
			for _, n := range c.roots {
				assert.True(t, seen[n], "no run was cancelled after %d instances", n)
			}
			assert.Len(t, seen, len(c.roots))
		})
	}
}
