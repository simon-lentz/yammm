package format

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The blank line goes after the line on which the header or the last import ends, whatever lines the
// declaration spans.
func TestSource_ABlankLineFollowsASplitHeaderAndTheLastSplitImport(t *testing.T) {
	t.Parallel()

	const body = "type T {\n\tid String primary\n}\n"
	for _, tt := range []struct {
		name, in, want string
	}{
		{
			"the header's name on its own line",
			"schema\n\"x\"\n" + body,
			"schema\n\"x\"\n\n" + body,
		},
		{
			"an import's path on its own line",
			"schema \"x\"\n\nimport\n\"./a\"\n" + body,
			"schema \"x\"\n\nimport\n\"./a\"\n\n" + body,
		},
		{
			"an import's alias on its own line",
			"schema \"x\"\n\nimport \"./a\"\nas a\n" + body,
			"schema \"x\"\n\nimport \"./a\"\nas a\n\n" + body,
		},
		{
			"a split import before the last",
			"schema \"x\"\n\nimport \"./a\"\nas a\nimport \"./b\"\n" + body,
			"schema \"x\"\n\nimport \"./a\"\nas a\nimport \"./b\"\n\n" + body,
		},
		{
			"a trailing comment on the import's last line",
			"schema \"x\"\n\nimport \"./a\"\nas a // c\n" + body,
			"schema \"x\"\n\nimport \"./a\"\nas a // c\n\n" + body,
		},
	} {
		got, err := formatText(tt.in)
		require.NoError(t, err, tt.name)
		assert.Equal(t, tt.want, got, tt.name)
	}
}
