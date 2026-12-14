package cli

import (
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/loadopt"
	"github.com/simon-lentz/yammm/internal/termtext"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/snapshot"
)

// DiagnosticSink collects everything one invocation diagnoses. [DiagnosticSink.Flush] writes text as it
// arrives, and [DiagnosticSink.Close] writes the rest. JSON is one document, written at Close.
type DiagnosticSink struct {
	w        io.Writer
	format   OutputFormat
	noColor  bool
	isTTY    bool
	provider diag.SourceProvider
	root     string
	captured schema.Sources
	results  []diag.Result
	flushed  int
	closed   bool
	load     *diag.Collector // the schema load SchemaLoadOptions began
	read     *diag.Collector // the snapshot read SnapshotWarnings began
}

// callIssueLimit is the most issues the sink keeps of one schema load or one snapshot call, the most severe
// first.
const callIssueLimit = 100

// NewDiagnosticSink returns a sink that renders to w.
func NewDiagnosticSink(w io.Writer, format OutputFormat, noColor, isTTY bool) *DiagnosticSink {
	return &DiagnosticSink{w: w, format: format, noColor: noColor, isTTY: isTTY}
}

// Format returns the invocation's output format.
func (s *DiagnosticSink) Format() OutputFormat { return s.format }

// SetSource fixes how rendered locations resolve: provider supplies excerpt text, and file paths are relative
// to root. Call it as soon as a load produces them, so an early return renders locations the same way.
func (s *DiagnosticSink) SetSource(provider diag.SourceProvider, root string) {
	s.provider, s.root = provider, root
}

// Add records results for this invocation. It panics after [DiagnosticSink.Close], because a result added
// then could reach no stream.
func (s *DiagnosticSink) Add(results ...diag.Result) {
	if s.closed {
		panic("cli: DiagnosticSink.Add after Close")
	}
	s.results = append(s.results, results...)
}

// Result merges everything added so far. Derive an exit code from it and not from the last phase's result.
func (s *DiagnosticSink) Result() diag.Result {
	return MergeResults(s.results...)
}

// Flush writes, under [FormatText], every result added since the last flush. Call it before a payload, so the
// diagnostics come first. Under [FormatJSON] it writes nothing.
func (s *DiagnosticSink) Flush() {
	if s.format == FormatJSON || s.closed {
		return
	}
	s.renderFrom(s.flushed)
}

// Close writes everything not yet written and returns the error the process reports. Under [FormatJSON] it
// writes one document, a clean run included, and states a failure or an exit the results do not earn as a
// [clicode.CommandFailed] issue. It then returns a bare exit signal, so nothing prints beside the document. A
// second call writes nothing and returns err unchanged.
func (s *DiagnosticSink) Close(err error) error {
	if s.closed {
		return err
	}
	if s.format == FormatJSON {
		if failure, ok := FailureResult(err); ok {
			s.results = append(s.results, failure)
			err = Exit(ExitForError(err))
		} else if err != nil && earnedExit(s.results) != ExitForError(err) {
			s.results = append(s.results, unaccountedExit(err))
		}
		// Under FormatJSON nothing is flushed before Close.
		renderer := NewRenderer(s.format, s.isTTY, s.noColor, s.provider, s.root)
		_ = RenderResult(s.w, renderer, s.format, MergeResults(s.results...))
		s.flushed = len(s.results)
		s.closed = true
		return err
	}
	s.renderFrom(s.flushed)
	s.closed = true
	return err
}

// ClosePanic closes the sink for a command that panicked with r, as a Fatal [diag.E_INTERNAL] issue whose
// stack_trace detail is stack, and returns exit 3. Text output prints the escaped stack after the issue. A
// sink already closed writes nothing more.
func (s *DiagnosticSink) ClosePanic(r any, stack []byte) error {
	if s.closed {
		return Exit(ExitRuntime)
	}
	c := diag.NewCollector(diag.NoLimit)
	c.Collect(diag.NewIssue(diag.Fatal, diag.E_INTERNAL, fmt.Sprintf("internal error: %v", r)).WithDetail(diag.DetailKeyStackTrace, string(stack)).Build())
	s.results = append(s.results, c.Result())
	err := s.Close(Exit(ExitRuntime))
	if s.format == FormatText {
		for line := range strings.SplitSeq(strings.TrimRight(string(stack), "\n"), "\n") {
			fmt.Fprintln(s.w, termtext.String(line))
		}
	}
	return err
}

