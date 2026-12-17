package cli

import (
	"strings"

	"github.com/spf13/cobra"
)

// Choice is one value of a flag that takes a fixed set: its spelling and the setting it selects.
type Choice[T any] struct {
	Name  string
	Value T
}

// RegisterChoices makes the shell complete flag with the names of choices.
func RegisterChoices[T any](cmd *cobra.Command, flag string, choices []Choice[T]) {
	_ = cmd.RegisterFlagCompletionFunc(flag, cobra.FixedCompletions(choiceNames(choices), cobra.ShellCompDirectiveNoFileComp))
}

// Choose returns the value of the choice that name spells exactly, or a usage error that lists the choices.
func Choose[T any](flag, name string, choices []Choice[T]) (T, error) {
	for _, c := range choices {
		if c.Name == name {
			return c.Value, nil
		}
	}
	var zero T
	names := choiceNames(choices)
	list := strings.Join(names[:len(names)-1], ", ") + " or " + names[len(names)-1]
	return zero, Usagef("invalid --%s %q: must be %s", flag, name, list)
}

func choiceNames[T any](choices []Choice[T]) []string {
	names := make([]string, len(choices))
	for i, c := range choices {
		names[i] = c.Name
	}
	return names
}
