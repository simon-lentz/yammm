package cli_test

import (
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/cli"
)

var counts = []cli.Choice[int]{{Name: "one", Value: 1}, {Name: "two", Value: 2}, {Name: "three", Value: 3}}

func TestChoose_MatchesANameAsTyped(t *testing.T) {
	t.Parallel()
	got, err := cli.Choose("n", "two", counts)
	require.NoError(t, err)
	assert.Equal(t, 2, got)

	for _, name := range []string{"Two", "TWO", " two", ""} {
		_, err := cli.Choose("n", name, counts)
		require.EqualError(t, err, `invalid --n "`+name+`": must be one, two or three`)
		assert.Equal(t, cli.ExitUsage, cli.ExitForError(err), name)
	}
}

func TestRegisterChoices_CompletesTheNames(t *testing.T) {
	t.Parallel()
	cmd := &cobra.Command{Use: "c"}
	cmd.Flags().String("n", "one", "")
	cli.RegisterChoices(cmd, "n", counts)
	complete, ok := cmd.GetFlagCompletionFunc("n")
	require.True(t, ok)
	names, directive := complete(cmd, nil, "")
	assert.Equal(t, []cobra.Completion{"one", "two", "three"}, names)
	assert.Equal(t, cobra.ShellCompDirectiveNoFileComp, directive)
}
