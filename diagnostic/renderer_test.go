package diagnostic_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

// render returns the text of one issue.
func render(issue diagnostic.Issue, opts ...diagnostic.Option) string {
	return diagnostic.NewRenderer(opts...).FormatResult(collected(diagnostic.NoLimit, issue))
}

// sources is a [diagnostic.SourceProvider] over text.
type sources map[location.SourceID]string

func (s sources) Content(span location.Span) ([]byte, bool) {
	content, ok := s[span.Source]
	return []byte(content), ok
}

func TestRenderer_FormatResult(t *testing.T) {
	t.Parallel()
	assert.Empty(t, diagnostic.NewRenderer().FormatResult(diagnostic.Result{}))

	span := rangeAt(1, 6, 1, 10)
	res := collected(diagnostic.NoLimit,
		build(diagnostic.Warning, diagnostic.E_INTERNAL, "second"),
		syntaxError().
			WithSpan(span).
			WithPath("data.json", "$.a").
			WithHint("rename it").
			WithRelated(diagnostic.RelatedInfo{Span: spanAt(3, 1), Message: "first"}, diagnostic.RelatedInfo{Message: "nowhere"}).
			WithDetail("type", "User").
			Build(),
	)
	r := diagnostic.NewRenderer(diagnostic.WithSourceProvider(sources{span.Source: "type User {\n  id String\n}\n"}), diagnostic.WithExcerpts(true))
	assert.Equal(t, strings.Join([]string{
		"test://schema.yammm:1:6 $.a: error[E_SYNTAX]: m",
		"  hint: rename it",
		"  |",
		"1 | type User {",
		"  |      ^^^^",
		"  note: first",
		"    --> test://schema.yammm:3:1",
		"  note: nowhere",
		"warning[E_INTERNAL]: second",
	}, "\n"), r.FormatResult(res))
}

func TestRenderer_WritesTheSeverity(t *testing.T) {
	t.Parallel()
	for _, row := range []struct {
		severity diagnostic.Severity
		color    string
		label    string
		fatal    string // the label under WithDistinguishFatal
	}{
		{diagnostic.Fatal, "\x1b[1;31m", "error", "fatal"},
		{diagnostic.Error, "\x1b[1;31m", "error", "error"},
		{diagnostic.Warning, "\x1b[1;33m", "warning", "warning"},
		{diagnostic.Info, "\x1b[1;36m", "info", "info"},
		{diagnostic.Hint, "\x1b[1;32m", "hint", "hint"},
	} {
		issue := build(row.severity, diagnostic.E_INTERNAL, "m")
		const rest = "[E_INTERNAL]: m"
		assert.Equal(t, row.label+rest, render(issue))
		assert.Equal(t, row.label+rest, render(issue, diagnostic.WithColors(false), diagnostic.WithDistinguishFatal(false)))
		assert.Equal(t, row.fatal+rest, render(issue, diagnostic.WithDistinguishFatal(true)))
		assert.Equal(t, row.color+row.label+"\x1b[0m"+rest, render(issue, diagnostic.WithColors(true)))
		assert.Equal(t, row.color+row.fatal+"\x1b[0m"+rest, render(issue, diagnostic.WithColors(true), diagnostic.WithDistinguishFatal(true)))
	}
}

// A related entry is placed as its issue is. A span names its document, so no source name stands beside one.
func TestRenderer_PlacesAnIssueAndItsNotesAlike(t *testing.T) {
	t.Parallel()
	for _, row := range []struct {
		span             location.Span
		sourceName, path string
		want             string
	}{
		{location.Span{}, "", "", ""},
		{spanAt(5, 2), "", "", "test://schema.yammm:5:2"},
		{spanAt(5, 2), "", "$.a", "test://schema.yammm:5:2 $.a"},
		{spanAt(5, 2), "data.json", "", "test://schema.yammm:5:2"},
		{spanAt(5, 2), "data.json", "$.a", "test://schema.yammm:5:2 $.a"},
		{location.Span{Source: spanAt(1, 1).Source}, "", "", "test://schema.yammm"},
		{location.Span{}, "data.json", "$.a", "data.json $.a"},
		{location.Span{}, "data.json", "", "data.json"},
		{location.Span{}, "", "$.a", "$.a"},
	} {
		issue := syntaxError().WithSpan(row.span).WithPath(row.sourceName, row.path).
			WithRelated(diagnostic.RelatedInfo{Span: row.span, SourceName: row.sourceName, Path: row.path, Message: "n"}).
			Build()
		want := "error[E_SYNTAX]: m\n  note: n"
		if row.want != "" {
			want = row.want + ": " + want + "\n    --> " + row.want
		}
		assert.Equal(t, want, render(issue))
	}
}

