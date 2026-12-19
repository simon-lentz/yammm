package cli

import (
	"bytes"
	"testing"

	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/schema"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/diagtest"
)

func TestExitForResult(t *testing.T) {
	t.Parallel()

	t.Run("ok result", func(t *testing.T) {
		t.Parallel()
		assert.Equal(t, ExitOK, ExitForResult(diag.Result{}))
	})

	t.Run("error result", func(t *testing.T) {
		t.Parallel()
		c := diag.NewCollector(diag.NoLimit)
		c.Collect(diag.NewIssue(diag.Error, instance.E_TYPE_MISMATCH, "test error").Build())
		assert.Equal(t, ExitValidation, ExitForResult(c.Result()))
	})
}

func TestRenderResult_Text(t *testing.T) {
	t.Parallel()

	c := diag.NewCollector(diag.NoLimit)
	c.Collect(diag.NewIssue(diag.Error, diag.E_INTERNAL, "something went wrong").Build())

	renderer := diag.NewRenderer()
	var buf bytes.Buffer
	err := RenderResult(&buf, renderer, FormatText, c.Result())
	require.NoError(t, err)
	assert.Contains(t, buf.String(), "something went wrong")
}

func TestRenderResult_JSON(t *testing.T) {
	t.Parallel()

	c := diag.NewCollector(diag.NoLimit)
	c.Collect(diag.NewIssue(diag.Error, diag.E_INTERNAL, "json test").Build())

	renderer := diag.NewRenderer()
	var buf bytes.Buffer
	err := RenderResult(&buf, renderer, FormatJSON, c.Result())
	require.NoError(t, err)
	assert.Contains(t, buf.String(), `"json test"`)
	assert.Contains(t, buf.String(), `"severity":"error"`)
}

func TestRenderResult_OKResultWritesNothing(t *testing.T) {
	t.Parallel()

	renderer := diag.NewRenderer()
	var buf bytes.Buffer
	err := RenderResult(&buf, renderer, FormatText, diag.Result{})
	require.NoError(t, err)
	assert.Empty(t, buf.String())
}

// truncatedResult collects total issues of one severity against a limit of limit.
func truncatedResult(severity diag.Severity, total, limit int) diag.Result {
	c := diag.NewCollector(limit)
	for i := range total {
		c.Collect(diag.NewIssue(severity, diag.E_INTERNAL,
			"issue "+string(rune('a'+i%26))).Build())
	}
	return c.Result()
}

func TestRenderResult_Text_SurfacesTruncation(t *testing.T) {
	t.Parallel()

	res := truncatedResult(diag.Error, 7, 5)
	require.True(t, res.LimitReached())

	renderer := diag.NewRenderer()
	var buf bytes.Buffer
	err := RenderResult(&buf, renderer, FormatText, res)
	require.NoError(t, err)
	assert.Contains(t, buf.String(), "2 more issue(s) dropped at an issue limit",
		"the text format must say how many issues fell past the limit")
}

func TestRenderResult_Text_SurfacesTruncationOnOKResult(t *testing.T) {
	t.Parallel()

	// The result is OK, and the drop must show beside the retained warnings.
	res := truncatedResult(diag.Warning, 7, 5)
	require.True(t, res.LimitReached())
	require.NoError(t, diagtest.Err(res))

	renderer := diag.NewRenderer()
	var buf bytes.Buffer
	err := RenderResult(&buf, renderer, FormatText, res)
	require.NoError(t, err)
	assert.Contains(t, buf.String(), "2 more issue(s) dropped at an issue limit",
		"truncation must not hide behind the no-errors early return")
}

func TestRenderResult_JSON_CarriesTruncationFields(t *testing.T) {
	t.Parallel()

	res := truncatedResult(diag.Error, 7, 5)

	renderer := diag.NewRenderer()
	var buf bytes.Buffer
	err := RenderResult(&buf, renderer, FormatJSON, res)
	require.NoError(t, err)
	assert.Contains(t, buf.String(), `"limitReached":true`)
	assert.Contains(t, buf.String(), `"droppedCount":2`)
}

func TestRenderResult_JSON_SurfacesTruncationOnOKResult(t *testing.T) {
	t.Parallel()

	// Without the truncation fields a machine consumer cannot tell this result from a clean one.
	res := truncatedResult(diag.Warning, 8, 6)
	require.True(t, res.LimitReached())
	require.NoError(t, diagtest.Err(res))

	renderer := diag.NewRenderer()
	var buf bytes.Buffer
	err := RenderResult(&buf, renderer, FormatJSON, res)
	require.NoError(t, err)
	assert.NotEmpty(t, buf.String(), "JSON output for a truncated result must not be empty")
	assert.Contains(t, buf.String(), `"limitReached":true`)
	assert.Contains(t, buf.String(), `"droppedCount":2`)
}

// Gating the render on error severity would hide every load warning.
func TestRenderResult_Text_RendersWarningOnlyResult(t *testing.T) {
	t.Parallel()

	c := diag.NewCollector(diag.NoLimit)
	c.Collect(diag.NewIssue(diag.Warning, schema.W_ANNOTATION_SHADOWED, "dropped an inherited annotation").Build())
	res := c.Result()
	require.NoError(t, diagtest.Err(res), "precondition: a warnings-only result is OK")

	renderer := diag.NewRenderer()
	var buf bytes.Buffer
	err := RenderResult(&buf, renderer, FormatText, res)
	require.NoError(t, err)
	assert.Contains(t, buf.String(), "dropped an inherited annotation")
}

func TestRenderResult_JSON_RendersWarningOnlyResult(t *testing.T) {
	t.Parallel()

	c := diag.NewCollector(diag.NoLimit)
	c.Collect(diag.NewIssue(diag.Warning, schema.W_ANNOTATION_SHADOWED, "dropped an inherited annotation").Build())

	renderer := diag.NewRenderer()
	var buf bytes.Buffer
	err := RenderResult(&buf, renderer, FormatJSON, c.Result())
	require.NoError(t, err)
	assert.Contains(t, buf.String(), `"severity":"warning"`)
}
