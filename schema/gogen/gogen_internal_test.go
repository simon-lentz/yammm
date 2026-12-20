package gogen

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/schema"
)

// No schema makes the generator write a file that fails its own checks, so a test changes the state this returns.
func brokenGenerator(t *testing.T) *generator {
	t.Helper()
	s, err := schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{
		"main.yammm": []byte("schema \"main\"\n\nimport \"./dep\" as dep\n\ntype M {\n\tid String primary\n\t--> TO_D (one) dep.D\n}\n"),
		"dep.yammm":  []byte("schema \"dep\"\n\ntype D {\n\tid String primary\n}\n"),
	}, "main.yammm", schema.WithSourcesOnly(true), schema.WithModuleRoot("."))
	require.NoError(t, err)
	g, err := newGenerator(s)
	require.NoError(t, err)
	return g
}

func TestFinish_RefusesAStoreThatIsNotTheSchema(t *testing.T) {
	t.Parallel()
	for want, change := range map[string]func(g *generator){
		"gogen: embedded SerializedSources does not re-load: ": func(g *generator) { delete(g.embedded, "dep.yammm") },
		"gogen: SerializedSources round-trip hash mismatch ": func(g *generator) {
			g.embedded["dep.yammm"] = []byte("schema \"dep\"\n\ntype D {\n\tid String primary\n\tmore String\n}\n")
		},
	} {
		g := brokenGenerator(t)
		data, err := g.generate()
		require.NoError(t, err)
		finished, err := g.finish(data)
		require.NoError(t, err)
		require.Equal(t, data, finished)

		change(g)
		finished, err = g.finish(data)
		require.ErrorContains(t, err, want)
		assert.Nil(t, finished)
	}
}

func TestEmit_RefusesSourceThatDoesNotTypeCheck(t *testing.T) {
	t.Parallel()
	g := brokenGenerator(t)
	require.NoError(t, g.nameDeclarations())
	for id := range g.names.types {
		g.names.types[id] = "Dup"
	}
	data, err := g.emit()
	require.ErrorContains(t, err, "gogen: generated source did not type-check: ")
	assert.Nil(t, data)
}

func TestTypeCheck_RefusesAnImportTheGeneratorDoesNotWrite(t *testing.T) {
	t.Parallel()
	err := typeCheck([]byte("package p\n\nimport \"strconv\"\n\nvar _ = strconv.Itoa\n"))
	assert.ErrorContains(t, err, `generated code imported "strconv"`)
}

func TestFormatToFixedPoint(t *testing.T) {
	t.Parallel()
	failure := errors.New("no parse")
	for name, tc := range map[string]struct {
		changes int // the calls that change the text
		err     error
		calls   int
		want    string // the text, or the error
	}{
		"no change":                  {0, nil, 1, "x"},
		"one change":                 {1, nil, 2, "x."},
		"as many changes as allowed": {maxFormatPasses - 1, nil, maxFormatPasses, "x" + strings.Repeat(".", maxFormatPasses-1)},
		"a change on every pass":     {maxFormatPasses, nil, maxFormatPasses, "gogen: gofmt still rewrites the generated source after 8 passes"},
		"a failure":                  {0, failure, 1, "gogen: generated source did not parse: no parse"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			calls := 0
			got, err := formatToFixedPoint([]byte("x"), func(src []byte) ([]byte, error) {
				calls++
				if tc.err != nil || calls > tc.changes {
					return append([]byte(nil), src...), tc.err
				}
				return append(append([]byte(nil), src...), '.'), nil
			})
			assert.Equal(t, tc.calls, calls)
			if tc.err != nil || tc.changes == maxFormatPasses {
				require.EqualError(t, err, tc.want)
				if tc.err != nil {
					require.ErrorIs(t, err, tc.err)
				}
				assert.Nil(t, got)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, string(got))
		})
	}
}
