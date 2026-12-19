package diag

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/text/width"

	"github.com/simon-lentz/yammm/internal/termtext"
	"github.com/simon-lentz/yammm/location"
)

// An excerpt shows at most excerptCols runes of its source line, and excerptEllipsis marks each end it cuts.
const (
	excerptCols     = 120
	excerptEllipsis = "..."
)

// SourceProvider supplies the source text an excerpt shows.
type SourceProvider interface {
	// Content returns the text of the source that holds span, or (nil, false) when it has none.
	Content(span location.Span) ([]byte, bool)
}

type rendererConfig struct {
	provider         SourceProvider
	excerpts         bool
	moduleRoot       string
	colorize         bool
	distinguishFatal bool
}

// Option configures a [Renderer].
type Option func(*rendererConfig)

// WithSourceProvider sets where excerpts come from. A nil provider shows none.
func WithSourceProvider(p SourceProvider) Option {
	return func(c *rendererConfig) {
		c.provider = p
	}
}

// WithExcerpts shows or hides source excerpts, which also need [WithSourceProvider].
func WithExcerpts(on bool) Option {
	return func(c *rendererConfig) {
		c.excerpts = on
	}
}

// WithModuleRoot sets the root that text locations are written relative to, a host path. A source outside the
// root keeps its identity, and JSON output keeps each source's identity.
func WithModuleRoot(root string) Option {
	return func(c *rendererConfig) {
		c.moduleRoot = root
	}
}

// WithColors enables or disables ANSI colors in text output.
func WithColors(on bool) Option {
	return func(c *rendererConfig) {
		c.colorize = on
	}
}

// WithDistinguishFatal writes [Fatal] as "fatal" in text output, which otherwise writes "error". JSON output
// always writes "fatal".
func WithDistinguishFatal(distinguish bool) Option {
	return func(c *rendererConfig) {
		c.distinguishFatal = distinguish
	}
}

// Renderer formats a [Result] as text or JSON. [NewRenderer] makes one.
type Renderer struct {
	cfg  rendererConfig
	root location.SourceID // the module root as an identity; zero when unset or unresolvable
}

// NewRenderer returns a renderer that shows no excerpts and no colors unless opts ask for them.
func NewRenderer(opts ...Option) *Renderer {
	var cfg rendererConfig
	for _, opt := range opts {
		opt(&cfg)
	}
	r := &Renderer{cfg: cfg}
	if cfg.moduleRoot != "" {
		if root, err := location.SourceIDFromPath(cfg.moduleRoot); err == nil {
			r.root = root
		}
	}
	return r
}

// FormatResult formats res's issues as text, with a newline between them.
func (r *Renderer) FormatResult(res Result) string {
	var sb strings.Builder
	first := true
	for issue := range res.Issues() {
		if !first {
			sb.WriteString("\n")
		}
		r.formatIssueToBuilder(&sb, issue)
		first = false
	}
	return sb.String()
}

// formatIssueToBuilder writes every text of the issue through [termtext.String], so no schema or document
// text forges a second diagnostic or acts on the terminal.
func (r *Renderer) formatIssueToBuilder(sb *strings.Builder, issue Issue) {
	// An issue with no location has no prefix, as in JSON.
	if loc := r.location(issue.Span(), issue.SourceName(), issue.Path()); loc != "" {
		sb.WriteString(termtext.String(loc))
		sb.WriteString(": ")
	}

	r.writeSeverity(sb, issue.Severity())
	sb.WriteString("[")
	sb.WriteString(termtext.String(issue.Code().String()))
	sb.WriteString("]: ")

	sb.WriteString(termtext.String(issue.Message()))

	if hint := issue.Hint(); hint != "" {
		sb.WriteString("\n  hint: ")
		sb.WriteString(termtext.String(hint))
	}

	if r.cfg.excerpts && r.cfg.provider != nil && issue.HasSpan() {
		r.writeExcerpt(sb, issue)
	}

	for _, rel := range issue.Related() {
		sb.WriteString("\n  note: ")
		sb.WriteString(termtext.String(rel.Message))
		if loc := r.location(rel.Span, rel.SourceName, rel.Path); loc != "" {
			sb.WriteString("\n    --> ")
			sb.WriteString(termtext.String(loc))
		}
	}
}

// location renders a span and its path, else a source name and its path. A span names its document, so no
// source name stands beside one.
func (r *Renderer) location(span location.Span, sourceName, path string) string {
	switch {
	case !span.IsZero() && path != "":
		return r.formatSpanLocation(span) + " " + path
	case !span.IsZero():
		return r.formatSpanLocation(span)
	case path != "" && sourceName != "":
		return r.sourceName(sourceName) + " " + path
	case path != "":
		return path
	default:
		return r.sourceName(sourceName)
	}
}

// sourceName writes a source name relative to the root, as [Renderer.formatSpanLocation] writes a span's
// source. It reads text alone: a name under the root and a separator is relative, and the root itself is
// written whole.
func (r *Renderer) sourceName(name string) string {
	if r.root.IsZero() {
		return name
	}
	under := strings.TrimSuffix(r.root.String(), "/") + "/"
	if rel, ok := strings.CutPrefix(name, under); ok && rel != "" {
		return rel
	}
	return name
}