// renderFrom writes the results from index i on, as one result, and marks them written.
func (s *DiagnosticSink) renderFrom(i int) {
	s.flushed = len(s.results)
	if i >= len(s.results) {
		return
	}
	renderer := NewRenderer(s.format, s.isTTY, s.noColor, s.provider, s.root)
	_ = RenderResult(s.w, renderer, s.format, MergeResults(s.results[i:]...))
}

// SchemaLoadOptions returns the options that keep a schema load's sources and warnings on the sink, so a load
// that fails still renders excerpts. [DiagnosticSink.AddSchemaLoad] records the load.
func (s *DiagnosticSink) SchemaLoadOptions() []schema.Option {
	s.load = diag.NewCollector(callIssueLimit)
	return []schema.Option{loadopt.CaptureSources[schema.Option](&s.captured), schema.WithWarnings(s.load.Collect)}
}

// AddSchemaLoad records the schema load [DiagnosticSink.SchemaLoadOptions] began: its warnings and the
// failures err holds, as one result under callIssueLimit. It returns the exit that result earns, nil for a
// load that did not fail. An err holding no [diag.ResultError] is a runtime failure.
func (s *DiagnosticSink) AddSchemaLoad(err error) error {
	load := s.load
	s.load = nil
	return s.addCall(load, err, "")
}

// SnapshotWarnings returns the option that keeps each warning a snapshot read finds on the sink.
// [DiagnosticSink.AddSnapshot] records the read.
func (s *DiagnosticSink) SnapshotWarnings() snapshot.Option {
	s.read = diag.NewCollector(callIssueLimit)
	return snapshot.WithWarnings(s.read.Collect)
}

// AddSnapshot records a snapshot call as [DiagnosticSink.AddSchemaLoad] records a load, with the warnings
// [DiagnosticSink.SnapshotWarnings] kept if it began one.
func (s *DiagnosticSink) AddSnapshot(err error) error {
	read := s.read
	s.read = nil
	return s.addCall(read, err, "")
}

// AddSnapshotRead is [DiagnosticSink.AddSnapshot] for a call that read the .ys file at path: each issue is
// placed in that file, by [PlaceIn].
func (s *DiagnosticSink) AddSnapshotRead(path string, err error) error {
	read := s.read
	s.read = nil
	return s.addCall(read, err, path)
}

// addCall adds the result of one call: the warnings c kept, c nil for a call that kept none, and the failures
// err holds. An issue is placed in the file at path when path is not empty.
func (s *DiagnosticSink) addCall(c *diag.Collector, err error, path string) error {
	if c == nil {
		c = diag.NewCollector(callIssueLimit)
	}
	re, ok := errors.AsType[*diag.ResultError](err)
	if err != nil && !ok {
		return Runtime(err)
	}
	if ok {
		c.Merge(re.Result)
	}
	result := c.Result()
	if path != "" {
		result = PlaceIn(path, result)
	}
	s.Add(result)
	return Exit(ExitForResult(result))
}

// SourceOf returns the source that names the file at path in a diagnostic: the file's identity, or its quoted
// spelling when no identity names it. Such a path is not valid UTF-8, or resolves past the host's path limit.
func SourceOf(path string) location.SourceID {
	if id, err := location.SourceIDFromPath(path); err == nil {
		return id
	}
	// NewSourceID accepts every quoted name, so the error is always nil.
	id, _ := location.NewSourceID(strconv.Quote(path))
	return id
}

// PlaceIn returns result with each issue that has no span placed in the file at path, named by [SourceOf].
// E_SNAPSHOT_IO names its own path, and a cancellation or an internal fault is no fact of the file, so each
// stays as it is.
func PlaceIn(path string, result diag.Result) diag.Result {
	id := SourceOf(path)
	c := diag.NewCollector(diag.NoLimit)
	c.MergeFunc(result, func(iss diag.Issue) diag.Issue {
		switch {
		case iss.HasSpan(),
			iss.Code() == diag.E_SNAPSHOT_IO,
			iss.Code() == diag.E_CONTEXT_CANCELLED,
			iss.Code() == diag.E_INTERNAL:
			return iss
		}
		return diag.FromIssue(iss).WithSpan(location.Span{Source: id}).Build()
	})
	return c.Result()
}

// CapturedSources returns the sources the last captured load read, or the zero Sources.
func (s *DiagnosticSink) CapturedSources() schema.Sources { return s.captured }
