package cli_test

import (
	"bytes"
	"io"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/graph/snapshot"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/instance/path"
	"github.com/simon-lentz/yammm/internal/cli"
	"github.com/simon-lentz/yammm/internal/cli/clitest"
	"github.com/simon-lentz/yammm/internal/cli/root"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

// hashAlgoSnapshot has an unrecognized hash algorithm alone: a header-only read draws a Warning, and any other
// read an Error.
const hashAlgoSnapshot = "testdata/hash_algo_unsupported.ys"

func warning(message string) diagnostic.Result {
	return oneIssue(diagnostic.Warning, schema.W_ANNOTATION_SHADOWED, message)
}

func refusal(message string) diagnostic.Result {
	return oneIssue(diagnostic.Error, instance.E_CONSTRAINT_FAIL, message)
}

func TestDiagnosticSink_TextIsWrittenOnceAsItArrives(t *testing.T) {
	t.Parallel()
	var out strings.Builder
	sink := cli.NewDiagnosticSink(&out, cli.FormatText, true, false)
	sink.Add(warning("first"))
	sink.Flush()
	const flushed = "warning[W_ANNOTATION_SHADOWED]: first\n"
	require.Equal(t, flushed, out.String())
	sink.Flush()
	sink.Add(refusal("second"), warning("third"))
	const all = flushed + "error[E_CONSTRAINT_FAIL]: second\nwarning[W_ANNOTATION_SHADOWED]: third\n"
	require.NoError(t, sink.Close(nil))
	assert.Equal(t, all, out.String())
	require.NoError(t, sink.Close(nil))
	assert.Equal(t, all, out.String())
}

func TestDiagnosticSink_JSONIsOneDocumentWrittenAtClose(t *testing.T) {
	t.Parallel()
	var out strings.Builder
	sink := cli.NewDiagnosticSink(&out, cli.FormatJSON, true, false)
	sink.Add(warning("early"))
	sink.Flush()
	require.Empty(t, out.String())
	sink.Add(refusal("late"))
	require.NoError(t, sink.Close(nil))
	document := out.String()
	assert.Equal(t, []clitest.Issue{
		{Severity: "error", Code: "E_CONSTRAINT_FAIL", Message: "late"},
		{Severity: "warning", Code: "W_ANNOTATION_SHADOWED", Message: "early"},
	}, clitest.Issues(t, document))
	require.NoError(t, sink.Close(nil))
	assert.Equal(t, document, out.String())
}

func TestDiagnosticSink_EmptyIsNoTextAndOneJSONDocument(t *testing.T) {
	t.Parallel()
	for format, want := range map[cli.OutputFormat]string{cli.FormatText: "", cli.FormatJSON: "{\"issues\":[]}\n"} {
		var out strings.Builder
		sink := cli.NewDiagnosticSink(&out, format, true, false)
		sink.Add(diagnostic.Result{})
		require.NoError(t, sink.Close(nil))
		assert.Equal(t, want, out.String())
	}
}

func TestDiagnosticSink_ResultMergesEveryPhase(t *testing.T) {
	t.Parallel()
	sink := cli.NewDiagnosticSink(io.Discard, cli.FormatText, true, false)
	assert.Zero(t, sink.Result().Len())
	sink.Add(refusal("early phase"))
	sink.Add(warning("late phase"))
	assert.Equal(t, 2, sink.Result().Len())
	assert.Equal(t, cli.ExitValidation, cli.ExitForResult(sink.Result()))
}

// A failure, or a bare signal whose code the added issues do not earn, joins the document as one
// E_COMMAND_FAILED. The returned error prints nothing beside the document.
func TestDiagnosticSink_TheDocumentStatesTheExitCode(t *testing.T) {
	t.Parallel()
	warned := clitest.Issue{Severity: "warning", Code: "W_ANNOTATION_SHADOWED", Message: "a warning"}
	refused := clitest.Issue{Severity: "error", Code: "E_CONSTRAINT_FAIL", Message: "bad value"}
	unread := clitest.Issue{Severity: "fatal", Code: "E_SNAPSHOT_IO", Message: "read failed"}
	failed := func(message string, code int) clitest.Issue {
		return clitest.Issue{Severity: "error", Code: "E_COMMAND_FAILED", Message: message, Details: []clitest.Detail{
			{Key: "exit_code", Value: strconv.Itoa(code)},
		}}
	}
	for _, c := range []struct {
		name    string
		results []diagnostic.Result
		err     error
		code    int
		want    []clitest.Issue
	}{
		{
			"a failure beside a warning",
			[]diagnostic.Result{warning("a warning")},
			cli.Usagef("--to xml is not a target"),
			cli.ExitUsage,
			[]clitest.Issue{failed("--to xml is not a target", cli.ExitUsage), warned},
		},
		{
			"a reason beside a warning",
			[]diagnostic.Result{warning("a warning")},
			cli.ExitBecause(cli.ExitValidation, "2 of 3 entries failed"),
			cli.ExitValidation,
			[]clitest.Issue{failed("2 of 3 entries failed", cli.ExitValidation), warned},
		},
		{"no reason", nil, cli.Exit(cli.ExitRuntime), cli.ExitRuntime, []clitest.Issue{failed("runtime error", cli.ExitRuntime)}},
		{
			"an Error earns it",
			[]diagnostic.Result{refusal("bad value")},
			cli.ExitBecause(cli.ExitValidation, "unstated"),
			cli.ExitValidation,
			[]clitest.Issue{refused},
		},
		{
			"a Fatal earns it",
			[]diagnostic.Result{oneIssue(diagnostic.Fatal, snapshot.E_SNAPSHOT_IO, "read failed")},
			cli.Exit(cli.ExitRuntime),
			cli.ExitRuntime,
			[]clitest.Issue{unread},
		},
		{
			"an Error before a warning earns it",
			[]diagnostic.Result{refusal("bad value"), warning("a warning")},
			cli.Exit(cli.ExitValidation),
			cli.ExitValidation,
			[]clitest.Issue{refused, warned},
		},
		{
			"an Error earns another code",
			[]diagnostic.Result{refusal("bad value")},
			cli.ExitBecause(cli.ExitRuntime, "2 index(es) could not be verified"),
			cli.ExitRuntime,
			[]clitest.Issue{failed("2 index(es) could not be verified", cli.ExitRuntime), refused},
		},
		{"a success", nil, cli.ExitBecause(cli.ExitOK, "unstated"), cli.ExitOK, []clitest.Issue{}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			var out, reported strings.Builder
			sink := cli.NewDiagnosticSink(&out, cli.FormatJSON, true, false)
			sink.Add(c.results...)
			err := sink.Close(c.err)
			assert.Equal(t, c.code, cli.ExitForError(err))
			cli.ReportError(&reported, err)
			assert.Empty(t, reported.String())
			assert.Equal(t, c.want, clitest.Issues(t, out.String()))
		})
	}
}

