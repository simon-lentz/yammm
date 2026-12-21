package docs_test

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diag"
)

func TestAPI_StatesEveryModuleRootOrigin(t *testing.T) {
	t.Parallel()
	api, err := os.ReadFile("API.md")
	require.NoError(t, err)
	_, section, ok := strings.Cut(string(api), "\n### Module root discovery\n")
	require.True(t, ok, "API.md holds no section Module root discovery")
	section, _, _ = strings.Cut(section, "\n#")
	for _, origin := range []string{
		diag.ModuleRootExplicit, diag.ModuleRootDiscovered,
		diag.ModuleRootSynthetic, diag.ModuleRootDefault, diag.ModuleRootNone,
	} {
		assert.NotEmpty(t, origin)
		assert.Contains(t, section, "`"+origin+"`")
	}
}