func (r *Renderer) formatSpanLocation(span location.Span) string {
	source := span.Source.String()
	if rel, ok := span.Source.Rel(r.root); ok && !strings.HasPrefix(rel, "../") {
		source = rel
	}
	if span.Start.IsValid() {
		return fmt.Sprintf("%s:%d:%d", source, span.Start.Line, span.Start.Column)
	}
	return source
}

func (r *Renderer) writeSeverity(sb *strings.Builder, sev Severity) {
	label := sev.String()

	if sev == Fatal && !r.cfg.distinguishFatal {
		label = "error"
	}

	if r.cfg.colorize {
		//exhaustive:enforce
		switch sev {
		case Fatal, Error:
			sb.WriteString("\033[1;31m")
			sb.WriteString(label)
			sb.WriteString("\033[0m")
		case Warning:
			sb.WriteString("\033[1;33m")
			sb.WriteString(label)
			sb.WriteString("\033[0m")
		case Info:
			sb.WriteString("\033[1;36m")
			sb.WriteString(label)
			sb.WriteString("\033[0m")
		case Hint:
			sb.WriteString("\033[1;32m")
			sb.WriteString(label)
			sb.WriteString("\033[0m")
		default:
			sb.WriteString(label)
		}
	} else {
		sb.WriteString(label)
	}
}

// writeExcerpt writes the span's first line under a gutter and marks the span under it, in terminal columns.
// A span that runs onto later lines is marked to the end of its first line.
func (r *Renderer) writeExcerpt(sb *strings.Builder, issue Issue) {
	span := issue.Span()
	if !span.Start.IsValid() {
		return
	}
	content, ok := r.cfg.provider.Content(span)
	if !ok {
		return
	}
	text, ok := extractLine(content, span.Start.Line)
	if !ok {
		return
	}
	line := []rune(text)
	for i, c := range line {
		line[i] = termtext.Rune(c)
	}

	// start may equal len(line): an end-of-line diagnostic points one past the last rune.
	start := span.Start.Column - 1
	if start < 0 || start > len(line) {
		return
	}
	end := start + 1
	switch {
	case span.End.Line > span.Start.Line:
		end = len(line)
	case span.End.Line == span.Start.Line && span.End.Column-1 > start:
		end = span.End.Column - 1
	}

	lo, hi := 0, len(line)
	if len(line) > excerptCols {
		lo = min(max(0, start-excerptCols/4), len(line)-excerptCols)
		hi = lo + excerptCols
	}

	var shown, marks strings.Builder
	if lo > 0 {
		shown.WriteString(excerptEllipsis)
		marks.WriteString(strings.Repeat(" ", len(excerptEllipsis)))
	}
	shown.WriteString(string(line[lo:hi]))
	if hi < len(line) {
		shown.WriteString(excerptEllipsis)
	}
	for _, c := range line[lo:start] {
		marks.WriteString(blankUnder(c))
	}
	// A tab inside the span is copied, so the marks end where the terminal draws the span's end.
	var under strings.Builder
	carets := 0
	for _, c := range line[start:max(start, min(end, hi))] {
		if c == '\t' {
			under.WriteByte('\t')
			continue
		}
		carets += runeCols(c)
		under.WriteString(strings.Repeat("^", runeCols(c)))
	}
	if carets == 0 {
		under.Reset()
		under.WriteString("^")
	}
	marks.WriteString(under.String())

	num := strconv.Itoa(span.Start.Line)
	gutter := strings.Repeat(" ", len(num))
	sb.WriteString("\n" + gutter + " |\n")
	sb.WriteString(num + " | " + shown.String() + "\n")
	sb.WriteString(gutter + " | " + marks.String())
}

// blankUnder returns what sits under c in the mark row. A tab stays a tab, so a terminal expands both alike.
func blankUnder(c rune) string {
	if c == '\t' {
		return "\t"
	}
	return strings.Repeat(" ", runeCols(c))
}

// runeCols returns the terminal columns c takes, by wcwidth's rule.
func runeCols(c rune) int {
	if unicode.In(c, unicode.Mn, unicode.Me, unicode.Cf) && c != 0xad || isConjoiningJamo(c) {
		return 0
	}
	switch width.LookupRune(c).Kind() {
	case width.EastAsianWide, width.EastAsianFullwidth:
		return 2
	default:
		return 1
	}
}

// isConjoiningJamo reports whether c is a Hangul medial vowel or final consonant, which a terminal draws
// inside the preceding syllable's cell.
func isConjoiningJamo(c rune) bool {
	return c >= 0x1160 && c <= 0x11ff || c >= 0xd7b0 && c <= 0xd7ff
}

// extractLine returns the nth line (1-based) of content without its line ending, and whether content has it.
// The empty line after a final line ending exists, so a position at the end of input has a line to show.
func extractLine(content []byte, n int) (string, bool) {
	if n < 1 {
		return "", false
	}
	line, start := 1, 0
	for i := 0; i < len(content); i++ {
		c := content[i]
		if c != '\n' && c != '\r' {
			continue
		}
		if line == n {
			return string(content[start:i]), true
		}
		if c == '\r' && i+1 < len(content) && content[i+1] == '\n' {
			i++
		}
		line++
		start = i + 1
	}
	if line == n {
		return string(content[start:]), true
	}
	return "", false
}