// The program prints the failure Close returns, so under text the sink does not print it too.
func TestDiagnosticSink_TextCloseReturnsTheFailureUnprinted(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		err  error
		want string // what the program prints for it
	}{
		{cli.Runtimef("open data.json: no such file"), "error: open data.json: no such file\n"},
		{cli.ExitBecause(cli.ExitValidation, "2 of 3 entries failed"), ""},
	} {
		var out, reported strings.Builder
		err := cli.NewDiagnosticSink(&out, cli.FormatText, true, false).Close(c.err)
		assert.Same(t, c.err, err)
		assert.Empty(t, out.String())
		cli.ReportError(&reported, err)
		assert.Equal(t, c.want, reported.String())
	}
}

func TestDiagnosticSink_AFailedDocumentWriteExitsRuntime(t *testing.T) {
	t.Parallel()
	for _, err := range []error{nil, cli.Exit(cli.ExitValidation)} {
		sink := cli.NewDiagnosticSink(failingWriter{}, cli.FormatJSON, true, false)
		assert.Equal(t, cli.ExitRuntime, cli.ExitForError(sink.Close(err)), "%v", err)
	}
}

func TestDiagnosticSink_AddAfterClosePanics(t *testing.T) {
	t.Parallel()
	sink := cli.NewDiagnosticSink(io.Discard, cli.FormatJSON, true, false)
	require.NoError(t, sink.Close(nil))
	assert.Panics(t, func() { sink.Add(warning("too late")) })
}

