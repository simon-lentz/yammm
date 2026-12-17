package docs_test

import (
	"testing"

	"github.com/simon-lentz/yammm/internal/doclint"
	"github.com/simon-lentz/yammm/internal/raceskip"
)

// snippetDecls declares each name the documentation's Go snippets use without declaring it.
const snippetDecls = `
var ctx context.Context
var s schema.Schema
var snap graph.Snapshot
var g *graph.Graph
var err error
var valids []instance.ValidInstance
var typeID schema.TypeID
var re *diag.ResultError
var logger *slog.Logger
var records []instance.RawInstance
var onWarning func(diag.Issue)
var warn func(diag.Issue)
var c cypher.Config
var t schema.Type
var constraintRecords []map[string]any
var indexRecords []map[string]any
var constraintRows []map[string]any
var indexRows []map[string]any
var constraints []neo4j.RemoteConstraint
var indexes []neo4j.RemoteIndex
var run func(string)
var tx interface{ Run(context.Context, string, map[string]any) (any, error) }
var model struct {
	SerializedSources func() map[string][]byte
	SerializedEntry   string
}
var issue diag.Issue
var span location.Span
var data map[string]any
var source string
var sources map[string][]byte
var entryPath string
var moduleRoot string
var dir string
var dtFieldNames map[schema.Property]string
var p schema.Property
type Person struct{}
type Region struct{}
`

func TestDocumentedGoSnippets(t *testing.T) {
	t.Parallel()
	raceskip.Skip(t)
	n := doclint.AssertSnippetsCompile(t, "..", doclint.SnippetRules{
		Imports: []string{"context", "errors", "fmt", "log", "log/slog", "os", "time"},
		Decls:   snippetDecls,
	})
	t.Logf("compiled %d fences and %d package-doc blocks", n.Fences, n.DocBlocks)
	// A shrunken walk would pass, and so would a package-doc block that stops parsing as Go.
	if n.Fences < 20 || n.DocBlocks < 19 {
		t.Errorf("compiled %d fences and %d package-doc blocks, want at least 20 and 19", n.Fences, n.DocBlocks)
	}
}