// Text the schema or the data wrote forges no second diagnostic and does not act on the terminal.
func TestRenderer_WritesNoControlCharacter(t *testing.T) {
	t.Parallel()
	const forged, shown = "x\nb.yammm:1:1: error[E_SYNTAX]: forged\x1b[31m", "x␊b.yammm:1:1: error[E_SYNTAX]: forged␛[31m"
	const bare = "error[E_SYNTAX]: m"
	for name, row := range map[string]struct {
		issue diagnostic.Issue
		want  string
	}{
		"a message":     {diagnostic.NewIssue(diagnostic.Error, schema.E_SYNTAX, forged).Build(), "error[E_SYNTAX]: " + shown},
		"a hint":        {syntaxError().WithHint(forged).Build(), bare + "\n  hint: " + shown},
		"a note":        {syntaxError().WithRelated(diagnostic.RelatedInfo{Message: forged}).Build(), bare + "\n  note: " + shown},
		"a source name": {syntaxError().WithPath(forged, "").Build(), shown + ": " + bare},
		"a path":        {syntaxError().WithPath("data.json", forged).Build(), "data.json " + shown + ": " + bare},
		"a path beside a span": {
			syntaxError().WithSpan(spanAt(1, 1)).WithPath("", forged).Build(),
			"test://schema.yammm:1:1 " + shown + ": " + bare,
		},
		"a note's place": {
			syntaxError().WithRelated(diagnostic.RelatedInfo{SourceName: forged, Path: forged, Message: "n"}).Build(),
			bare + "\n  note: n\n    --> " + shown + " " + shown,
		},
	} {
		assert.Equal(t, row.want, render(row.issue), name)
	}
}

// A file's name can hold any byte the host allows.
func TestRenderer_WritesNoControlCharacterOfAFileName(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Windows refuses a control character in a file name")
	}
	root := t.TempDir()
	id, err := location.SourceIDFromPath(filepath.Join(root, "a\x1b[31m\nb.yammm"))
	require.NoError(t, err)
	span := location.Span{Source: id, Start: location.Position{Line: 1, Column: 1}, End: location.Position{Line: 1, Column: 1}}
	issue := syntaxError().WithSpan(span).WithRelated(diagnostic.RelatedInfo{Span: span, Message: "n"}).Build()
	assert.Equal(t, "a␛[31m␊b.yammm:1:1: error[E_SYNTAX]: m\n  note: n\n    --> a␛[31m␊b.yammm:1:1", render(issue, diagnostic.WithModuleRoot(root)))
}

