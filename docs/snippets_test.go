package docs_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/internal/doclint"
	"github.com/simon-lentz/yammm/internal/raceskip"
)

func TestDocumentedGoSnippets(t *testing.T) {
	t.Parallel()
	raceskip.Skip(t)
	n := doclint.AssertSnippetsCompile(t, "..", doclint.SnippetRules{
		Imports: []string{"context", "errors", "fmt", "log", "log/slog", "os", "time"},
		Decls: `
var ctx context.Context
var s schema.Schema
var snap graph.Snapshot
var g *graph.Graph
var err error
var valids []instance.ValidInstance
var typeID schema.TypeID
var re *diagnostic.ResultError
var logger *slog.Logger
var records []instance.RawInstance
var onWarning func(diagnostic.Issue)
var warn func(diagnostic.Issue)
var c cypher.Config
var t schema.Type
var constraintRecords []map[string]any
var indexRecords []map[string]any
var constraintRows []map[string]any
var indexRows []map[string]any
var constraints []neo4j.RemoteConstraint
var indexes []neo4j.RemoteIndex
var plan neo4j.Plan
var run func(string)
var runInOneTransaction func([]string) error
var tx interface{ Run(context.Context, string, map[string]any) (any, error) }
var collect func(any, error) ([]map[string]any, error)
var model struct {
	SerializedSources func() map[string][]byte
	SerializedEntry   string
}
var issue diagnostic.Issue
var span location.Span
var data map[string]any
var source string
var sources map[string][]byte
var entryPath string
var moduleRoot string
var dir string
var dtFieldNames map[schema.Property]string
var p schema.Property
var validator *instance.Validator
var person interface{ RawProperties() map[string]any }
type Person struct{}
type Region struct{}
`,
	})
	// A shrunken walk would pass, and so would a package-doc block that stops parsing as Go.
	assert.GreaterOrEqual(t, n.Fences, 20, "the walk is not reaching the Markdown")
	assert.GreaterOrEqual(t, n.DocBlocks, 19, "the walk is not reaching the package docs")
	t.Logf("compiled %d fences and %d package-doc blocks", n.Fences, n.DocBlocks)
}