// fixedSource answers every span with one file's content.
type fixedSource string

func (f fixedSource) Content(location.Span) ([]byte, bool) { return []byte(f), true }

// Excerpts and colour render only as text on a terminal, so the sink is told it has one.
func TestDiagnosticSink_ATerminalShowsExcerptsAndColour(t *testing.T) {
	t.Parallel()
	source, err := location.NewSourceID("thing.yammm")
	require.NoError(t, err)
	c := diagnostic.NewCollector(diagnostic.NoLimit)
	c.Collect(diagnostic.NewIssue(diagnostic.Error, schema.E_SYNTAX, "unexpected token").WithSpan(location.Span{
		Source: source, Start: location.Position{Line: 2, Column: 1}, End: location.Position{Line: 2, Column: 5},
	}).Build())
	for _, noColor := range []bool{false, true} {
		var out strings.Builder
		sink := cli.NewDiagnosticSink(&out, cli.FormatText, noColor, true)
		sink.SetSource(fixedSource("schema \"a\"\ntype Thing {\n"), "")
		sink.Add(c.Result())
		require.NoError(t, sink.Close(nil))
		assert.Contains(t, out.String(), "type Thing {")
		assert.Equal(t, !noColor, strings.Contains(out.String(), "\x1b["), "--no-color %v: %q", noColor, out.String())
	}
}

// A revalidation finding stands at its instance's stored provenance, not in the .ys file the read names.
func TestDiagnosticSink_ASnapshotReadKeepsAFindingAtItsInstance(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s, err := schema.LoadString(ctx, "schema \"p\"\ntype Person {\n id String primary\n age Integer[0, 150]\n}\n", "p.yammm")
	require.NoError(t, err)
	vi, err := instance.NewValidator(s).ValidateOne(ctx, "Person", instance.RawInstance{
		Properties: map[string]any{"id": "p", "age": int64(30)},
		Provenance: instance.NewProvenance("people.json", path.Root.Key("Person").Index(0), location.Span{}),
	})
	require.NoError(t, err)
	g := graph.New(s)
	require.NoError(t, g.Add(ctx, vi))
	doc, err := snapshot.Marshal(ctx, g.Snapshot())
	require.NoError(t, err)
	data := bytes.Replace(doc, []byte(`"age":30`), []byte(`"age":200`), 1)

	var out strings.Builder
	sink := cli.NewDiagnosticSink(&out, cli.FormatText, true, false)
	err = snapshot.Verify(ctx, data, s, snapshot.WithIntegrityCheck(false), sink.SnapshotWarnings(), snapshot.WithRevalidation(diagnostic.Warning))
	require.NoError(t, sink.AddSnapshotRead(filepath.Join(t.TempDir(), "snap.ys"), err))
	found := slices.Collect(sink.Result().Issues())
	require.Len(t, found, 1)
	assert.False(t, found[0].HasSpan())
	assert.Equal(t, "people.json", found[0].SourceName())
	assert.Equal(t, "$.Person[0].age", found[0].Path())
	require.NoError(t, sink.Close(nil))
	assert.Contains(t, out.String(), "people.json $.Person[0].age")
	assert.NotContains(t, out.String(), "snap.ys")
}