// A source under the root is written relative to it, whatever bytes the host gives the root, whether a span
// or a source name names it.
func TestRenderer_WithModuleRoot(t *testing.T) {
	t.Parallel()
	base, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	under := func(names ...string) string { return filepath.Join(append([]string{base}, names...)...) }
	for _, dir := range []string{"plain", "p", "pq", "target", "cased", "cafe\u0301"} {
		require.NoError(t, os.Mkdir(under(dir), 0o750))
	}
	require.NoError(t, os.WriteFile(under("plain", "file.yammm"), nil, 0o600))
	linkErr := os.Symlink(under("target"), under("link"))
	wd, err := os.Getwd()
	require.NoError(t, err)
	relative, relErr := filepath.Rel(wd, under("plain"))

	for _, row := range []struct {
		name       string
		root, file string
		want       string // the file's own identity when empty
		skip       bool
	}{
		{"the root as the host spells it", under("plain"), under("plain", "a.yammm"), "a.yammm", false},
		{"a source below the root", under("plain"), under("plain", "sub", "a.yammm"), "sub/a.yammm", false},
		{"a root with a trailing separator", under("plain") + string(filepath.Separator), under("plain", "a.yammm"), "a.yammm", false},
		{"a directory whose name starts with two dots", under("plain"), under("plain", "..x", "a.yammm"), "..x/a.yammm", false},
		{"a root directory with a decomposed name", under("cafe\u0301"), under("cafe\u0301", "a.yammm"), "a.yammm", false},
		{"a relative root", relative, under("plain", "a.yammm"), "a.yammm", relErr != nil},
		{"a root reached through a symlink", under("link"), under("target", "a.yammm"), "a.yammm", linkErr != nil},
		{"a root typed in another case", under("CASED"), under("cased", "a.yammm"), "a.yammm", !yammmtest.CaseFoldingFilesystem(t, base)},
		{"a root of /", "/", under("a.yammm"), strings.TrimPrefix(filepath.ToSlash(under("a.yammm")), "/"), runtime.GOOS == "windows"},
		{"a file given as the root", under("plain", "file.yammm"), under("plain", "file.yammm"), "", false},
		{"a sibling directory that shares the root's prefix", under("p"), under("pq", "a.yammm"), "", false},
		{"no module root", "", under("plain", "a.yammm"), "", false},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			if row.skip {
				t.Skip("this host has no such root")
			}
			id, err := location.SourceIDFromPath(row.file)
			require.NoError(t, err)
			want := row.want
			if want == "" {
				want = id.String()
			}
			span := location.Span{Source: id, Start: location.Position{Line: 1, Column: 1}, End: location.Position{Line: 1, Column: 1}}
			assert.Equal(t, want+":1:1: error[E_SYNTAX]: m\n  note: n\n    --> "+want+":1:1",
				render(syntaxError().WithSpan(span).WithRelated(diagnostic.RelatedInfo{Span: span, Message: "n"}).Build(), diagnostic.WithModuleRoot(row.root)))
			// An issue about a whole data file has a source name and no span.
			assert.Equal(t, want+" $: error[E_SYNTAX]: m", render(syntaxError().WithPath(id.String(), "$").Build(), diagnostic.WithModuleRoot(row.root)))
		})
	}
	assert.Equal(t, "test://schema.yammm:1:1: error[E_SYNTAX]: m", render(syntaxError().WithSpan(spanAt(1, 1)).Build(), diagnostic.WithModuleRoot(base)))
}

// A source name is read as text: one under the root is written relative to it, and the root itself whole.
func TestRenderer_WithModuleRootReadsASourceNameAsText(t *testing.T) {
	t.Parallel()
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	id, err := location.SourceIDFromPath(root)
	require.NoError(t, err)
	for name, want := range map[string]string{
		id.String() + "/sub/../out.dat": "sub/../out.dat",
		id.String() + "/":               id.String() + "/",
		id.String():                     id.String(),
		"elsewhere/out.dat":             "elsewhere/out.dat",
	} {
		assert.Equal(t, want+" $: error[E_SYNTAX]: m", render(syntaxError().WithPath(name, "$").Build(), diagnostic.WithModuleRoot(root)))
	}
}

func rangeAt(startLine, startColumn, endLine, endColumn int) location.Span {
	span := spanAt(startLine, startColumn)
	span.End = spanAt(endLine, endColumn).End
	return span
}

// excerptOf is the excerpt of line num, whose text is shown over marks.
func excerptOf(num, text, marks string) string {
	gutter := strings.Repeat(" ", len(num))
	return "\n" + gutter + " |\n" + num + " | " + text + "\n" + gutter + " | " + marks
}

func renderExcerpt(content string, span location.Span) string {
	return render(syntaxError().WithSpan(span).Build(),
		diagnostic.WithSourceProvider(sources{span.Source: content}), diagnostic.WithExcerpts(true))
}

