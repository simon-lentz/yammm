package cli

import (
	"slices"
	"testing"

	"github.com/spf13/cobra"
)

var testChoices = []Choice[int]{{"one", 1}, {"two", 2}, {"three", 3}}

func TestChoose_MatchesANameAsTyped(t *testing.T) {
	t.Parallel()
	if got, err := Choose("n", "two", testChoices); err != nil || got != 2 {
		t.Errorf("Choose(two) = %d, %v, want 2", got, err)
	}
	for _, name := range []string{"Two", "TWO", " two", ""} {
		_, err := Choose("n", name, testChoices)
		if code, _ := ExitCode(err); code != ExitUsage || err.Error() != `invalid --n "`+name+`": must be one, two or three` {
			t.Errorf("Choose(%q) = %v (exit %d), want a usage error listing the names", name, err, code)
		}
	}
}

func TestRegisterChoices_CompletesTheNames(t *testing.T) {
	t.Parallel()
	cmd := &cobra.Command{Use: "c"}
	cmd.Flags().String("n", "one", "")
	RegisterChoices(cmd, "n", testChoices)
	complete, ok := cmd.GetFlagCompletionFunc("n")
	if !ok {
		t.Fatal("no completion registered")
	}
	names, directive := complete(cmd, nil, "")
	if !slices.Equal(names, []string{"one", "two", "three"}) || directive != cobra.ShellCompDirectiveNoFileComp {
		t.Errorf("completion = %q, %v", names, directive)
	}
}
