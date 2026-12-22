package cli

import (
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/simon-lentz/yammm/graph/snapshot"
	"github.com/simon-lentz/yammm/schema"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/internal/clicode"
	"github.com/simon-lentz/yammm/internal/termtext"
	"github.com/simon-lentz/yammm/neo4j"
)

// The yammm CLI's exit codes.
const (
	ExitOK         = 0 // Success (possibly with warnings)
	ExitValidation = 1 // Validation errors found
	ExitUsage      = 2 // Usage error (bad flags, missing arguments)
	ExitRuntime    = 3 // Runtime error (connection failure, I/O error)
)

// runtimeCodes are the diagnostic codes that report a failure outside the input. No property of a code marks
// it as one, so a new I/O code belongs here.
var runtimeCodes = [...]diagnostic.Code{
	schema.E_LOAD_IO_FAILURE, snapshot.E_SNAPSHOT_IO, neo4j.E_NEO4J_INVALID_REMOTE_OBJECT,
	diagnostic.E_INTERNAL, diagnostic.E_CONTEXT_CANCELLED,
}

// ExitForResult returns the exit code a diagnostic result earns. A failure outside the input outranks a
// refusal of it: 3 over 1. An issue a full collector dropped counts, so it reads
// [diagnostic.Result.CodeCounts] and not [diagnostic.Result.HasCode].
func ExitForResult(result diagnostic.Result) int {
	for sev := diagnostic.Fatal; sev <= diagnostic.Hint; sev++ {
		counts := result.CodeCounts(sev)
		for _, code := range runtimeCodes {
			if counts[code] > 0 {
				return ExitRuntime
			}
		}
	}
	if Failed(result) {
		return ExitValidation
	}
	return ExitOK
}

func earnedExit(results []diagnostic.Result) int {
	code := ExitOK
	for _, r := range results {
		code = worse(code, ExitForResult(r))
	}
	return code
}

// Failed reports whether result saw a Fatal or Error issue, stored or dropped.
func Failed(result diagnostic.Result) bool {
	counts := result.SeverityCounts()
	return counts.Fatal+counts.Errors > 0
}

// ExitForError returns the exit code err carries, ExitOK for a nil err, and ExitRuntime for an error that
// carries none. A path refused before any lookup must arrive built by [Usagef] to be a usage error.
func ExitForError(err error) int {
	if code, ok := ExitCode(err); ok || err == nil {
		return code
	}
	return ExitRuntime
}

// ExitCode returns the exit code err carries. It reports false for a nil err and for an error that carries
// none, such as cobra's own.
func ExitCode(err error) (int, bool) {
	if exitErr, ok := errors.AsType[*exitError](err); ok {
		return exitErr.code, true
	}
	return ExitOK, false
}

// exitError is a failure's exit code and cause. A bare exit signal ([Exit]) has no cause and can have
// [ExitBecause]'s reason, and no cause is itself an exitError.
type exitError struct {
	code   int
	err    error
	reason string
}

func (e *exitError) Error() string {
	if e.err != nil {
		return e.err.Error()
	}
	return codeText(e.code)
}

func (e *exitError) Unwrap() error { return e.err }

// codeText is the text of a failure that has none of its own.
func codeText(code int) string {
	switch code {
	case ExitValidation:
		return "validation errors found"
	case ExitUsage:
		return "usage error"
	default:
		return "runtime error"
	}
}

// Exit returns a bare exit signal carrying code, or nil when code is ExitOK. It panics on a code the CLI does
// not name.
func Exit(code int) error {
	switch code {
	case ExitOK:
		return nil
	case ExitValidation, ExitUsage, ExitRuntime:
		return &exitError{code: code}
	}
	panic(fmt.Sprintf("cli: %d is not an exit code of the CLI", code))
}

// ExitBecause is [Exit] for an exit code the command's diagnostics do not earn. Under --json
// [DiagnosticSink.Close] states reason as the [clicode.CommandFailed] issue that carries the code. Text
// output prints nothing for it.
func ExitBecause(code int, reason string) error {
	err := Exit(code)
	if e, ok := err.(*exitError); ok { //nolint:errorlint // Exit returns an *exitError itself or nil
		e.reason = reason
	}
	return err
}

// unaccountedExit returns the [clicode.CommandFailed] issue for a failing exit the document's issues do not
// earn.
func unaccountedExit(err error) diagnostic.Result {
	code := ExitForError(err)
	msg := codeText(code)
	if e, ok := errors.AsType[*exitError](err); ok && e.reason != "" {
		msg = e.reason
	}
	c := diagnostic.NewCollector(diagnostic.NoLimit)
	c.Collect(diagnostic.NewIssue(diagnostic.Error, clicode.CommandFailed, msg).WithDetail(clicode.DetailKeyExitCode, strconv.Itoa(code)).Build())
	return c.Result()
}

// Usage returns err as a usage failure under its own message. A nil err is nil, and an err that already
// carries an exit code is returned as it is.
func Usage(err error) error { return classify(ExitUsage, err) }

