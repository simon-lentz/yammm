package diag

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
)

// formatIssue renders one issue as text.
func formatIssue(r *Renderer, issue Issue) string {
	var sb strings.Builder
	r.formatIssueToBuilder(&sb, issue)
	return sb.String()
}

type mockSourceProvider struct {
	sources map[location.SourceID][]byte
}

func newMockSourceProvider() *mockSourceProvider {
	return &mockSourceProvider{
		sources: make(map[location.SourceID][]byte),
	}
}

func (m *mockSourceProvider) Add(source location.SourceID, content string) {
	m.sources[source] = []byte(content)
}

func (m *mockSourceProvider) Content(span location.Span) ([]byte, bool) {
	content, ok := m.sources[span.Source]
	return content, ok
}

func TestNewRenderer_Defaults(t *testing.T) {
	r := NewRenderer()

	issue := NewIssue(Error, E_SYNTAX, "test error").Build()
	output := formatIssue(r, issue)

	if !strings.Contains(output, "error") {
		t.Error("output should contain severity")
	}
	if !strings.Contains(output, "E_SYNTAX") {
		t.Error("output should contain code")
	}
	if !strings.Contains(output, "test error") {
		t.Error("output should contain message")
	}
}

func TestRenderer_WithSourceProvider_Nil(t *testing.T) {
	r := NewRenderer(WithSourceProvider(nil), WithExcerpts(true))

	source := yammmtest.Must(location.NewSourceID("test://file.yammm"))
	issue := NewIssue(Error, E_SYNTAX, "error").
		WithSpan(location.Span{Source: source, Start: location.Position{Line: 1, Column: 1}, End: location.Position{Line: 1, Column: 1}}).
		Build()

	output := formatIssue(r, issue)
	if output == "" {
		t.Error("output should not be empty")
	}
}

func TestRenderer_WithExcerpts(t *testing.T) {
	provider := newMockSourceProvider()
	source := yammmtest.Must(location.NewSourceID("test://file.yammm"))
	provider.Add(source, "line one\nline two\nline three\n")

	r := NewRenderer(
		WithSourceProvider(provider),
		WithExcerpts(true),
	)

	issue := NewIssue(Error, E_SYNTAX, "error on line 2").
		WithSpan(location.Span{
			Source: source,
			Start:  location.Position{Line: 2, Column: 1},
			End:    location.Position{Line: 2, Column: 5},
		}).
		Build()

	output := formatIssue(r, issue)

	if !strings.Contains(output, "line two") {
		t.Errorf("output should contain source line, got: %s", output)
	}
	if !strings.Contains(output, "^^^^") {
		t.Errorf("output should contain underline, got: %s", output)
	}
}

func TestRenderer_WithExcerpts_Disabled(t *testing.T) {
	provider := newMockSourceProvider()
	source := yammmtest.Must(location.NewSourceID("test://file.yammm"))
	provider.Add(source, "source content\n")

	r := NewRenderer(
		WithSourceProvider(provider),
		WithExcerpts(false),
	)

	issue := NewIssue(Error, E_SYNTAX, "error").
		WithSpan(location.Span{Source: source, Start: location.Position{Line: 1, Column: 1}, End: location.Position{Line: 1, Column: 1}}).
		Build()

	output := formatIssue(r, issue)

	if strings.Contains(output, "source content") {
		t.Error("excerpts should be disabled")
	}
}

func TestRenderer_WithColors(t *testing.T) {
	r := NewRenderer(WithColors(true))

	tests := []struct {
		severity Severity
		ansi     string
	}{
		{Fatal, "\033[1;31m"},
		{Error, "\033[1;31m"},
		{Warning, "\033[1;33m"},
		{Info, "\033[1;36m"},
		{Hint, "\033[1;32m"},
	}

	for _, tt := range tests {
		t.Run(tt.severity.String(), func(t *testing.T) {
			issue := NewIssue(tt.severity, E_SYNTAX, "message").Build()
			output := formatIssue(r, issue)

			if !strings.Contains(output, tt.ansi) {
				t.Errorf("output should contain ANSI code %q for %s", tt.ansi, tt.severity)
			}
			if !strings.Contains(output, "\033[0m") {
				t.Error("output should contain ANSI reset")
			}
		})
	}
}

