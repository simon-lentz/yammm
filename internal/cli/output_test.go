package cli_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/cli"
	"github.com/simon-lentz/yammm/schema"
)

func TestRenderResult(t *testing.T) {
	t.Parallel()
	truncated := func(severity diag.Severity) diag.Result {
		c := diag.NewCollector(1)
		for _, message := range []string{"a", "b", "c"} {
			c.Collect(diag.NewIssue(severity, schema.W_ANNOTATION_SHADOWED, message).Build())
		}
		return c.Result()
	}
	for _, c := range []struct {
		name       string
		result     diag.Result
		text, json string
	}{
		{"a clean result", diag.Result{}, "", `{"issues":[]}`},
		{
			"an error", oneIssue(diag.Error, diag.E_INTERNAL, "something went wrong"),
			"error[E_INTERNAL]: something went wrong\n",
			`{"issues":[{"severity":"error","code":"E_INTERNAL","message":"something went wrong"}]}`,
		},
		{
			"a warning alone", oneIssue(diag.Warning, schema.W_ANNOTATION_SHADOWED, "dropped an inherited annotation"),
			"warning[W_ANNOTATION_SHADOWED]: dropped an inherited annotation\n",
			`{"issues":[{"severity":"warning","code":"W_ANNOTATION_SHADOWED","message":"dropped an inherited annotation"}]}`,
		},
		{
			"a truncated result of errors", truncated(diag.Error),
			"error[W_ANNOTATION_SHADOWED]: a\nnote: 2 more issue(s) dropped at an issue limit; resolve issues and re-run to see the rest\n",
			`{"issues":[{"severity":"error","code":"W_ANNOTATION_SHADOWED","message":"a"}],"limitReached":true,"droppedCount":2}`,
		},
		{
			"a truncated result of warnings", truncated(diag.Warning),
			"warning[W_ANNOTATION_SHADOWED]: a\nnote: 2 more issue(s) dropped at an issue limit; resolve issues and re-run to see the rest\n",
			`{"issues":[{"severity":"warning","code":"W_ANNOTATION_SHADOWED","message":"a"}],"limitReached":true,"droppedCount":2}`,
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			for format, want := range map[cli.OutputFormat]string{cli.FormatText: c.text, cli.FormatJSON: c.json + "\n"} {
				var out strings.Builder
				require.NoError(t, cli.RenderResult(&out, diag.NewRenderer(), format, c.result))
				assert.Equal(t, want, out.String())
			}
		})
	}
}

// failingWriter fails every write.
type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("write failed") }

func TestRenderResult_ReturnsAFailedWrite(t *testing.T) {
	t.Parallel()
	for _, format := range []cli.OutputFormat{cli.FormatText, cli.FormatJSON} {
		err := cli.RenderResult(failingWriter{}, diag.NewRenderer(), format, oneIssue(diag.Error, diag.E_INTERNAL, "x"))
		require.EqualError(t, err, "write failed")
	}
}