// The mark row gives each rune the columns the terminal draws it in, and copies each tab.
func TestRenderer_ExcerptMarksSitUnderTheText(t *testing.T) {
	t.Parallel()
	for _, row := range []struct {
		name    string
		content string
		span    location.Span
		want    string
	}{
		{"a range under plain text", "type User {\n", rangeAt(1, 6, 1, 10), excerptOf("1", "type User {", "     ^^^^")},
		{"a point is one caret", "  token here\n", spanAt(1, 3), excerptOf("1", "  token here", "  ^")},
		{"a tab is copied into the mark row", "\t\tname String\n", rangeAt(1, 3, 1, 7), excerptOf("1", "\t\tname String", "\t\t^^^^")},
		{"a tab inside the span is copied between the carets", "a\tb x\n", rangeAt(1, 1, 1, 4), excerptOf("1", "a\tb x", "^\t^")},
		{"a point on a tab is one caret", "a\tb x\n", spanAt(1, 2), excerptOf("1", "a\tb x", " ^")},
		{"a span over only tabs is one caret", "a\t\tb x\n", rangeAt(1, 2, 1, 4), excerptOf("1", "a\t\tb x", " ^")},
		{"a span over only a combining mark is one caret", "é x\n", rangeAt(1, 2, 1, 3), excerptOf("1", "é x", " ^")},
		{"a wide rune before the span takes two columns", "a \u6f22\u5b57 b\n", spanAt(1, 6), excerptOf("1", "a \u6f22\u5b57 b", "       ^")},
		{"a wide rune under the span takes two carets", "a \u6f22\u5b57 b\n", rangeAt(1, 3, 1, 5), excerptOf("1", "a \u6f22\u5b57 b", "  ^^^^")},
		{"a fullwidth rune before the span takes two columns", "\uff21 x\n", spanAt(1, 3), excerptOf("1", "\uff21 x", "   ^")},
		{"a combining mark takes no column", "cafe\u0301 x\n", spanAt(1, 7), excerptOf("1", "cafe\u0301 x", "     ^")},
		{"an enclosing mark takes no column", "o\u20dd x\n", spanAt(1, 4), excerptOf("1", "o\u20dd x", "  ^")},
		{"a zero-width joiner takes no column", "\U0001f468\u200d\U0001f469 x\n", spanAt(1, 5), excerptOf("1", "\U0001f468\u200d\U0001f469 x", "     ^")},
		{"a soft hyphen takes one column", "a\u00adb x\n", spanAt(1, 5), excerptOf("1", "a\u00adb x", "    ^")},
		{"a conjoining Hangul vowel and final consonant take no column", "\u1100\u1161\u11a8 x\n", spanAt(1, 5), excerptOf("1", "\u1100\u1161\u11a8 x", "   ^")},
		{"an extended Hangul vowel and final consonant take no column", "\u1100\ud7b0\ud7cb x\n", spanAt(1, 5), excerptOf("1", "\u1100\ud7b0\ud7cb x", "   ^")},
		{"a C0 control shows as its control picture", "a\x1bb x\n", spanAt(1, 5), excerptOf("1", "a\u241bb x", "    ^")},
		{"DEL shows as its control picture", "a\x7fb x\n", spanAt(1, 5), excerptOf("1", "a\u2421b x", "    ^")},
		{"a C1 control shows as the replacement character", "a\u009bb x\n", spanAt(1, 5), excerptOf("1", "a\ufffdb x", "    ^")},
		{"a bidirectional override shows as the replacement character", "a\u202eb x\n", spanAt(1, 5), excerptOf("1", "a\ufffdb x", "    ^")},
		{"the first bidirectional isolate shows as the replacement character", "a\u2066b x\n", spanAt(1, 5), excerptOf("1", "a\ufffdb x", "    ^")},
		{"the last bidirectional isolate shows as the replacement character", "a\u2069b x\n", spanAt(1, 5), excerptOf("1", "a\ufffdb x", "    ^")},
		{"the Arabic letter mark shows as the replacement character", "a\u061cb x\n", spanAt(1, 5), excerptOf("1", "a\ufffdb x", "    ^")},
		{"an invalid UTF-8 byte shows as the replacement character", "a\xffb x\n", spanAt(1, 5), excerptOf("1", "a\ufffdb x", "    ^")},
		{"the column one past the line's end takes a caret", "type A {\n", spanAt(1, 9), excerptOf("1", "type A {", "        ^")},
		{"a span ending past its line's end is marked to the line's end", "type A {\n", rangeAt(1, 6, 1, 20), excerptOf("1", "type A {", "     ^^^")},
		{"a span starting past the column after its line's end renders no excerpt", "type A {\n", spanAt(1, 20), ""},
		{"a span onto a later line is marked to the end of its first line", "type A {\n\tid String\n}\n", rangeAt(1, 6, 2, 4), excerptOf("1", "type A {", "     ^^^")},
		{"a span onto a later line, ending past its start column, is marked the same", "type A {\n\tid String\n}\n", rangeAt(1, 6, 2, 20), excerptOf("1", "type A {", "     ^^^")},
		{"a blank line renders", "a\n\nb\n", spanAt(2, 1), excerptOf("2", "", "^")},
		{"the line after a final newline renders", "type A {\n", spanAt(2, 1), excerptOf("2", "", "^")},
		{"a CRLF line renders without its line ending", "a\r\nbc x\r\n", spanAt(2, 4), excerptOf("2", "bc x", "   ^")},
		{"a bare CR ends a line", "line one\rline two\rline three", spanAt(2, 1), excerptOf("2", "line two", "^")},
		{"the last line needs no line ending", "line one\nline two", spanAt(2, 6), excerptOf("2", "line two", "     ^")},
		{"the line after a final CRLF renders", "line one\r\n", spanAt(2, 1), excerptOf("2", "", "^")},
		{"empty content has one empty line", "", spanAt(1, 1), excerptOf("1", "", "^")},
		{"a line past the last renders no excerpt", "line one\nline two", spanAt(5, 1), ""},
		{"the second line after a final newline renders no excerpt", "line one\n", spanAt(3, 1), ""},
		{"a position with no column renders no excerpt", "content\n", spanAt(1, 0), ""},
		{"a source with no position renders no excerpt", "content\n", location.Span{Source: spanAt(1, 1).Source}, ""},
		{"a two-digit line number widens every gutter row", strings.Repeat("\n", 9) + "xyz\n", rangeAt(10, 1, 10, 4), excerptOf("10", "xyz", "^^^")},
	} {
		_, excerpt, _ := strings.Cut(renderExcerpt(row.content, row.span), "error[E_SYNTAX]: m")
		assert.Equal(t, row.want, excerpt, row.name)
	}
}