func TestRenderer_WithColors_Disabled(t *testing.T) {
	r := NewRenderer(WithColors(false))

	issue := NewIssue(Error, E_SYNTAX, "error").Build()
	output := formatIssue(r, issue)

	if strings.Contains(output, "\033[") {
		t.Error("output should not contain ANSI codes when colors disabled")
	}
}

func TestRenderer_WithDistinguishFatal(t *testing.T) {
	issue := NewIssue(Fatal, E_INTERNAL, "internal fault").Build()

	r1 := NewRenderer()
	output1 := formatIssue(r1, issue)
	if !strings.HasPrefix(output1, "error[") {
		t.Errorf("Fatal should render as 'error' by default, got: %s", output1)
	}

	r2 := NewRenderer(WithDistinguishFatal(true))
	output2 := formatIssue(r2, issue)
	if !strings.HasPrefix(output2, "fatal[") {
		t.Errorf("Fatal should render as 'fatal' when distinguished, got: %s", output2)
	}
}

func TestRenderer_FormatIssue_Location(t *testing.T) {
	tests := []struct {
		name     string
		issue    Issue
		contains string
	}{
		{
			name: "with span",
			issue: NewIssue(Error, E_SYNTAX, "msg").
				WithSpan(location.Span{Source: yammmtest.Must(location.NewSourceID("test://a.yammm")), Start: location.Position{Line: 10, Column: 5}, End: location.Position{Line: 10, Column: 5}}).
				Build(),
			contains: "test://a.yammm:10:5",
		},
		{
			name: "with path only",
			issue: NewIssue(Error, E_SYNTAX, "msg").
				WithPath("data.json", "$.items[0]").
				Build(),
			contains: "data.json",
		},
	}

	r := NewRenderer()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			output := formatIssue(r, tt.issue)
			if !strings.Contains(output, tt.contains) {
				t.Errorf("output should contain %q, got: %s", tt.contains, output)
			}
		})
	}
}

func TestRenderer_FormatIssue_Hint(t *testing.T) {
	issue := NewIssue(Error, E_SYNTAX, "error message").
		WithHint("try doing X instead").
		Build()

	r := NewRenderer()
	output := formatIssue(r, issue)

	if !strings.Contains(output, "hint: try doing X instead") {
		t.Errorf("output should contain hint, got: %s", output)
	}
}

func TestRenderer_FormatIssue_Related(t *testing.T) {
	source := yammmtest.Must(location.NewSourceID("test://related.yammm"))
	issue := NewIssue(Error, E_DUPLICATE_TYPE, "type collision").
		WithRelated(RelatedInfo{
			Message: "first definition here",
			Span:    location.Span{Source: source, Start: location.Position{Line: 5, Column: 1}, End: location.Position{Line: 5, Column: 1}},
		}).
		Build()

	r := NewRenderer()
	output := formatIssue(r, issue)

	if !strings.Contains(output, "note: first definition here") {
		t.Errorf("output should contain related note, got: %s", output)
	}
	if !strings.Contains(output, "test://related.yammm:5:1") {
		t.Errorf("output should contain related location, got: %s", output)
	}
}

func TestRenderer_FormatResult(t *testing.T) {
	c := NewCollector(0)
	c.Collect(NewIssue(Error, E_SYNTAX, "first error").Build())
	c.Collect(NewIssue(Warning, E_INVALID_NAME, "warning").Build())
	c.Collect(NewIssue(Error, E_DUPLICATE_TYPE, "second error").Build())

	r := NewRenderer()
	output := r.FormatResult(c.Result())

	if !strings.Contains(output, "first error") {
		t.Error("output should contain first error")
	}
	if !strings.Contains(output, "warning") {
		t.Error("output should contain warning")
	}
	if !strings.Contains(output, "second error") {
		t.Error("output should contain second error")
	}
}

func TestRenderer_FormatResult_Empty(t *testing.T) {
	r := NewRenderer()
	output := r.FormatResult(Result{})

	if output != "" {
		t.Errorf("FormatResult(Result{}) should be empty, got: %q", output)
	}
}

