package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/simon-lentz/yammm/internal/clicode"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/yammmtest"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/instance/path"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/snapshot"
)

func warningResult(message string) diag.Result {
	c := diag.NewCollector(diag.NoLimit)
	c.Collect(diag.NewIssue(diag.Warning, schema.W_ANNOTATION_SHADOWED, message).Build())
	return c.Result()
}

func fatalIOResult() diag.Result {
	c := diag.NewCollector(diag.NoLimit)
	c.Collect(diag.NewIssue(diag.Fatal, snapshot.E_SNAPSHOT_IO, "read failed").Build())
	return c.Result()
}

func errorResult(message string) diag.Result {
	c := diag.NewCollector(diag.NoLimit)
	c.Collect(diag.NewIssue(diag.Error, instance.E_CONSTRAINT_FAIL, message).Build())
	return c.Result()
}

func TestDiagnosticSink_RendersEveryAddedResult(t *testing.T) {
	t.Parallel()

	var out strings.Builder
	sink := NewDiagnosticSink(&out, FormatText, true, false)
	sink.Add(warningResult("first"))
	sink.Add(errorResult("second"), warningResult("third"))
	_ = sink.Close(nil)

	for _, want := range []string{"first", "second", "third"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("rendered output is missing %q; got:\n%s", want, out.String())
		}
	}
}

func TestDiagnosticSink_CloseIsIdempotent(t *testing.T) {
	t.Parallel()

	var out strings.Builder
	sink := NewDiagnosticSink(&out, FormatJSON, true, false)
	sink.Add(errorResult("only once"))

	_ = sink.Close(nil)
	first := out.String()
	_ = sink.Close(nil)
	_ = sink.Close(nil)

	if out.String() != first {
		t.Errorf("a second Close wrote more:\nfirst:\n%s\nafter:\n%s", first, out.String())
	}
	assertOneJSONDocument(t, first)
}

// One document per phase would be several, and a JSON reader accepts none of them.
func TestDiagnosticSink_RendersOneJSONDocument(t *testing.T) {
	t.Parallel()

	var out strings.Builder
	sink := NewDiagnosticSink(&out, FormatJSON, true, false)
	sink.Add(warningResult("load phase"))
	sink.Add(errorResult("data phase"))
	_ = sink.Close(nil)

	doc := assertOneJSONDocument(t, out.String())
	for _, want := range []string{"load phase", "data phase"} {
		if !strings.Contains(doc, want) {
			t.Errorf("the one document is missing %q; got:\n%s", want, doc)
		}
	}
}

func TestDiagnosticSink_EmptyRendersNothingAsTextAndOneDocumentAsJSON(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		format OutputFormat
		want   string
	}{
		{FormatText, ""},
		{FormatJSON, "{\"issues\":[]}\n"},
	} {
		t.Run(string(c.format), func(t *testing.T) {
			t.Parallel()
			var out strings.Builder
			sink := NewDiagnosticSink(&out, c.format, true, false)
			sink.Add(diag.Result{})
			_ = sink.Close(nil)
			if out.String() != c.want {
				t.Errorf("an empty sink wrote %q, want %q", out.String(), c.want)
			}
		})
	}
}

func TestDiagnosticSink_ResultMergesEveryPhase(t *testing.T) {
	t.Parallel()

	sink := NewDiagnosticSink(io.Discard, FormatText, true, false)
	if got := sink.Result().Len(); got != 0 {
		t.Errorf("a fresh sink merges %d issues, want 0", got)
	}

	sink.Add(errorResult("early phase"))
	sink.Add(warningResult("late phase"))

	result := sink.Result()
	if result.Len() != 2 {
		t.Errorf("merged result holds %d issues, want 2", result.Len())
	}
	if diagtest.Err(result) == nil {
		t.Error("an error added by an early phase must survive the merge")
	}
	if ExitForResult(result) != ExitValidation {
		t.Errorf("exit code = %d, want %d", ExitForResult(result), ExitValidation)
	}
}