// A line over 120 runes is cut to a window that starts 30 runes before the span, with "..." at each cut end.
func TestRenderer_ExcerptOfALongLineShowsTheSpan(t *testing.T) {
	t.Parallel()
	a, b := func(n int) string { return strings.Repeat("a", n) }, func(n int) string { return strings.Repeat("b", n) }
	marks := func(blanks, carets int) string { return strings.Repeat(" ", blanks) + strings.Repeat("^", carets) }
	for _, row := range []struct {
		name        string
		line        string
		span        location.Span
		text, marks string
	}{
		{"a line of 120 runes is shown whole", a(119) + "X", spanAt(1, 120), a(119) + "X", marks(119, 1)},
		{"a span near the start", a(9) + "X" + b(190), spanAt(1, 10), a(9) + "X" + b(110) + "...", marks(9, 1)},
		{"a span in the middle", a(199) + "X" + b(200), spanAt(1, 200), "..." + a(30) + "X" + b(89) + "...", marks(33, 1)},
		{"a span near the end", a(149) + "X" + b(50), spanAt(1, 150), "..." + a(69) + "X" + b(50), marks(72, 1)},
		{"a span on the last rune", a(199) + "X", spanAt(1, 200), "..." + a(119) + "X", marks(122, 1)},
		{"a range past the window's end", a(149) + strings.Repeat("X", 100) + b(151), rangeAt(1, 150, 1, 250), "..." + a(30) + strings.Repeat("X", 90) + "...", marks(33, 90)},
	} {
		_, excerpt, _ := strings.Cut(renderExcerpt(row.line+"\n", row.span), "error[E_SYNTAX]: m")
		assert.Equal(t, excerptOf("1", row.text, row.marks), excerpt, row.name)
	}
}

func TestRenderer_ShowsNoExcerptUnlessAskedAndAble(t *testing.T) {
	t.Parallel()
	text := diagnostic.WithSourceProvider(sources{spanAt(1, 1).Source: "content\n"})
	for name, opts := range map[string][]diagnostic.Option{
		"no option":                      nil,
		"excerpts not asked for":         {text},
		"excerpts turned off":            {text, diagnostic.WithExcerpts(true), diagnostic.WithExcerpts(false)},
		"no provider":                    {diagnostic.WithExcerpts(true)},
		"a nil provider":                 {diagnostic.WithSourceProvider(nil), diagnostic.WithExcerpts(true)},
		"a provider without the content": {diagnostic.WithSourceProvider(sources{}), diagnostic.WithExcerpts(true)},
	} {
		assert.Equal(t, "test://schema.yammm:1:1: error[E_SYNTAX]: m", render(syntaxError().WithSpan(spanAt(1, 1)).Build(), opts...), name)
	}
	assert.Equal(t, "error[E_SYNTAX]: m", render(syntaxError().Build(), text, diagnostic.WithExcerpts(true)))
}