// A blank line and the line after a final line ending exist and are empty.
func TestRenderer_extractLine(t *testing.T) {
	tests := []struct {
		name    string
		content string
		lineNum int
		want    string
		wantOK  bool
	}{
		{"first line", "line one\nline two\nline three", 1, "line one", true},
		{"middle line", "line one\nline two\nline three", 2, "line two", true},
		{"last line with newline", "line one\nline two\nline three\n", 3, "line three", true},
		{"last line without newline", "line one\nline two\nline three", 3, "line three", true},
		{"CRLF line endings", "line one\r\nline two\r\nline three", 2, "line two", true},
		{"CR only line endings", "line one\rline two\rline three", 2, "line two", true},
		{"a blank line", "line one\n\nline three", 2, "", true},
		{"the line after a final newline", "line one\n", 2, "", true},
		{"the line after a final CRLF", "line one\r\n", 2, "", true},
		{"empty content has one empty line", "", 1, "", true},
		{"single line no newline", "only line", 1, "only line", true},
		{"line out of range", "line one\nline two", 5, "", false},
		{"two past a final newline", "line one\n", 3, "", false},
		{"line zero", "line one", 0, "", false},
		{"negative line", "line one", -1, "", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := extractLine([]byte(tt.content), tt.lineNum)
			if got != tt.want || ok != tt.wantOK {
				t.Errorf("extractLine(%q, %d) = %q, %t; want %q, %t", tt.content, tt.lineNum, got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

func TestRenderer_Excerpt_PointSpan(t *testing.T) {
	provider := newMockSourceProvider()
	source := yammmtest.Must(location.NewSourceID("test://file.yammm"))
	provider.Add(source, "  token here\n")

	r := NewRenderer(
		WithSourceProvider(provider),
		WithExcerpts(true),
	)

	issue := NewIssue(Error, E_SYNTAX, "error").
		WithSpan(location.Span{Source: source, Start: location.Position{Line: 1, Column: 3}, End: location.Position{Line: 1, Column: 3}}).
		Build()

	output := formatIssue(r, issue)

	// A point is one caret, under the column it names.
	if want := "\n1 |   token here\n  |   ^"; !strings.HasSuffix(output, want) {
		t.Errorf("point span excerpt\n got %q\nwant suffix %q", output, want)
	}
}

func TestRenderer_Excerpt_RangeSpan(t *testing.T) {
	provider := newMockSourceProvider()
	source := yammmtest.Must(location.NewSourceID("test://file.yammm"))
	provider.Add(source, "  token here\n")

	r := NewRenderer(
		WithSourceProvider(provider),
		WithExcerpts(true),
	)

	issue := NewIssue(Error, E_SYNTAX, "error").
		WithSpan(location.Span{
			Source: source,
			Start:  location.Position{Line: 1, Column: 3},
			End:    location.Position{Line: 1, Column: 8},
		}).
		Build()

	output := formatIssue(r, issue)

	// Five carets, under columns 3 to 7. The end column is exclusive.
	if want := "\n  |   ^^^^^"; !strings.HasSuffix(output, want) {
		t.Errorf("range span excerpt\n got %q\nwant suffix %q", output, want)
	}
}

func TestRenderer_Excerpt_UnknownPosition(t *testing.T) {
	provider := newMockSourceProvider()
	source := yammmtest.Must(location.NewSourceID("test://file.yammm"))
	provider.Add(source, "content\n")

	r := NewRenderer(
		WithSourceProvider(provider),
		WithExcerpts(true),
	)

	// The span's position is unknown.
	issue := NewIssue(Error, E_SYNTAX, "error").
		WithSpan(location.Span{Source: source}).
		Build()

	output := formatIssue(r, issue)

	if strings.Contains(output, "content") {
		t.Error("should not show excerpt when position is unknown")
	}
}

func TestRenderer_Excerpt_SourceNotAvailable(t *testing.T) {
	provider := newMockSourceProvider()
	// The provider holds no content for the source.

	r := NewRenderer(
		WithSourceProvider(provider),
		WithExcerpts(true),
	)

	source := yammmtest.Must(location.NewSourceID("test://missing.yammm"))
	issue := NewIssue(Error, E_SYNTAX, "error").
		WithSpan(location.Span{Source: source, Start: location.Position{Line: 1, Column: 1}, End: location.Position{Line: 1, Column: 1}}).
		Build()

	output := formatIssue(r, issue)

	if output == "" {
		t.Error("should still produce basic output")
	}
}

func TestRenderer_CompleteOutput(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	source, err := location.SourceIDFromPath(filepath.Join(root, "src", "schema.yammm"))
	if err != nil {
		t.Fatal(err)
	}
	provider := newMockSourceProvider()
	provider.Add(source, "type User {\n  name: String\n  age: Int\n}\n")

	r := NewRenderer(
		WithSourceProvider(provider),
		WithExcerpts(true),
		WithModuleRoot(root),
	)

	issue := NewIssue(Error, E_DUPLICATE_TYPE, "type 'User' is already defined").
		WithSpan(location.Span{
			Source: source,
			Start:  location.Position{Line: 1, Column: 6},
			End:    location.Position{Line: 1, Column: 10},
		}).
		WithHint("consider renaming one of the types").
		WithRelated(RelatedInfo{
			Message: "first definition here",
			Span:    location.Span{Source: source, Start: location.Position{Line: 1, Column: 6}, End: location.Position{Line: 1, Column: 6}},
		}).
		Build()

	// The golden pins the rendered form whole: its layout and its ordering.
	yammmtest.Golden(t, "renderer_complete_output", []byte(formatIssue(r, issue)))
}

func TestRenderer_WriteLocation_SourceNameOnly(t *testing.T) {
	r := NewRenderer()

	issue := Issue{
		severity:   Error,
		code:       E_TYPE_MISMATCH,
		message:    "type error",
		sourceName: "data.json",
	}

	output := formatIssue(r, issue)

	if !strings.HasPrefix(output, "data.json:") {
		t.Errorf("output should start with SourceName 'data.json:', got:\n%s", output)
	}
	if strings.Contains(output, "<unknown>") {
		t.Errorf("output should not contain '<unknown>' when SourceName is set:\n%s", output)
	}
}

// A location is a span then its path, else a path after its source name, else a path, else a source name,
// else nothing.
func TestRenderer_WriteLocation_Precedence(t *testing.T) {
	r := NewRenderer()
	source := yammmtest.Must(location.NewSourceID("test://schema.yammm"))

	tests := []struct {
		name     string
		issue    Issue
		expected string
	}{
		{
			// A span names its document, so the source name is not repeated.
			name: "span then path, for a hybrid issue",
			issue: Issue{
				severity:   Error,
				code:       E_SYNTAX,
				message:    "test",
				span:       location.Span{Source: source, Start: location.Position{Line: 10, Column: 5}, End: location.Position{Line: 10, Column: 5}},
				sourceName: "data.json",
				path:       "$.foo",
			},
			expected: "test://schema.yammm:10:5 $.foo",
		},
		{
			name: "span alone when there is no path",
			issue: Issue{
				severity:   Error,
				code:       E_SYNTAX,
				message:    "test",
				span:       location.Span{Source: source, Start: location.Position{Line: 10, Column: 5}, End: location.Position{Line: 10, Column: 5}},
				sourceName: "data.json",
			},
			expected: "test://schema.yammm:10:5:",
		},
		{
			name: "path takes precedence over sourceName alone",
			issue: Issue{
				severity:   Error,
				code:       E_SYNTAX,
				message:    "test",
				sourceName: "data.json",
				path:       "$.foo",
			},
			expected: "data.json $.foo",
		},
		{
			name: "sourceName alone",
			issue: Issue{
				severity:   Error,
				code:       E_SYNTAX,
				message:    "test",
				sourceName: "data.json",
			},
			expected: "data.json:",
		},
		{
			name: "no location when nothing set",
			issue: Issue{
				severity: Error,
				code:     E_SYNTAX,
				message:  "test",
			},
			expected: "error[E_SYNTAX]: test",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			output := formatIssue(r, tt.issue)
			if !strings.HasPrefix(output, tt.expected) {
				t.Errorf("expected output to start with %q, got:\n%s", tt.expected, output)
			}
		})
	}
}