// An I/O failure, a cancellation, an internal fault and an issue that names its own source are no fact of the
// file and stay unplaced.
func TestPlaceIn_PlacesOnlyAFileFactWithNoSpan(t *testing.T) {
	t.Parallel()
	ys := filepath.Join(t.TempDir(), "x.ys")
	id, err := location.SourceIDFromPath(ys)
	require.NoError(t, err)
	other, err := location.NewSourceID("other")
	require.NoError(t, err)
	fact := diagnostic.NewIssue(diagnostic.Error, snapshot.E_SNAPSHOT_MALFORMED, "file fact")
	for _, c := range []struct {
		name  string
		issue *diagnostic.IssueBuilder
		at    location.SourceID // the source the issue is placed at, zero for an issue that stays as it is
	}{
		{"a file fact", fact, id},
		{"an issue at a path that names no source", diagnostic.NewIssue(diagnostic.Warning, instance.E_CONSTRAINT_FAIL, "unsourced").WithPath("", "$.age"), id},
		{"an issue with a span", diagnostic.NewIssue(diagnostic.Error, snapshot.E_SNAPSHOT_MALFORMED, "spanned").WithSpan(location.Span{
			Source: other, Start: location.Position{Line: 3, Column: 1}, End: location.Position{Line: 3, Column: 2},
		}), location.SourceID{}},
		{"an issue that names its source", diagnostic.NewIssue(diagnostic.Warning, instance.E_CONSTRAINT_FAIL, "sourced").WithPath("people.json", "$.Person[0].age"), location.SourceID{}},
		{"an I/O failure", diagnostic.NewIssue(diagnostic.Error, snapshot.E_SNAPSHOT_IO, "x"), location.SourceID{}},
		{"a cancellation", diagnostic.NewIssue(diagnostic.Error, diagnostic.E_CONTEXT_CANCELLED, "x"), location.SourceID{}},
		{"an internal fault", diagnostic.NewIssue(diagnostic.Error, diagnostic.E_INTERNAL, "x"), location.SourceID{}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			issue := c.issue.Build()
			in := diagnostic.NewCollector(diagnostic.NoLimit)
			in.Collect(issue)
			want := issue
			if !c.at.IsZero() {
				want = diagnostic.FromIssue(issue).WithSpan(location.Span{Source: c.at}).Build()
			}
			assert.Equal(t, []diagnostic.Issue{want}, slices.Collect(cli.PlaceIn(ys, in.Result()).Issues()))
		})
	}
}

func TestPlaceIn_QuotesAPathWithNoIdentity(t *testing.T) {
	t.Parallel()
	const unnamed = "bad\xff.ys"
	_, err := location.SourceIDFromPath(unnamed)
	require.Error(t, err)
	placed := slices.Collect(cli.PlaceIn(unnamed, oneIssue(diagnostic.Error, snapshot.E_SNAPSHOT_MALFORMED, "file fact")).Issues())
	require.Len(t, placed, 1)
	assert.Equal(t, location.Span{Source: cli.SourceOf(unnamed)}, placed[0].Span())
	assert.Equal(t, `"bad\xff.ys"`, placed[0].Span().Source.String())
}

