package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/simon-lentz/yammm/diagnostic"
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
	stdout   *Stdout // the stream the command's payload goes to, nil when it is not checked
	format   OutputFormat
	noColor  bool
	isTTY    bool
	provider diagnostic.SourceProvider
	root     string
	captured schema.Sources
	results  []diagnostic.Result
	flushed  int
	closed   bool
	ctx      context.Context       //nolint:containedctx // the run's: a flush still waiting when it ends is abandoned
	wedged   bool                  // a flush the run's end stopped holds the stream
	load     *diagnostic.Collector // the schema load schemaLoadOptions began
	read     *diagnostic.Collector // the snapshot read SnapshotWarnings began
}

// NewDiagnosticSink returns a sink that renders to w.
func NewDiagnosticSink(w io.Writer, format OutputFormat, noColor, isTTY bool) *DiagnosticSink {
	return &DiagnosticSink{w: w, format: format, noColor: noColor, isTTY: isTTY}
}

// Format returns the invocation's output format.
func (s *DiagnosticSink) Format() OutputFormat { return s.format }

// SetSource fixes how rendered locations resolve: provider supplies excerpt text, and file paths are relative
// to root. Call it as soon as a load produces them, so an early return renders locations the same way.
func (s *DiagnosticSink) SetSource(provider diagnostic.SourceProvider, root string) {
	s.provider, s.root = provider, root
}

// renderer returns the sink's renderer. Only a terminal gets excerpts, and colors unless --no-color is set;
// JSON reads neither.
func (s *DiagnosticSink) renderer() *diagnostic.Renderer {
	return diagnostic.NewRenderer(diagnostic.WithColors(s.isTTY && !s.noColor), diagnostic.WithExcerpts(s.isTTY),
		diagnostic.WithSourceProvider(s.provider), diagnostic.WithModuleRoot(s.root))
}

// Add records results for this invocation. It panics after [DiagnosticSink.Close], because a result added
// then could reach no stream.
func (s *DiagnosticSink) Add(results ...diagnostic.Result) {
	if s.closed {
		panic("cli: DiagnosticSink.Add after Close")
	}
	s.results = append(s.results, results...)
}

// Result merges everything added so far. Derive an exit code from it and not from the last phase's result.
func (s *DiagnosticSink) Result() diagnostic.Result {
	return MergeResults(s.results...)
}

// Flush writes, under [FormatText], every result added since the last flush. Call it before a payload, so the
// diagnostics come first. Under [FormatJSON] it writes nothing.
func (s *DiagnosticSink) Flush() {
	if s.format == FormatJSON || s.closed || s.wedged {
		return
	}
	s.renderFrom(s.flushed)
}

// Close writes everything not yet written and returns the error the process reports, joined with a failed
// write of standard output. Under [FormatJSON] it writes one document, a clean run included, and states a
// failure or an exit the results do not earn as a [clicode.CommandFailed] issue. It then returns a bare exit
// signal, so nothing prints beside the document, and exits 3 when the document's write fails. A second call
// writes nothing and returns err unchanged.
func (s *DiagnosticSink) Close(err error) error {
	if s.closed {
		return err
	}
	// Set before the render, so a panic inside it reaches closePanic on a closed sink.
	s.closed = true
	if s.stdout != nil {
		if failed := s.stdout.Err(); failed != nil {
			if stop, ok := errors.AsType[*diagnostic.ResultError](failed); ok {
				s.results = append(s.results, stop.Result)
				failed = Exit(ExitForResult(stop.Result))
			}
			err = JoinExitErrors(err, failed)
		}
	}
	// A message would wait on the stream the abandoned flush holds.
	if s.wedged {
		return JoinExitErrors(Exit(ExitForError(err)), Exit(ExitRuntime))
	}
	if s.format == FormatJSON {
		if failure, ok := FailureResult(err); ok {
			s.results = append(s.results, failure)
			err = Exit(ExitForError(err))
		} else if err != nil && earnedExit(s.results) != ExitForError(err) {
			s.results = append(s.results, unaccountedExit(err))
		}
		// Under FormatJSON nothing is flushed before Close.
		if werr := RenderResult(s.w, s.renderer(), s.format, MergeResults(s.results...)); werr != nil {
			err = JoinExitErrors(err, Exit(ExitRuntime))
		}
		s.flushed = len(s.results)
		return err
	}
	s.renderFrom(s.flushed)
	return err
}

