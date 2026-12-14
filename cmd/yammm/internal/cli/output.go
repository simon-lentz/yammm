package cli

import (
	"fmt"
	"io"

	"golang.org/x/term"

	"github.com/simon-lentz/yammm/diag"
)

// OutputFormat is how diagnostic results are rendered: text, or under --json one JSON document.
type OutputFormat uint8

const (
	FormatText OutputFormat = iota
	FormatJSON
)

// IsTTY reports whether the given file descriptor is a terminal.
func IsTTY(fd uintptr) bool {
	return term.IsTerminal(int(fd))
}

// NewRenderer creates a diag.Renderer configured for CLI output. Colors and excerpts render only as text on a
// terminal. provider may be nil.
func NewRenderer(format OutputFormat, isTTY, noColor bool, provider diag.SourceProvider, moduleRoot string) *diag.Renderer {
	colorize := isTTY && format == FormatText && !noColor
	excerpts := isTTY && format == FormatText

	opts := []diag.Option{
		diag.WithColors(colorize),
		diag.WithExcerpts(excerpts),
	}

	if provider != nil {
		opts = append(opts, diag.WithSourceProvider(provider))
	}
	if moduleRoot != "" {
		opts = append(opts, diag.WithModuleRoot(moduleRoot))
	}

	return diag.NewRenderer(opts...)
}

// RenderResult writes result to w in format. JSON writes one document for every result, a clean one included.
// Text writes every retained issue, warnings too, and a note when the collector dropped issues.
func RenderResult(w io.Writer, renderer *diag.Renderer, format OutputFormat, result diag.Result) error {
	switch format {
	case FormatJSON:
		// An empty stream would read the same for a clean run and for a process that died before it rendered.
		return writeResultJSON(w, renderer, result)
	default:
		if result.Len() > 0 {
			if text := renderer.FormatResult(result); text != "" {
				if _, err := fmt.Fprintln(w, text); err != nil {
					return err
				}
			}
		}
		if result.LimitReached() {
			return writeTruncationNote(w, result)
		}
		return nil
	}
}

func writeResultJSON(w io.Writer, renderer *diag.Renderer, result diag.Result) error {
	data := renderer.FormatResultJSON(result)
	if _, err := w.Write(data); err != nil {
		return err
	}
	_, err := w.Write([]byte{'\n'})
	return err
}

func writeTruncationNote(w io.Writer, result diag.Result) error {
	_, err := fmt.Fprintf(w, "note: %s\n", result.TruncationNote())
	return err
}
