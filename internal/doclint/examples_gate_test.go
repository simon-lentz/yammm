package doclint_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/doclint"
)

// gateRow puts one block to a gate. Each report must name the block and hold wantMsg.
type gateRow struct {
	name        string
	block       doclint.Example
	wantChecked int
	wantReports int
	wantMsg     string
}

func runGate(t *testing.T, gate func(doclint.TB, []doclint.Example) int, rows []gateRow) {
	t.Helper()
	for _, tc := range rows {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var r recorder
			assert.Equal(t, tc.wantChecked, gate(&r, []doclint.Example{tc.block}))
			require.Len(t, r.msgs, tc.wantReports)
			for _, msg := range r.msgs {
				assert.Contains(t, msg, tc.block.Ref())
				assert.Contains(t, msg, tc.wantMsg)
			}
		})
	}
}

func TestAssertExamplesParse(t *testing.T) {
	t.Parallel()
	runGate(t, doclint.AssertExamplesParse, []gateRow{
		{name: "a fragment that parses", block: block(doclint.TagSnippet, "id UUID primary\n"), wantChecked: 1},
		{
			name:        "a fragment that does not parse",
			block:       block(doclint.TagSnippet, "id UUID primary required\n"),
			wantChecked: 1, wantReports: 1, wantMsg: "failed to parse",
		},
		{
			name:        "a second schema declaration",
			block:       block(doclint.TagSnippet, "schema \"a\"\nschema \"b\"\n"),
			wantChecked: 1, wantReports: 1, wantMsg: "failed to parse",
		},
		{
			name:        "an expression",
			block:       block(doclint.TagSnippet, "$self.name\n"),
			wantChecked: 1, wantReports: 1, wantMsg: "failed to parse",
		},
		// An invalid example may fail to parse.
		{name: "an invalid block is skipped", block: block(doclint.TagInvalid, "id UUID primary required\n")},
	})
}

const shadowed = "schema \"main\"\nabstract type Tracked {\n\tfirst_seen Timestamp required @writeOnce\n}\n" +
	"type Shadowed extends Tracked {\n\tid String primary\n\tfirst_seen Timestamp required\n}\n"

func TestAssertExamplesLoad(t *testing.T) {
	t.Parallel()
	runGate(t, doclint.AssertExamplesLoad, []gateRow{
		{name: "a clean block", block: block(doclint.TagSchema, "state String @index\n"), wantChecked: 1},
		{
			name:        "a block that fails to load",
			block:       block(doclint.TagSchema, "state String @nosuchannotation\n"),
			wantChecked: 1, wantReports: 1, wantMsg: "does not load clean",
		},
		{
			name:        "a block that draws a warning",
			block:       block(doclint.TagSchema, shadowed),
			wantChecked: 1, wantReports: 1, wantMsg: "W_ANNOTATION_SHADOWED",
		},
		{name: "a block of another tag is skipped", block: block(doclint.TagSnippet, "state String @nosuchannotation\n")},
	})
}

func TestAssertInvalidExamplesFail(t *testing.T) {
	t.Parallel()
	const (
		addressNoKey = "type Address {\n\tstreet String\n}\ntype P {\n\tid UUID primary\n\t*-> HOME (one) Address\n}\n"
		addressKeyed = "type Address {\n\tid UUID primary\n}\ntype P {\n\tid UUID primary\n\t*-> HOME (one) Address\n}\n"
	)
	runGate(t, doclint.AssertInvalidExamplesFail, []gateRow{
		{
			name:        "a block that fails with its named code",
			block:       block(doclint.TagInvalid, "// WRONG: E_SYNTAX\nid UUID primary required\n"),
			wantChecked: 1,
		},
		{
			name:        "a block that loads clean",
			block:       block(doclint.TagInvalid, "// WRONG: E_SYNTAX\nname String required\n"),
			wantChecked: 1, wantReports: 1, wantMsg: "loads CLEAN",
		},
		{
			name:        "a block that names no code",
			block:       block(doclint.TagInvalid, "// WRONG\nid UUID primary required\n"),
			wantChecked: 1, wantReports: 1, wantMsg: "names no diagnostic code",
		},
		// Such an example would still fail if its lesson stopped being true.
		{
			name:        "an error beside the named code",
			block:       block(doclint.TagInvalid, "// WRONG: E_INVALID_COMPOSITION_TARGET\n"+addressNoKey),
			wantChecked: 1, wantReports: 1, wantMsg: "[E_NO_PRIMARY_KEY E_INVALID_COMPOSITION_TARGET]",
		},
		{
			name:        "the named code alone",
			block:       block(doclint.TagInvalid, "// WRONG: E_INVALID_COMPOSITION_TARGET\n"+addressKeyed),
			wantChecked: 1,
		},
		// The named code is the first of the two the load draws.
		{
			name:        "an error after the named code",
			block:       block(doclint.TagInvalid, "// WRONG: E_NO_PRIMARY_KEY\n"+addressNoKey),
			wantChecked: 1, wantReports: 1, wantMsg: "[E_NO_PRIMARY_KEY E_INVALID_COMPOSITION_TARGET]",
		},
		{
			name:        "one code that is not the named one",
			block:       block(doclint.TagInvalid, "// WRONG: E_NO_PRIMARY_KEY\nid UUID primary required\n"),
			wantChecked: 1, wantReports: 1, wantMsg: "[E_SYNTAX]",
		},
		{
			name:        "an expression",
			block:       block(doclint.TagInvalid, "// WRONG: E_SYNTAX\n$self.name\n"),
			wantChecked: 1,
		},
		{
			name:        "a second schema declaration",
			block:       block(doclint.TagInvalid, "// WRONG: E_SYNTAX\nschema \"a\"\nschema \"b\"\n"),
			wantChecked: 1,
		},
		{name: "a block of another tag is skipped", block: block(doclint.TagSnippet, "// WRONG\nid UUID primary required\n")},
	})
}

func TestAssertExamplesDrawTheirCodes(t *testing.T) {
	t.Parallel()
	runGate(t, doclint.AssertExamplesDrawTheirCodes, []gateRow{
		// A warning reaches the gate through the load's warning callback, not its error.
		{
			name:        "a warning the load raises",
			block:       block(doclint.TagSchema, "// drops it: W_ANNOTATION_SHADOWED\n"+shadowed),
			wantChecked: 1,
		},
		{
			name:        "an error the load raises",
			block:       block(doclint.TagSnippet, "// parse error: E_SYNTAX\nid UUID primary required\n"),
			wantChecked: 1,
		},
		{
			name:        "a code the load does not raise",
			block:       block(doclint.TagSnippet, "// claims the wrong code: E_NO_PRIMARY_KEY\nid UUID primary required\n"),
			wantChecked: 1, wantReports: 1, wantMsg: "the loader reported [E_SYNTAX]",
		},
		{
			name:        "an expression",
			block:       block(doclint.TagSnippet, "// E_UNKNOWN_TYPE\n$self.name\n"),
			wantChecked: 1, wantReports: 1, wantMsg: "documents E_UNKNOWN_TYPE",
		},
		{name: "a block that names no code", block: block(doclint.TagSnippet, "id UUID primary required\n")},
		{name: "an invalid block is skipped", block: block(doclint.TagInvalid, "// WRONG: E_NO_PRIMARY_KEY\nid UUID primary required\n")},
	})
}

func block(tag, content string) doclint.Example {
	return doclint.Example{Tag: tag, Content: content, File: "test.md", Line: 1}
}
