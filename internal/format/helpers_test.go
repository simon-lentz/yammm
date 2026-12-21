package format_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/format"
)

const (
	fileHead = "schema \"s\"\n\n"
	typeHead = fileHead + "type T {\n"
)

// layout is a source and the text the formatter writes for it.
type layout struct{ name, in, want string }

// kept is the layout of a source the formatter leaves as it is.
func kept(name, src string) layout { return layout{name, src, src} }

// checkLayouts formats each source, and then the output, which must stay as it is.
func checkLayouts(t *testing.T, layouts []layout) {
	t.Helper()
	for _, l := range layouts {
		t.Run(l.name, func(t *testing.T) {
			t.Parallel()
			got, err := format.Source([]byte(l.in))
			require.NoError(t, err)
			require.Equal(t, l.want, string(got))
			again, err := format.Source(got)
			require.NoError(t, err)
			assert.Equal(t, l.want, string(again), "the second pass")
		})
	}
}