// Runtime returns err as a runtime failure under its own message, as [Usage] does.
func Runtime(err error) error { return classify(ExitRuntime, err) }

func classify(code int, err error) error {
	if _, ok := errors.AsType[*exitError](err); ok || err == nil {
		return err
	}
	return &exitError{code: code, err: err}
}

// Usagef returns a failure carrying ExitUsage and a formatted message. A command returns it and prints
// nothing: [ReportError] or [DiagnosticSink.Close] reports it.
func Usagef(format string, args ...any) error {
	return &exitError{code: ExitUsage, err: fmt.Errorf(format, args...)}
}

// Runtimef returns a failure carrying ExitRuntime and a formatted message.
func Runtimef(format string, args ...any) error {
	return &exitError{code: ExitRuntime, err: fmt.Errorf(format, args...)}
}

// Validationf returns a failure carrying ExitValidation and a formatted message.
func Validationf(format string, args ...any) error {
	return &exitError{code: ExitValidation, err: fmt.Errorf(format, args...)}
}

// ReportError writes err to w as one "error: " line per non-blank line of each failure it carries, escaped by
// [termtext.String]. A bare exit signal ([Exit]) prints nothing. An error [JoinExitErrors] returns prints
// each member as its own failure, and any other error is one failure, whatever it wraps.
func ReportError(w io.Writer, err error) {
	for _, msg := range failureMessages(err) {
		for line := range strings.SplitSeq(msg, "\n") {
			if !blank(line) {
				fmt.Fprintf(w, "error: %s\n", termtext.String(line))
			}
		}
	}
}

// failureMessages returns the message of every failure err carries, without the blank lines it ends with. A
// failure whose text is only blank lines is reported under the text of its exit code.
func failureMessages(err error) []string {
	return messagesAt(err, ExitForError(err))
}

// messagesAt is failureMessages for an error that exits with code.
func messagesAt(err error, code int) []string {
	switch e := err.(type) { //nolint:errorlint // the shape of err itself decides, not an error deeper in its chain
	case nil:
		return nil
	case *exitError:
		return messagesAt(e.err, code)
	case joined:
		var msgs []string
		for _, member := range e {
			msgs = append(msgs, failureMessages(member)...)
		}
		return msgs
	}
	lines := strings.Split(err.Error(), "\n")
	for len(lines) > 0 && blank(lines[len(lines)-1]) {
		lines = lines[:len(lines)-1]
	}
	if len(lines) == 0 {
		return []string{codeText(code)}
	}
	return []string{strings.Join(lines, "\n")}
}

// blank reports whether line holds only spaces, tabs and carriage returns.
func blank(line string) bool { return strings.Trim(line, " \t\r") == "" }

// joined holds the failures [JoinExitErrors] folds together, each reported as its own failure.
type joined []error

func (j joined) Error() string {
	texts := make([]string, len(j))
	for i, err := range j {
		texts[i] = err.Error()
	}
	return strings.Join(texts, "\n")
}

func (j joined) Unwrap() []error { return j }

// FailureResult returns err's failures as one [clicode.CommandFailed] Error per message, each carrying the
// process exit code as its exit_code detail. It returns false when err is nil or a bare exit signal.
func FailureResult(err error) (diagnostic.Result, bool) {
	msgs := failureMessages(err)
	if len(msgs) == 0 {
		return diagnostic.Result{}, false
	}
	code := strconv.Itoa(ExitForError(err))
	c := diagnostic.NewCollector(diagnostic.NoLimit)
	for _, msg := range msgs {
		c.Collect(diagnostic.NewIssue(diagnostic.Error, clicode.CommandFailed, msg).WithDetail(clicode.DetailKeyExitCode, code).Build())
	}
	return c.Result(), true
}

// exitRank orders exit codes by severity: a usage error, then a failure outside the input, then a refusal of
// the input. The codes do not rank by number: a usage error, 2, is worse than an I/O failure, 3.
func exitRank(code int) int {
	switch code {
	case ExitUsage:
		return 3
	case ExitRuntime:
		return 2
	case ExitValidation:
		return 1
	default:
		return 0
	}
}

// worse returns the more severe of two exit codes, by [exitRank].
func worse(a, b int) int {
	if exitRank(b) > exitRank(a) {
		return b
	}
	return a
}

// JoinExitErrors folds several failures into one error carrying every message and the most severe exit code,
// or nil when none failed. A bare exit signal contributes its code and no message, so a list of bare signals
// joins to a bare signal.
func JoinExitErrors(errs ...error) error {
	worst := ExitOK
	var messages []error
	for _, err := range errs {
		if err == nil {
			continue
		}
		worst = worse(worst, ExitForError(err))
		if len(failureMessages(err)) > 0 {
			messages = append(messages, err)
		}
	}
	if worst == ExitOK {
		return nil
	}
	if len(messages) == 0 {
		return Exit(worst)
	}
	return &exitError{code: worst, err: joined(messages)}
}