// closePanic closes the sink for a command that panicked with r, as a Fatal [diagnostic.E_INTERNAL] issue
// with the escaped stack after it in text, and returns exit 3. On a closed sink the panic came from Close's
// render, which writes nothing until it finishes, so it returns the failure unwritten.
func (s *DiagnosticSink) closePanic(r any, stack []byte) error {
	if s.closed {
		return Runtimef("internal error: %v", r)
	}
	c := diagnostic.NewCollector(diagnostic.NoLimit)
	c.Collect(diagnostic.NewIssue(diagnostic.Fatal, diagnostic.E_INTERNAL, fmt.Sprintf("internal error: %v", r)).WithDetail(diagnostic.DetailKeyStackTrace, string(stack)).Build())
	s.results = append(s.results, c.Result())
	err := s.Close(Exit(ExitRuntime))
	if s.format == FormatText {
		for line := range strings.SplitSeq(strings.TrimRight(string(stack), "\n"), "\n") {
			fmt.Fprintln(s.w, termtext.String(line))
		}
	}
	return err
}

// renderFrom writes the results from index i on, as one result, and marks them written. A write the run's end
// stops wedges the sink, which writes nothing more.
func (s *DiagnosticSink) renderFrom(i int) {
	s.flushed = len(s.results)
	if i >= len(s.results) {
		return
	}
	var text bytes.Buffer
	_ = RenderResult(&text, s.renderer(), s.format, MergeResults(s.results[i:]...))
	// Once the run has ended, its signals are released, so a second signal ends a write that waits.
	if s.ctx == nil || s.closed || s.ctx.Err() != nil {
		_, _ = s.w.Write(text.Bytes())
		return
	}
	if _, stop := untilDone(s.ctx, func() error { _, err := s.w.Write(text.Bytes()); return err }); stop != nil {
		s.wedged = true
	}
}

// bind gives the sink and its [Stdout] the run's context, so a write still waiting on a reader when the run
// ends fails.
func (s *DiagnosticSink) bind(ctx context.Context) {
	s.ctx = ctx
	if s.stdout != nil {
		s.stdout.ctx = ctx
	}
}

// AddFailure adds the issues of a *[diagnostic.ResultError] err wraps, such as a stopped [ReadFile] or
// [WriteFile], and returns the exit they earn. Any other err is returned as a runtime failure.
func (s *DiagnosticSink) AddFailure(err error) error {
	if err == nil {
		return nil
	}
	return s.addCall(nil, err, "")
}

// schemaLoadOptions returns the options that keep a schema load's sources and warnings on the sink, so a load
// that fails still renders excerpts. [DiagnosticSink.addSchemaLoad] records the load.
func (s *DiagnosticSink) schemaLoadOptions() []schema.Option {
	s.load = diagnostic.NewCollector(diagnostic.NoLimit)
	return []schema.Option{loadopt.CaptureSources[schema.Option](&s.captured), schema.WithWarnings(s.load.Collect)}
}

// addSchemaLoad records the schema load [DiagnosticSink.schemaLoadOptions] began, its warnings and the
// failures err holds, as one result. It returns the exit that result earns, nil for a load that did not fail.
func (s *DiagnosticSink) addSchemaLoad(err error) error {
	load := s.load
	s.load = nil
	return s.addCall(load, err, "")
}

// SnapshotWarnings returns the option that keeps each warning a snapshot read finds on the sink.
// [DiagnosticSink.AddSnapshot] records the read.
func (s *DiagnosticSink) SnapshotWarnings() snapshot.Option {
	s.read = diagnostic.NewCollector(diagnostic.NoLimit)
	return snapshot.WithWarnings(s.read.Collect)
}

// AddSnapshot records a snapshot call as addSchemaLoad records a load, with the warnings that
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
func (s *DiagnosticSink) addCall(c *diagnostic.Collector, err error, path string) error {
	if c == nil {
		c = diagnostic.NewCollector(diagnostic.NoLimit)
	}
	re, ok := errors.AsType[*diagnostic.ResultError](err)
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

// PlaceIn returns result with each issue that has no span and no source name placed in the file at path,
// named by [SourceOf]. E_SNAPSHOT_IO names its own path, and a cancellation or an internal fault is no fact of
// the file, so each stays as it is.
func PlaceIn(path string, result diagnostic.Result) diagnostic.Result {
	id := SourceOf(path)
	c := diagnostic.NewCollector(diagnostic.NoLimit)
	c.MergeFunc(result, func(iss diagnostic.Issue) diagnostic.Issue {
		switch {
		case iss.HasSpan(),
			iss.SourceName() != "",
			iss.Code() == snapshot.E_SNAPSHOT_IO,
			iss.Code() == diagnostic.E_CONTEXT_CANCELLED,
			iss.Code() == diagnostic.E_INTERNAL:
			return iss
		}
		return diagnostic.FromIssue(iss).WithSpan(location.Span{Source: id}).Build()
	})
	return c.Result()
}

// capturedSources returns the sources the last captured load read, or the zero Sources.
func (s *DiagnosticSink) capturedSources() schema.Sources { return s.captured }
