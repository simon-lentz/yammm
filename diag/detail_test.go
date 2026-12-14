package diag

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"strings"
	"testing"
)

// A DetailKey constant's name is its wire value in Go's spelling, so no two
// keys share a value and a renamed key moves its constant.
func TestDetailKeyConstants_AreNamedForTheirWireValues(t *testing.T) {
	t.Parallel()
	file, err := parser.ParseFile(token.NewFileSet(), "detail.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	initialisms := map[string]string{"pk": "PK", "json": "JSON"}
	judged := 0
	ast.Inspect(file, func(n ast.Node) bool {
		spec, ok := n.(*ast.ValueSpec)
		if !ok || !strings.HasPrefix(spec.Names[0].Name, "DetailKey") {
			return true
		}
		judged++
		value, err := strconv.Unquote(spec.Values[0].(*ast.BasicLit).Value)
		if err != nil {
			t.Fatal(err)
		}
		words := strings.Split(value, "_")
		for i, word := range words {
			if initialism, ok := initialisms[word]; ok {
				words[i] = initialism
			} else if word != "" {
				words[i] = strings.ToUpper(word[:1]) + word[1:]
			}
		}
		want := "DetailKey" + strings.Join(words, "")
		if got := spec.Names[0].Name; got != want {
			t.Errorf("%s = %q, whose constant is %s", got, value, want)
		}
		return true
	})
	if judged == 0 {
		t.Fatal("detail.go declares no DetailKey constant")
	}
}

func TestDetail_ZeroValue(t *testing.T) {
	var d Detail
	if d.Key != "" {
		t.Errorf("zero Detail.Key = %q; want empty", d.Key)
	}
	if d.Value != "" {
		t.Errorf("zero Detail.Value = %q; want empty", d.Value)
	}
}
