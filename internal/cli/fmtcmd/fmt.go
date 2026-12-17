// Package fmtcmd is the yammm fmt command. It is not named fmt, which the standard library holds.
package fmtcmd

import (
	"bytes"
	"errors"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/cli"
	"github.com/simon-lentz/yammm/internal/format"
	"github.com/simon-lentz/yammm/internal/termtext"
)

func New() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "fmt [-l] [-w] <schema.yammm>...",
		Short: "Format schema files",
		Long: "Format .yammm schema files in canonical form, as gofmt formats Go.\n\n" +
			"With neither flag, fmt prints each formatted file to stdout. -l prints the path of each file whose " +
			"formatting differs and exits 0, as gofmt -l does, so a check reads the list and the exit code: " +
			"out=$(yammm fmt -l <schema.yammm>...) && test -z \"$out\". -w writes the formatted text back to each file that differs; " +
			"with -l it also prints that file's path. A file that does not parse exits 1.",
		Args: cobra.MinimumNArgs(1),
		RunE: cli.WithDiagnostics(run),
	}

	cmd.Flags().BoolP("list", "l", false,
		"print the path of each file whose formatting differs instead of the formatted text. "+
			"Line endings normalize to LF before formatting, so a CRLF file is listed")
	cmd.Flags().BoolP("write", "w", false, "write the formatted text back to each file that differs, instead of to stdout")

	return cmd
}

// run formats every path in argument order. A failure on one path does not stop the list, and the exit
// code is the most severe any path drew.
func run(cmd *cobra.Command, args []string, sink *cli.DiagnosticSink) error {
	list, _ := cmd.Flags().GetBool("list")
	write, _ := cmd.Flags().GetBool("write")

	// A syntax diagnostic names its file relative to where fmt was run.
	if wd, err := os.Getwd(); err == nil {
		sink.SetSource(nil, wd)
	}

	// Every operand is judged before any file is formatted, so a refused one leaves every file as it was.
	refusals := make([]error, 0, len(args))
	for _, path := range args {
		err := cli.CheckOperand("schema file", path)
		if err == nil && write {
			if rerr := cli.CheckRewrite(path, path); rerr != nil {
				err = cli.Runtime(rerr)
			}
		}
		refusals = append(refusals, err)
	}
	if err := cli.JoinExitErrors(refusals...); err != nil {
		return err
	}

	errs := make([]error, 0, len(args))
	for _, path := range args {
		errs = append(errs, fmtPath(cmd, sink, path, list, write))
		// A file's diagnostics reach a terminal before the next file's output.
		sink.Flush()
		if cmd.Context().Err() != nil {
			break
		}
	}
	return cli.JoinExitErrors(errs...)
}

// fmtPath formats one path. A syntax error is also a diagnostic, added to sink.
func fmtPath(cmd *cobra.Command, sink *cli.DiagnosticSink, path string, list, write bool) error {
	content, err := cli.ReadFile(cmd.Context(), path)
	if err != nil {
		return sink.AddFailure(err)
	}

	formatted, err := format.Source(content)
	if syntaxErr, ok := errors.AsType[*format.SyntaxError](err); ok {
		if result, ok := syntaxResult(path, content, syntaxErr.Issue); ok {
			sink.Add(result)
			return cli.Exit(cli.ExitForResult(result))
		}
	}
	if err != nil {
		return formatFailure(path, err)
	}

	if !list && !write {
		fmt.Fprintf(cmd.OutOrStdout(), "%s", formatted)
		return nil
	}
	if bytes.Equal(formatted, content) {
		return nil
	}
	if list {
		fmt.Fprintln(cmd.OutOrStdout(), termtext.String(path))
	}
	if write {
		return sink.AddFailure(cli.WriteFile(cmd.Context(), path, formatted))
	}
	return nil
}

// syntaxResult places the formatter's issue, which names no source, in the file at path, whose bytes are
// content. It reports false when the issue has no position.
func syntaxResult(path string, content []byte, iss diag.Issue) (diag.Result, bool) {
	if !iss.HasSpan() {
		return diag.Result{}, false
	}
	source := cli.SourceOf(path)
	span := iss.Span()
	span.Source = source
	span.Start.Offset = fileOffset(content, span.Start.Offset)
	span.End.Offset = fileOffset(content, span.End.Offset)
	c := diag.NewCollector(diag.NoLimit)
	c.Collect(diag.FromIssue(iss).WithSpan(span).Build())
	return c.Result(), true
}

// fileOffset returns the offset in content of the byte at offset in the text the formatter parsed, in which
// each CR LF is one LF. A lone CR keeps its one byte.
func fileOffset(content []byte, offset int) int {
	at := 0
	for range offset {
		if at+1 < len(content) && content[at] == '\r' && content[at+1] == '\n' {
			at++
		}
		at++
	}
	return at
}

// formatFailure maps a formatter error to an exit code. A refusal is the formatter's defect, not the input's,
// so it exits 3.
func formatFailure(path string, err error) error {
	if errors.Is(err, format.ErrNotPreserved) {
		return cli.Runtimef("%s: %v; the file is left unchanged", path, err)
	}
	return cli.Validationf("%s: %v", path, err)
}
