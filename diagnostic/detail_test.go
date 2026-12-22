package diagnostic_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// No two keys share a value, and a renamed key moves its constant.
func TestDetailKeyConstants_AreNamedForTheirWireValues(t *testing.T) {
	t.Parallel()
	file, err := parser.ParseFile(token.NewFileSet(), "detail.go", nil, parser.SkipObjectResolution)
	require.NoError(t, err)
	initialisms := map[string]string{"pk": "PK", "json": "JSON"}
	judged := 0
	ast.Inspect(file, func(n ast.Node) bool {
		spec, ok := n.(*ast.ValueSpec)
		if !ok || !strings.HasPrefix(spec.Names[0].Name, "DetailKey") {
			return true
		}
		judged++
		value, err := strconv.Unquote(spec.Values[0].(*ast.BasicLit).Value)
		require.NoError(t, err)
		words := strings.Split(value, "_")
		for i, word := range words {
			if initialism, ok := initialisms[word]; ok {
				words[i] = initialism
			} else if word != "" {
				words[i] = strings.ToUpper(word[:1]) + word[1:]
			}
		}
		assert.Equal(t, "DetailKey"+strings.Join(words, ""), spec.Names[0].Name, "the constant of %q", value)
		return true
	})
	assert.NotZero(t, judged, "the DetailKey constants detail.go declares")
}
