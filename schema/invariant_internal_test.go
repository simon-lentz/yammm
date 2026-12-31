package schema

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/gittree"
	"github.com/simon-lentz/yammm/internal/parse"
	"github.com/simon-lentz/yammm/internal/raceskip"
	"github.com/simon-lentz/yammm/location"
)

// Comments are removed. A gap between two tokens is one line break when it holds one and one space otherwise,
// and there is none where the source has none.
func TestInvariant_ExpressionIsTheTextAsWritten(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name, expr, want string
	}{
		{"line comment", "n > 0 // positive", "n > 0"},
		{"slashes in a string", `s != "a//b"`, `s != "a//b"`},
		{"slashes in a regexp", `s =~ /a\/\/b/`, `s =~ /a\/\/b/`},
		{"multi-line", "n > 0 && // low\n\t\t// between\n\t\tn   <\t10", "n > 0 &&\nn < 10"},
		{"a line break as CR", "n > 0 &&\r\tn < 10", "n > 0 &&\nn < 10"},
		{"two divisions on two lines", "n / 2 > 0 &&\n\t\tn / 3 < 10", "n / 2 > 0 &&\nn / 3 < 10"},
		{"adjacent tokens", "(s->Len)>0&&!(n==1)", "(s->Len)>0&&!(n==1)"},
		{"a call", `s -> TrimPrefix( "x" ) == "y"`, `s -> TrimPrefix( "x" ) == "y"`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			src := "schema \"s\"\ntype T {\n\tid String primary\n\tn Integer\n\ts String\n\t! \"m\" " + tt.expr + "\n}\n"
			s, err := LoadString(t.Context(), src, "s.yammm")
			require.NoError(t, err)
			typ, _ := s.Type("T")
			for inv := range typ.Invariants() {
				assert.Equal(t, tt.want, inv.Expression())
			}
		})
	}
}

// The invariants are those of the repository's tracked .yammm files, and two expressions are one when the
// structural hash encodes them alike.
func TestInvariant_ExpressionParsesToTheSameExpression(t *testing.T) {
	t.Parallel()
	// The schemas are read on one goroutine, and the detector multiplies each lex.
	raceskip.Skip(t)
	files, err := gittree.Files("..")
	require.NoError(t, err)
	read := 0
	for _, name := range files {
		if !strings.HasSuffix(name, ".yammm") {
			continue
		}
		src, err := os.ReadFile(filepath.Join("..", filepath.FromSlash(name)))
		require.NoError(t, err, name)
		file, _ := parse.Parse(src, location.SourceID{})
		if file == nil {
			continue
		}
		for _, typ := range file.Types {
			for _, inv := range typ.Invariants {
				read++
				again := reparseExpression(inv.Text)
				if assert.NotNil(t, again, "%s %q %q", name, inv.Message, inv.Text) {
					assert.True(t, sameExpression(inv.Expr, again.Expr), "%s: invariant %q: %q parses to another expression", name, inv.Message, inv.Text)
				}
			}
		}
	}
	require.NotZero(t, read, "read no invariant")
}

func reparseExpression(text string) *parse.Invariant {
	file, _ := parse.Parse([]byte("schema \"s\"\ntype T {\n\t! \"m\" "+text+"\n}\n"), location.SourceID{})
	if file == nil || len(file.Types) != 1 || len(file.Types[0].Invariants) != 1 {
		return nil
	}
	return file.Types[0].Invariants[0]
}
