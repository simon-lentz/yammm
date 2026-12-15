package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/simon-lentz/yammm/internal/yammmtest"
)

// The golden holds every command's path, operands, flags and enumerated values: the CLI surface.
func TestCommandTree_IsTheCommittedSurface(t *testing.T) {
	root := newRootCmd("dev")
	initHelpAndCompletion(root)
	var b strings.Builder
	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		c.InitDefaultHelpFlag()
		b.WriteString(c.CommandPath())
		if _, operands, ok := strings.Cut(c.Use, " "); ok {
			b.WriteString(" " + operands)
		}
		b.WriteString("\n")
		writeFlags(&b, c, c.LocalNonPersistentFlags(), "")
		writeFlags(&b, c, c.PersistentFlags(), " (persistent)")
		for _, sub := range c.Commands() {
			walk(sub)
		}
	}
	walk(root)
	yammmtest.Golden(t, "command_tree", []byte(b.String()))
}

func writeFlags(b *strings.Builder, c *cobra.Command, flags *pflag.FlagSet, suffix string) {
	flags.VisitAll(func(f *pflag.Flag) {
		fmt.Fprintf(b, "  --%s", f.Name)
		if f.Shorthand != "" {
			fmt.Fprintf(b, " -%s", f.Shorthand)
		}
		fmt.Fprintf(b, " %s default=%q", f.Value.Type(), f.DefValue)
		if complete, ok := c.GetFlagCompletionFunc(f.Name); ok {
			values, _ := complete(c, nil, "")
			fmt.Fprintf(b, " values=%s", strings.Join(values, "|"))
		}
		if f.Hidden {
			b.WriteString(" hidden")
		}
		b.WriteString(suffix + "\n")
	})
}
