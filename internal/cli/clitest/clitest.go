// Package clitest runs yammm command lines in the test's process and reads what they wrote. Standard error's
// own descriptor is the test process's, so a test of what shares that descriptor runs the built command.
package clitest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/cli"
	"github.com/simon-lentz/yammm/internal/cli/root"
)

// Version is the version the command lines run under.
const Version = "v0.0.0-test"

// Result is what one command line did.
type Result struct {
	Code   int
	Stdout string
	Stderr string
}

// Run runs the command line args, which holds no program name, under tb's context.
func Run(tb testing.TB, args ...string) Result {
	tb.Helper()
	return RunContext(tb.Context(), args...)
}

// RunContext runs the command line args under ctx.
func RunContext(ctx context.Context, args ...string) Result {
	var stdout, stderr bytes.Buffer
	code := root.Run(ctx, Version, args, &stdout, &stderr)
	return Result{Code: code, Stdout: stdout.String(), Stderr: stderr.String()}
}

// Issues returns the issues of the one JSON document a command line wrote to standard error under --json.
func (r Result) Issues(tb testing.TB) []Issue {
	tb.Helper()
	return Issues(tb, r.Stderr)
}

// Issues returns the issues of stderr, which must be exactly one diagnostic document.
func Issues(tb testing.TB, stderr string) []Issue {
	tb.Helper()
	var doc struct {
		Issues []Issue `json:"issues"`
	}
	dec := json.NewDecoder(bytes.NewReader([]byte(stderr)))
	require.NoError(tb, dec.Decode(&doc), "standard error is no JSON document:\n%s", stderr)
	var rest json.RawMessage
	if err := dec.Decode(&rest); !errors.Is(err, io.EOF) {
		require.Fail(tb, "standard error holds more than one JSON document", stderr)
	}
	return doc.Issues
}

// Issue is one issue of a diagnostic document.
type Issue struct {
	Severity   string    `json:"severity"`
	Code       string    `json:"code"`
	Message    string    `json:"message"`
	Hint       string    `json:"hint"`
	Span       *Span     `json:"span"`
	SourceName string    `json:"sourceName"`
	Path       string    `json:"path"`
	Related    []Related `json:"related"`
	Details    []Detail  `json:"details"`
}

// Related is one related entry of an [Issue].
type Related struct {
	Message    string `json:"message"`
	Span       *Span  `json:"span"`
	SourceName string `json:"sourceName"`
	Path       string `json:"path"`
}

// Span is a source span of a diagnostic document.
type Span struct {
	Source string   `json:"source"`
	Start  Position `json:"start"`
	End    Position `json:"end"`
}

// Position is one end of a [Span].
type Position struct {
	Line   int `json:"line"`
	Column int `json:"column"`
	Offset int `json:"offset"`
}

// Detail is one detail of an [Issue].
type Detail struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// Detail returns the value of i's detail key, or "" when i holds none.
func (i Issue) Detail(key string) string {
	for _, d := range i.Details {
		if d.Key == key {
			return d.Value
		}
	}
	return ""
}

// Codes returns each issue's code, in the document's order.
func Codes(issues []Issue) []string {
	codes := make([]string, 0, len(issues))
	for _, i := range issues {
		codes = append(codes, i.Code)
	}
	return codes
}

// WriteFile writes content to the file name in a new directory and returns its path.
func WriteFile(tb testing.TB, name, content string) string {
	tb.Helper()
	path := filepath.Join(tb.TempDir(), name)
	require.NoError(tb, os.WriteFile(path, []byte(content), 0o600))
	return path
}

// CopyFile copies the file src, under its own name, into a new directory and returns the copy's path.
func CopyFile(tb testing.TB, src string) string {
	tb.Helper()
	data, err := os.ReadFile(src)
	require.NoError(tb, err)
	return WriteFile(tb, filepath.Base(src), string(data))
}

// Save runs "snapshot save" with args and returns the path of the snapshot it wrote.
func Save(tb testing.TB, args ...string) string {
	tb.Helper()
	path := filepath.Join(tb.TempDir(), "saved.ys")
	r := Run(tb, append([]string{"snapshot", "save", "-o", path}, args...)...)
	require.Equal(tb, cli.ExitOK, r.Code, r.Stderr)
	return path
}