func TestDiagnosticSink_TextFlushWritesEachResultOnce(t *testing.T) {
	t.Parallel()

	var out strings.Builder
	sink := NewDiagnosticSink(&out, FormatText, true, false)
	sink.Add(warningResult("before the payload"))
	sink.Flush()
	if !strings.Contains(out.String(), "before the payload") {
		t.Fatalf("Flush wrote nothing under text; got %q", out.String())
	}
	sink.Flush()
	sink.Add(warningResult("after the payload"))
	_ = sink.Close(nil)

	got := out.String()
	for _, want := range []string{"before the payload", "after the payload"} {
		if n := strings.Count(got, want); n != 1 {
			t.Errorf("%q written %d times, want once; got:\n%s", want, n, got)
		}
	}
	if strings.Index(got, "before the payload") > strings.Index(got, "after the payload") {
		t.Errorf("results written out of order:\n%s", got)
	}
}

// Under JSON the one document holds every result, however the command flushed.
func TestDiagnosticSink_LateResultReachesTheStream(t *testing.T) {
	t.Parallel()

	for _, format := range []OutputFormat{FormatText, FormatJSON} {
		t.Run(string(format), func(t *testing.T) {
			t.Parallel()
			var out strings.Builder
			sink := NewDiagnosticSink(&out, format, true, false)
			sink.Add(warningResult("early"))
			sink.Flush()
			sink.Add(warningResult("late"))
			_ = sink.Close(nil)
			for _, want := range []string{"early", "late"} {
				if !strings.Contains(out.String(), want) {
					t.Errorf("%q reached no stream; got:\n%s", want, out.String())
				}
			}
			if format == FormatJSON {
				assertOneJSONDocument(t, out.String())
			}
		})
	}
}

func TestDiagnosticSink_JSONFlushWritesNothing(t *testing.T) {
	t.Parallel()

	var out strings.Builder
	sink := NewDiagnosticSink(&out, FormatJSON, true, false)
	sink.Add(warningResult("held for Close"))
	sink.Flush()
	if out.Len() != 0 {
		t.Errorf("Flush wrote under JSON: %q", out.String())
	}
}

// The failure is an E_COMMAND_FAILED issue beside every added result, and the bare exit signal prints
// nothing.
func TestDiagnosticSink_CloseFoldsAFailureIntoTheDocument(t *testing.T) {
	t.Parallel()

	var out strings.Builder
	sink := NewDiagnosticSink(&out, FormatJSON, true, false)
	sink.Add(warningResult("a load warning"))
	err := sink.Close(Usagef("--to xml is not a target"))

	if got := ExitForError(err); got != ExitUsage {
		t.Errorf("exit code = %d, want %d", got, ExitUsage)
	}
	var reported strings.Builder
	ReportError(&reported, err)
	if reported.Len() != 0 {
		t.Errorf("Close returned a failure that still prints beside the document: %q", reported.String())
	}
	var doc struct {
		Issues []struct {
			Code    string `json:"code"`
			Message string `json:"message"`
			Details []struct {
				Key   string `json:"key"`
				Value string `json:"value"`
			} `json:"details"`
		} `json:"issues"`
	}
	if err := json.Unmarshal([]byte(assertOneJSONDocument(t, out.String())), &doc); err != nil {
		t.Fatalf("decode: %v", err)
	}
	var sawWarning, sawFailure bool
	for _, iss := range doc.Issues {
		switch iss.Code {
		case schema.W_ANNOTATION_SHADOWED.String():
			sawWarning = true
		case clicode.CommandFailed.String():
			sawFailure = strings.Contains(iss.Message, "--to xml") &&
				len(iss.Details) == 1 && iss.Details[0].Key == "exit_code" && iss.Details[0].Value == "2"
		}
	}
	if !sawWarning || !sawFailure {
		t.Errorf("the document lacks the warning (%v) or the failure with its exit code (%v):\n%s", sawWarning, sawFailure, out.String())
	}
}