// Under --json, standard error is one document whatever the command does: two fail a reader that parses one,
// and an empty stream reads the same for a clean run and a process that died.
func TestJSON_StandardErrorIsOneDocument(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing")
	corrupt := clitest.WriteFile(t, "corrupt.ys", `{"yammm_snapshot":{`)
	broken := clitest.WriteFile(t, "broken.yammm", "schema \"b\"\ntype A {\n\tid String primary\n\tname\n}\n")
	// update-metadata rewrites its operand in place.
	hashAlgoCopy, validCopy := clitest.CopyFile(t, hashAlgoSnapshot), clitest.CopyFile(t, "testdata/valid_snapshot.ys")
	const data, good, bad = " testdata/data.json", " testdata/annotation_shadowed_good.json", " testdata/annotation_shadowed_bad.json"
	for _, c := range []struct {
		name, command string
		code          int
		want          []string // the document's codes
	}{
		{"validate, clean", "validate testdata/valid.yammm", cli.ExitOK, []string{}},
		{"validate, unreadable schema", "validate " + missing, cli.ExitRuntime, []string{"E_LOAD_IO_FAILURE"}},
		{"validate, invalid schema", "validate testdata/invalid.yammm", cli.ExitValidation, []string{"E_UNKNOWN_TYPE"}},
		{"fmt -l, clean", "fmt -l testdata/valid.yammm", cli.ExitOK, []string{}},
		{"fmt, unreadable path", "fmt " + missing, cli.ExitRuntime, []string{"E_COMMAND_FAILED"}},
		{"fmt, syntax error", "fmt -l " + broken, cli.ExitValidation, []string{"E_SYNTAX"}},
		{"check, clean", "check testdata/valid.yammm" + data, cli.ExitOK, []string{}},
		{"check, unreadable schema", "check " + missing + data, cli.ExitRuntime, []string{"E_LOAD_IO_FAILURE"}},
		{"check, unreadable data", "check " + shadowedSchema + " " + missing, cli.ExitRuntime, []string{"W_ANNOTATION_SHADOWED", "E_COMMAND_FAILED"}},
		{"check, validation errors", "check " + shadowedSchema + bad, cli.ExitValidation, []string{"W_ANNOTATION_SHADOWED", "E_CONSTRAINT_FAIL"}},
		{"check, wrong arity", "check " + shadowedSchema, cli.ExitUsage, []string{"E_COMMAND_FAILED"}},
		{"gen, unreadable schema", "gen --to go " + missing, cli.ExitRuntime, []string{"E_LOAD_IO_FAILURE"}},
		{"gen, unsupported target", "gen --to rust " + shadowedSchema, cli.ExitUsage, []string{"E_COMMAND_FAILED"}},
		{"gen --to cypher, unreadable schema", "gen --to cypher " + missing, cli.ExitRuntime, []string{"E_LOAD_IO_FAILURE"}},
		{"gen --to cypher, unrecognized edition", "gen --to cypher --edition bogus " + shadowedSchema, cli.ExitUsage, []string{"E_COMMAND_FAILED"}},
		{"gen --to cypher, invalid label prefix", "gen --to cypher --prefix 1bad- testdata/valid.yammm", cli.ExitValidation, []string{"E_NEO4J_INVALID_IDENTIFIER"}},
		{"snapshot save, written", "snapshot save -o " + filepath.Join(dir, "made.ys") + " " + shadowedSchema + good, cli.ExitOK, []string{"W_ANNOTATION_SHADOWED"}},
		{"snapshot save, a path that is not .ys", "snapshot save -o " + filepath.Join(dir, "made.snap") + " " + shadowedSchema + good, cli.ExitOK, []string{"W_ANNOTATION_SHADOWED", "W_SNAPSHOT_PATH_EXTENSION"}},
		{"snapshot save, unwritable output", "snapshot save -o " + filepath.Join(missing, "x.ys") + " " + shadowedSchema + good, cli.ExitRuntime, []string{"W_ANNOTATION_SHADOWED", "E_COMMAND_FAILED"}},
		{"snapshot save, unreadable schema", "snapshot save -o " + missing + " " + missing + data, cli.ExitRuntime, []string{"E_LOAD_IO_FAILURE"}},
		{"snapshot save, a data file that is not JSON", "snapshot save -o " + missing + " " + shadowedSchema + " " + shadowedSchema, cli.ExitValidation, []string{"E_DATA_PARSE", "W_ANNOTATION_SHADOWED"}},
		{"snapshot save, validation errors", "snapshot save -o " + missing + " " + shadowedSchema + bad, cli.ExitValidation, []string{"W_ANNOTATION_SHADOWED", "E_CONSTRAINT_FAIL"}},
		{"snapshot save, no destination", "snapshot save " + shadowedSchema + data, cli.ExitUsage, []string{"E_COMMAND_FAILED"}},
		{"snapshot info, unreadable file", "snapshot info " + missing, cli.ExitRuntime, []string{"E_COMMAND_FAILED"}},
		{"snapshot info, corrupt file", "snapshot info " + corrupt, cli.ExitValidation, []string{"E_SNAPSHOT_MALFORMED"}},
		{"snapshot info, header-only warning", "snapshot info --header-only " + hashAlgoSnapshot, cli.ExitOK, []string{"E_SNAPSHOT_UNSUPPORTED_HASH_ALGORITHM"}},
		{"snapshot info, unreadable directory", "snapshot info --dir " + missing, cli.ExitRuntime, []string{"E_SNAPSHOT_IO"}},
		{"snapshot info, no argument", "snapshot info", cli.ExitUsage, []string{"E_COMMAND_FAILED"}},
		{"snapshot verify, unreadable schema", "snapshot verify " + missing + " " + corrupt, cli.ExitRuntime, []string{"E_LOAD_IO_FAILURE"}},
		{"snapshot verify, corrupt snapshot", "snapshot verify " + shadowedSchema + " " + corrupt, cli.ExitValidation, []string{"W_ANNOTATION_SHADOWED", "E_SNAPSHOT_MALFORMED"}},
		{"snapshot update-metadata, written", "snapshot update-metadata -s a=b " + validCopy, cli.ExitOK, []string{}},
		{"snapshot update-metadata, unreadable file", "snapshot update-metadata -s a=b " + missing, cli.ExitRuntime, []string{"E_COMMAND_FAILED"}},
		{"snapshot update-metadata, no operation", "snapshot update-metadata " + corrupt, cli.ExitUsage, []string{"E_COMMAND_FAILED"}},
		{"snapshot update-metadata, unsupported algorithm", "snapshot update-metadata -s a=b " + hashAlgoCopy, cli.ExitValidation, []string{"E_SNAPSHOT_UNSUPPORTED_HASH_ALGORITHM"}},
		{"neo4j diff, no --uri", "neo4j diff " + shadowedSchema, cli.ExitUsage, []string{"E_COMMAND_FAILED"}},
		{"neo4j diff, unreachable server", "neo4j diff --uri bolt://127.0.0.1:1 " + shadowedSchema, cli.ExitRuntime, []string{"W_ANNOTATION_SHADOWED", "E_COMMAND_FAILED"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := clitest.Run(t, append([]string{"--json"}, strings.Fields(c.command)...)...)
			assert.Equal(t, c.code, r.Code)
			assert.ElementsMatch(t, c.want, clitest.Codes(r.Issues(t)), r.Stderr)
		})
	}
}

