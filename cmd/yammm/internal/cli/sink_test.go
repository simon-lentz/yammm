package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/internal/clicode"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/yammmtest/sourcetest"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/location"
)

// warningResult returns a result carrying one Warning with the given message.
func warningResult(message string) diag.Result {
	c := diag.NewCollector(diag.NoLimit)
	c.Collect(diag.NewIssue(diag.Warning, diag.W_ANNOTATION_SHADOWED, message).Build())
	return c.Result()
}

// fatalIOResult returns a result carrying one Fatal E_SNAPSHOT_IO, which earns
// [ExitRuntime].
func fatalIOResult() diag.Result {
	c := diag.NewCollector(diag.NoLimit)
	c.Collect(diag.NewIssue(diag.Fatal, diag.E_SNAPSHOT_IO, "read failed").Build())
	return c.Result()
}

// errorResult returns a result carrying one Error with the given message.
func errorResult(message string) diag.Result {
	c := diag.NewCollector(diag.NoLimit)
	c.Collect(diag.NewIssue(diag.Error, diag.E_CONSTRAINT_FAIL, message).Build())
	return c.Result()
}

// TestDiagnosticSink_RendersEveryAddedResult is the pin the CLI's rendering of
// a warnings-only result never had: deleting any Add drops the result it
// carried, and this is what turns that red.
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

// TestDiagnosticSink_CloseIsIdempotent pins that a second Close adds nothing
// to the stream, so no path can write a second document.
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

// TestDiagnosticSink_RendersOneJSONDocument pins why the sink exists: several
// results added across an invocation's phases render as one document, where
// separate renders wrote one document per phase and a JSON reader accepts none
// of them.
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

// An empty sink writes nothing as text, and exactly one JSON document holding
// no issue under --json, so a JSON consumer parses stderr whatever the
// run found.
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

// TestDiagnosticSink_ResultMergesEveryPhase pins what a command's exit code is
// derived from: the merge of every phase, not the last one added.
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

// TestDiagnosticSink_TextFlushWritesEachResultOnce pins the incremental text
// write: a flush writes what has arrived, and Close writes only what arrived
// after it, in the order added.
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

// TestDiagnosticSink_LateResultReachesTheStream pins the invariant a
// write-once render broke: a result added after a flush reaches the stream,
// and under JSON the one document holds every result however the command
// flushed.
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

// TestDiagnosticSink_JSONFlushWritesNothing keeps the document whole: under
// JSON a flush before a payload must not write a document of its own.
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

// TestDiagnosticSink_CloseFoldsAFailureIntoTheDocument pins what a JSON
// consumer receives from a failed command: the failure as an E_COMMAND_FAILED
// issue in the one document, beside every result the command added, and a
// bare exit signal so nothing is printed beside the document.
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
		case diag.W_ANNOTATION_SHADOWED.String():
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

// TestDiagnosticSink_CloseAccountsForTheExitCode pins that a JSON document
// accounts for every failing exit: a bare signal whose code the added issues
// do not earn joins it as one E_COMMAND_FAILED Error, stating the reason
// [ExitBecause] gave or the code's own text, and a signal they earn adds
// nothing.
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

// TestDiagnosticSink_TextCloseLeavesAReasonUnprinted pins the text half of
// [ExitBecause]: its reason reaches no stream, so text output is what a bare
// signal writes, nothing.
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

// TestDiagnosticSink_TextCloseLeavesTheFailureToRun pins the text half: the
// failure is returned unchanged for run() to print, and not rendered twice.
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

// TestDiagnosticSink_AddAfterCloseIsAProgrammerError pins the guard: a result
// added after Close could reach no stream, so the sink refuses it loudly.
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

// TestDiagnosticSink_SourceReachesTheRenderer pins the provider half of
// SetSource. It is the only place the provider changes output: excerpts render
// on a terminal and a text format, which no captured stream is.
func TestDiagnosticSink_SourceReachesTheRenderer(t *testing.T) {
	t.Parallel()

	source := sourcetest.ID("thing.yammm")
	c := diag.NewCollector(diag.NoLimit)
	c.Collect(diag.NewIssue(diag.Error, diag.E_SYNTAX, "unexpected token").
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

// TestDiagnosticSink_NoColorReachesTheRenderer pins the flag's one effect.
// Colour is emitted only on a terminal, so a captured stream shows nothing
// either way and the flag is unasserted unless the sink is told it has one.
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

// assertOneJSONDocument reports output that is not exactly one JSON document,
// and returns it.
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

// TestClosePanic_PrintsTheStackEscapedOnce holds text output's stack to the
// terminal rule every message follows: each line escaped, and no empty line
// after the last.
func TestClosePanic_PrintsTheStackEscapedOnce(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	sink := NewDiagnosticSink(&out, FormatText, true, false)
	err := sink.ClosePanic("boom", []byte("goroutine 1 [running]:\n\x1b[31mred\n"))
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

// TestClosePanic_AClosedSinkWritesNothingMore holds a panic after the sink
// closed to exit 3 alone: the sink's output ended at its Close.
func TestClosePanic_AClosedSinkWritesNothingMore(t *testing.T) {
	t.Parallel()
	for _, format := range []OutputFormat{FormatText, FormatJSON} {
		var out bytes.Buffer
		sink := NewDiagnosticSink(&out, format, true, false)
		_ = sink.Close(nil)
		before := out.Len()
		if code := ExitForError(sink.ClosePanic("late", []byte("goroutine 1 [running]:\n"))); code != ExitRuntime {
			t.Errorf("%v: exit %d, want %d", format, code, ExitRuntime)
		}
		if out.Len() != before {
			t.Errorf("%v: a closed sink wrote %q", format, out.String()[before:])
		}
	}
}