// A bare signal whose code the added issues do not earn joins the document as one E_COMMAND_FAILED Error. A
// signal they earn adds nothing.
func TestDiagnosticSink_CloseAccountsForTheExitCode(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		results []diag.Result
		err     error
		want    string // the E_COMMAND_FAILED message, "" for none
		code    int
	}{
		{"a reason beside a warning", []diag.Result{warningResult("a warning")}, ExitBecause(ExitValidation, "2 of 3 entries failed"), "2 of 3 entries failed", ExitValidation},
		{"no reason", nil, Exit(ExitRuntime), "runtime error", ExitRuntime},
		{"an Error earns it", []diag.Result{errorResult("bad value")}, ExitBecause(ExitValidation, "unstated"), "", ExitValidation},
		{"a Fatal earns it", []diag.Result{fatalIOResult()}, Exit(ExitRuntime), "", ExitRuntime},
		{"an Error before a warning earns it", []diag.Result{errorResult("bad value"), warningResult("a warning")}, Exit(ExitValidation), "", ExitValidation},
		{"an Error earns another code", []diag.Result{errorResult("bad value")}, ExitBecause(ExitRuntime, "2 index(es) could not be verified"), "2 index(es) could not be verified", ExitRuntime},
		{"a success", nil, ExitBecause(ExitOK, "unstated"), "", ExitOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var out strings.Builder
			sink := NewDiagnosticSink(&out, FormatJSON, true, false)
			sink.Add(tt.results...)
			err := sink.Close(tt.err)

			if got := ExitForError(err); got != tt.code {
				t.Errorf("exit code = %d, want %d", got, tt.code)
			}
			var reported strings.Builder
			ReportError(&reported, err)
			if reported.Len() != 0 {
				t.Errorf("Close returned a failure that prints beside the document: %q", reported.String())
			}
			var doc struct {
				Issues []struct {
					Severity string `json:"severity"`
					Code     string `json:"code"`
					Message  string `json:"message"`
					Details  []struct {
						Key   string `json:"key"`
						Value string `json:"value"`
					} `json:"details"`
				} `json:"issues"`
			}
			if err := json.Unmarshal([]byte(assertOneJSONDocument(t, out.String())), &doc); err != nil {
				t.Fatalf("decode: %v", err)
			}
			var messages []string
			for _, iss := range doc.Issues {
				if iss.Code != clicode.CommandFailed.String() {
					continue
				}
				messages = append(messages, iss.Message)
				if iss.Severity != "error" {
					t.Errorf("E_COMMAND_FAILED severity = %q, want error", iss.Severity)
				}
				if len(iss.Details) != 1 || iss.Details[0].Key != clicode.DetailKeyExitCode || iss.Details[0].Value != strconv.Itoa(tt.code) {
					t.Errorf("E_COMMAND_FAILED details = %+v, want exit_code %d alone", iss.Details, tt.code)
				}
			}
			switch {
			case tt.want == "" && len(messages) != 0:
				t.Errorf("document holds E_COMMAND_FAILED %q, want none:\n%s", messages, out.String())
			case tt.want != "" && (len(messages) != 1 || messages[0] != tt.want):
				t.Errorf("document holds E_COMMAND_FAILED %q, want one stating %q:\n%s", messages, tt.want, out.String())
			}
		})
	}
}

func TestDiagnosticSink_TextCloseLeavesAReasonUnprinted(t *testing.T) {
	t.Parallel()

	var out, reported strings.Builder
	sink := NewDiagnosticSink(&out, FormatText, true, false)
	err := sink.Close(ExitBecause(ExitValidation, "2 of 3 entries failed"))
	ReportError(&reported, err)
	if out.Len() != 0 || reported.Len() != 0 {
		t.Errorf("text output printed the reason: sink %q, report %q", out.String(), reported.String())
	}
	if got := ExitForError(err); got != ExitValidation {
		t.Errorf("exit code = %d, want %d", got, ExitValidation)
	}
}

// run prints the returned failure, so Close must not render it too.
func TestDiagnosticSink_TextCloseLeavesTheFailureToRun(t *testing.T) {
	t.Parallel()

	var out strings.Builder
	sink := NewDiagnosticSink(&out, FormatText, true, false)
	failure := Runtimef("open data.json: no such file")
	if err := sink.Close(failure); !errors.Is(err, failure) {
		t.Errorf("Close changed the failure under text: %v", err)
	}
	if strings.Contains(out.String(), "data.json") {
		t.Errorf("Close rendered the failure under text: %q", out.String())
	}
}

