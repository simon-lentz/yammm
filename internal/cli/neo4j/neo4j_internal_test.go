package neo4j

import (
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBindNeo4jFlags_TheCommandLineThenANonEmptyVariable(t *testing.T) {
	bound := func(t *testing.T, args ...string) map[string]string {
		t.Helper()
		cmd := &cobra.Command{Use: "x"}
		registerConnectionFlags(cmd)
		require.NoError(t, cmd.Flags().Parse(args))
		require.NoError(t, bindNeo4jFlags(cmd))
		got := make(map[string]string)
		for _, name := range []string{"uri", "username", "password", "database"} {
			v, err := cmd.Flags().GetString(name)
			require.NoError(t, err)
			got[name] = v
		}
		return got
	}

	t.Setenv("YAMMM_NEO4J_URI", "bolt://env")
	t.Setenv("YAMMM_NEO4J_USERNAME", "env-user")
	t.Setenv("YAMMM_NEO4J_PASSWORD", "env-pass")
	t.Setenv("YAMMM_NEO4J_DATABASE", "envdb")
	assert.Equal(t, map[string]string{"uri": "bolt://env", "username": "env-user", "password": "env-pass", "database": "envdb"},
		bound(t), "each variable sets the flag the command line left")
	assert.Equal(t, map[string]string{"uri": "bolt://env", "username": "env-user", "password": "from-flag", "database": "envdb"},
		bound(t, "--password", "from-flag"), "the command line wins")

	t.Setenv("YAMMM_NEO4J_URI", "")
	t.Setenv("YAMMM_NEO4J_USERNAME", "")
	assert.Equal(t, map[string]string{"uri": "", "username": "neo4j", "password": "env-pass", "database": "envdb"},
		bound(t), "an empty variable is unset, so the default stands")
}
