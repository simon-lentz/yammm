package format_test

import "testing"

// The blank line goes after the line on which the header or the last import ends, whatever lines the
// declaration spans.
func TestSource_PutsABlankLineAfterTheHeaderAndTheLastImport(t *testing.T) {
	t.Parallel()
	const body = "type T {\n\tid String primary\n}\n"
	checkLayouts(t, []layout{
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
	})
}