func TestDiagnosticSink_AddAfterCloseIsAProgrammerError(t *testing.T) {
	t.Parallel()

	sink := NewDiagnosticSink(io.Discard, FormatJSON, true, false)
	_ = sink.Close(nil)
	defer func() {
		if recover() == nil {
			t.Error("Add after Close did not panic")
		}
	}()
	sink.Add(warningResult("too late"))
}

// fixedSource answers every span with one file's content.
type fixedSource struct{ content []byte }

func (f fixedSource) Content(location.Span) ([]byte, bool) { return f.content, true }

// Excerpts render only as text on a terminal, which no captured stream is, so no other test sees the
// provider.
func TestDiagnosticSink_SourceReachesTheRenderer(t *testing.T) {
	t.Parallel()

	source := yammmtest.Must(location.NewSourceID("thing.yammm"))
	c := diag.NewCollector(diag.NoLimit)
	c.Collect(diag.NewIssue(diag.Error, schema.E_SYNTAX, "unexpected token").
		WithSpan(location.Span{
			Source: source,
			Start:  location.Position{Line: 2, Column: 1},
			End:    location.Position{Line: 2, Column: 5},
		}).Build())

	var out strings.Builder
	sink := NewDiagnosticSink(&out, FormatText, true, true)
	sink.SetSource(fixedSource{content: []byte("schema \"a\"\ntype Thing {\n")}, "")
	sink.Add(c.Result())
	_ = sink.Close(nil)

	if !strings.Contains(out.String(), "type Thing {") {
		t.Errorf("the excerpt the provider supplies is missing; got:\n%s", out.String())
	}
}

// Colour is emitted only on a terminal, so the sink is told it has one.
func TestDiagnosticSink_NoColorReachesTheRenderer(t *testing.T) {
	t.Parallel()

	const escape = "\x1b["
	for _, tc := range []struct {
		name    string
		noColor bool
		want    bool
	}{
		{"colour on a terminal", false, true},
		{"--no-color on a terminal", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var out strings.Builder
			sink := NewDiagnosticSink(&out, FormatText, tc.noColor, true)
			sink.Add(errorResult("coloured"))
			_ = sink.Close(nil)
			if got := strings.Contains(out.String(), escape); got != tc.want {
				t.Errorf("ANSI escapes present = %v, want %v; got:\n%q", got, tc.want, out.String())
			}
		})
	}
}

func assertOneJSONDocument(t *testing.T, out string) string {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(out))
	var doc json.RawMessage
	if err := dec.Decode(&doc); err != nil {
		t.Fatalf("output is not a JSON document: %v\ngot:\n%s", err, out)
	}
	if err := dec.Decode(&doc); !errors.Is(err, io.EOF) {
		t.Fatalf("output carries more than one JSON document (second decode: %v); got:\n%s", err, out)
	}
	return out
}

// jsonCommand returns a command run under --json whose standard error is stderr.
func jsonCommand(stderr io.Writer) *cobra.Command {
	cmd := &cobra.Command{Use: "c"}
	cmd.Flags().Bool("json", true, "")
	cmd.Flags().Bool("no-color", true, "")
	cmd.SetErr(stderr)
	cmd.SetContext(context.Background())
	return cmd
}

type panickingWriter struct{}

func (panickingWriter) Write([]byte) (int, error) { panic("render") }

