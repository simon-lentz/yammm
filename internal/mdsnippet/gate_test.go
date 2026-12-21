package mdsnippet_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/mdsnippet"
)

// gateRow puts one block to a gate. Each report must name the block and hold wantMsg.
type gateRow struct {
	name        string
	block       mdsnippet.Block
	wantChecked int
	wantReports int
	wantMsg     string
}

func runGate(t *testing.T, gate func(mdsnippet.TB, []mdsnippet.Block) int, rows []gateRow) {
	t.Helper()
	for _, tc := range rows {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var r recorder
			assert.Equal(t, tc.wantChecked, gate(&r, []mdsnippet.Block{tc.block}))
			require.Len(t, r.msgs, tc.wantReports)
			for _, msg := range r.msgs {
				assert.Contains(t, msg, tc.block.Ref())
				assert.Contains(t, msg, tc.wantMsg)
			}
		})
	}
}

func TestAssertParses(t *testing.T) {
	t.Parallel()
	runGate(t, mdsnippet.AssertParses, []gateRow{
		{name: "a fragment that parses", block: block(mdsnippet.TagSnippet, "id UUID primary\n"), wantChecked: 1},
		{
			name:        "a fragment that does not parse",
			block:       block(mdsnippet.TagSnippet, "id UUID primary required\n"),
			wantChecked: 1, wantReports: 1, wantMsg: "failed to parse",
		},
		{
			name:        "a second schema declaration",
			block:       block(mdsnippet.TagSnippet, "schema \"a\"\nschema \"b\"\n"),
			wantChecked: 1, wantReports: 1, wantMsg: "failed to parse",
		},
		{
			name:        "an expression",
			block:       block(mdsnippet.TagSnippet, "$self.name\n"),
			wantChecked: 1, wantReports: 1, wantMsg: "failed to parse",
		},
		// An invalid example may fail to parse.
		{name: "an invalid block is skipped", block: block(mdsnippet.TagInvalid, "id UUID primary required\n")},
	})
}

const shadowed = "schema \"main\"\nabstract type Tracked {\n\tfirst_seen Timestamp required @writeOnce\n}\n" +
	"type Shadowed extends Tracked {\n\tid String primary\n\tfirst_seen Timestamp required\n}\n"

func TestAssertLoads(t *testing.T) {
	t.Parallel()
	runGate(t, mdsnippet.AssertLoads, []gateRow{
		{name: "a clean block", block: block(mdsnippet.TagSchema, "state String @index\n"), wantChecked: 1},
		{
			name:        "a block that fails to load",
			block:       block(mdsnippet.TagSchema, "state String @nosuchannotation\n"),
			wantChecked: 1, wantReports: 1, wantMsg: "does not load clean",
		},
		{
			name:        "a block that draws a warning",
			block:       block(mdsnippet.TagSchema, shadowed),
			wantChecked: 1, wantReports: 1, wantMsg: "W_ANNOTATION_SHADOWED",
		},
		{name: "a block of another tag is skipped", block: block(mdsnippet.TagSnippet, "state String @nosuchannotation\n")},
	})
}

func TestAssertInvalid(t *testing.T) {
	t.Parallel()
	const (
		addressNoKey = "type Address {\n\tstreet String\n}\ntype P {\n\tid UUID primary\n\t*-> HOME (one) Address\n}\n"
		addressKeyed = "type Address {\n\tid UUID primary\n}\ntype P {\n\tid UUID primary\n\t*-> HOME (one) Address\n}\n"
	)
	runGate(t, mdsnippet.AssertInvalid, []gateRow{
		{
			name:        "a block that fails with its named code",
			block:       block(mdsnippet.TagInvalid, "// WRONG: E_SYNTAX\nid UUID primary required\n"),
			wantChecked: 1,
		},
		{
			name:        "a block that loads clean",
			block:       block(mdsnippet.TagInvalid, "// WRONG: E_SYNTAX\nname String required\n"),
			wantChecked: 1, wantReports: 1, wantMsg: "loads CLEAN",
		},
		{
			name:        "a block that names no code",
			block:       block(mdsnippet.TagInvalid, "// WRONG\nid UUID primary required\n"),
			wantChecked: 1, wantReports: 1, wantMsg: "names no diagnostic code",
		},
		// Such an example would still fail if its lesson stopped being true.
		{
			name:        "an error beside the named code",
			block:       block(mdsnippet.TagInvalid, "// WRONG: E_INVALID_COMPOSITION_TARGET\n"+addressNoKey),
			wantChecked: 1, wantReports: 1, wantMsg: "[E_NO_PRIMARY_KEY E_INVALID_COMPOSITION_TARGET]",
		},
		{
			name:        "the named code alone",
			block:       block(mdsnippet.TagInvalid, "// WRONG: E_INVALID_COMPOSITION_TARGET\n"+addressKeyed),
			wantChecked: 1,
		},
		// The named code is the first of the two the load draws.
		{
			name:        "an error after the named code",
			block:       block(mdsnippet.TagInvalid, "// WRONG: E_NO_PRIMARY_KEY\n"+addressNoKey),
			wantChecked: 1, wantReports: 1, wantMsg: "[E_NO_PRIMARY_KEY E_INVALID_COMPOSITION_TARGET]",
		},
		{
			name:        "one code that is not the named one",
			block:       block(mdsnippet.TagInvalid, "// WRONG: E_NO_PRIMARY_KEY\nid UUID primary required\n"),
			wantChecked: 1, wantReports: 1, wantMsg: "[E_SYNTAX]",
		},
		{
			name:        "an expression",
			block:       block(mdsnippet.TagInvalid, "// WRONG: E_SYNTAX\n$self.name\n"),
			wantChecked: 1,
		},
		{
			name:        "a second schema declaration",
			block:       block(mdsnippet.TagInvalid, "// WRONG: E_SYNTAX\nschema \"a\"\nschema \"b\"\n"),
			wantChecked: 1,
		},
		{name: "a block of another tag is skipped", block: block(mdsnippet.TagSnippet, "// WRONG\nid UUID primary required\n")},
	})
}

func TestAssertDocumentedDiagnostics(t *testing.T) {
	t.Parallel()
	runGate(t, mdsnippet.AssertDocumentedDiagnostics, []gateRow{
		// A warning reaches the gate through the load's warning callback, not its error.
		{
			name:        "a warning the load raises",
			block:       block(mdsnippet.TagSchema, "// drops it: W_ANNOTATION_SHADOWED\n"+shadowed),
			wantChecked: 1,
		},
		{
			name:        "an error the load raises",
			block:       block(mdsnippet.TagSnippet, "// parse error: E_SYNTAX\nid UUID primary required\n"),
			wantChecked: 1,
		},
		{
			name:        "a code the load does not raise",
			block:       block(mdsnippet.TagSnippet, "// claims the wrong code: E_NO_PRIMARY_KEY\nid UUID primary required\n"),
			wantChecked: 1, wantReports: 1, wantMsg: "the loader reported [E_SYNTAX]",
		},
		{
			name:        "an expression",
			block:       block(mdsnippet.TagSnippet, "// E_UNKNOWN_TYPE\n$self.name\n"),
			wantChecked: 1, wantReports: 1, wantMsg: "documents E_UNKNOWN_TYPE",
		},
		{name: "a block that names no code", block: block(mdsnippet.TagSnippet, "id UUID primary required\n")},
		{name: "an invalid block is skipped", block: block(mdsnippet.TagInvalid, "// WRONG: E_NO_PRIMARY_KEY\nid UUID primary required\n")},
	})
}