// A hook that reads any output as a finding must stay quiet.
func TestText_ASuccessPrintsNothing(t *testing.T) {
	t.Parallel()
	const valid, data = "testdata/valid.yammm", "testdata/data.json"
	for name, args := range map[string][]string{
		"validate":                 {"validate", valid},
		"check":                    {"check", valid, data},
		"fmt -l -w":                {"fmt", "-l", "-w", clitest.CopyFile(t, valid)},
		"snapshot save":            {"snapshot", "save", "-o", filepath.Join(t.TempDir(), "made.ys"), valid, data},
		"snapshot save --into":     {"snapshot", "save", "--into", clitest.Save(t, valid, data), valid, "testdata/data_carol.json"},
		"snapshot update-metadata": {"snapshot", "update-metadata", "-s", "a=b", clitest.CopyFile(t, "testdata/valid_snapshot.ys")},
		"gen -o":                   {"gen", "--to", "md", "-o", filepath.Join(t.TempDir(), "doc.md"), valid},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, clitest.Result{Code: cli.ExitOK}, clitest.Run(t, args...))
		})
	}
}

// A terminal carries both streams, so the warning must come above the payload. One buffer holds both, since
// captured apart the two orders look the same.
func TestDiagnosticSink_FlushPutsDiagnosticsBeforeThePayload(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ command, diagnostic, payload string }{
		{"snapshot info --header-only " + hashAlgoSnapshot, "warning[E_SNAPSHOT_UNSUPPORTED_HASH_ALGORITHM]", "Snapshot: test"},
		{"gen --to cypher testdata/annotation_shadowed_indexed.yammm", "warning[W_ANNOTATION_SHADOWED]", "CREATE CONSTRAINT"},
		{"gen --to md " + shadowedSchema, "warning[W_ANNOTATION_SHADOWED]", "# Schema"},
	} {
		t.Run(c.command, func(t *testing.T) {
			t.Parallel()
			var out bytes.Buffer
			code := root.Run(t.Context(), clitest.Version, strings.Fields(c.command), &out, &out)
			assert.Equal(t, cli.ExitOK, code)
			before, after, found := strings.Cut(out.String(), c.diagnostic)
			assert.True(t, found, out.String())
			assert.NotContains(t, before, c.payload)
			assert.Contains(t, after, c.payload)
		})
	}
}