// A panic in the closing render is returned, so the caller reports it and nothing escapes.
func TestClosePanic_APanicInTheCloseIsReturned(t *testing.T) {
	t.Parallel()
	cmd := jsonCommand(panickingWriter{})
	err := WithDiagnostics(func(*cobra.Command, []string, *DiagnosticSink) error { return nil })(cmd, nil)
	if code := ExitForError(err); code != ExitRuntime || err == nil || !strings.Contains(err.Error(), "internal error: render") {
		t.Errorf("err = %v (exit %d), want exit %d and the panic", err, code, ExitRuntime)
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("write failed") }

func TestDiagnosticSink_AFailedDocumentWriteExitsRuntime(t *testing.T) {
	t.Parallel()
	for _, err := range []error{nil, Exit(ExitValidation)} {
		sink := NewDiagnosticSink(failingWriter{}, FormatJSON, true, false)
		if code := ExitForError(sink.Close(err)); code != ExitRuntime {
			t.Errorf("Close(%v): exit %d, want %d", err, code, ExitRuntime)
		}
	}
}

func TestClosePanic_PrintsTheStackEscapedOnce(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	sink := NewDiagnosticSink(&out, FormatText, true, false)
	err := sink.closePanic("boom", []byte("goroutine 1 [running]:\n\x1b[31mred\n"))
	if code := ExitForError(err); code != ExitRuntime {
		t.Errorf("exit %d, want %d", code, ExitRuntime)
	}
	text := out.String()
	if strings.Contains(text, "\x1b") || !strings.Contains(text, "goroutine 1 [running]:") || !strings.Contains(text, "internal error: boom") {
		t.Errorf("text output must state the panic and its stack, escaped:\n%q", text)
	}
	if strings.HasSuffix(text, "\n\n") {
		t.Errorf("text output ends in an empty line:\n%q", text)
	}
}

func TestClosePanic_AClosedSinkWritesNothingMore(t *testing.T) {
	t.Parallel()
	for _, format := range []OutputFormat{FormatText, FormatJSON} {
		var out bytes.Buffer
		sink := NewDiagnosticSink(&out, format, true, false)
		_ = sink.Close(nil)
		before := out.Len()
		if code := ExitForError(sink.closePanic("late", []byte("goroutine 1 [running]:\n"))); code != ExitRuntime {
			t.Errorf("%v: exit %d, want %d", format, code, ExitRuntime)
		}
		if out.Len() != before {
			t.Errorf("%v: a closed sink wrote %q", format, out.String()[before:])
		}
	}
}

// A revalidation finding stands at its instance's stored provenance, not in the .ys file the read names.
func TestDiagnosticSink_ASnapshotReadKeepsAFindingAtItsInstance(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s, err := schema.LoadString(ctx, "schema \"p\"\ntype Person {\n id String primary\n age Integer[0, 150]\n}\n", "p.yammm")
	if err != nil {
		t.Fatal(err)
	}
	vi, err := instance.NewValidator(s).ValidateOne(ctx, "Person", instance.RawInstance{
		Properties: map[string]any{"id": "p", "age": int64(30)},
		Provenance: instance.NewProvenance("people.json", path.Root.Key("Person").Index(0), location.Span{}),
	})
	if err != nil {
		t.Fatal(err)
	}
	g := graph.New(s)
	if err := g.Add(ctx, vi); err != nil {
		t.Fatal(err)
	}
	doc, err := snapshot.Marshal(ctx, g.Snapshot())
	if err != nil {
		t.Fatal(err)
	}
	data := bytes.Replace(doc, []byte(`"age":30`), []byte(`"age":200`), 1)
	ys := filepath.Join(t.TempDir(), "snap.ys")

	var out strings.Builder
	sink := NewDiagnosticSink(&out, FormatText, true, false)
	opts := []snapshot.Option{snapshot.WithIntegrityCheck(false), sink.SnapshotWarnings(), snapshot.WithRevalidation(diag.Warning)}
	if err := sink.AddSnapshotRead(ys, snapshot.Verify(ctx, data, s, opts...)); err != nil {
		t.Fatal(err)
	}
	var found []diag.Issue
	for iss := range sink.Result().Issues() {
		found = append(found, iss)
	}
	_ = sink.Close(nil)
	if len(found) != 1 || found[0].HasSpan() || found[0].SourceName() != "people.json" || found[0].Path() != "$.Person[0].age" {
		t.Fatalf("issues = %v, want one at people.json $.Person[0].age with no span", found)
	}
	if !strings.Contains(out.String(), "people.json $.Person[0].age") || strings.Contains(out.String(), "snap.ys") {
		t.Errorf("rendered output places the finding elsewhere; got:\n%s", out.String())
	}
}
