package root

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/cli"
	"github.com/simon-lentz/yammm/internal/doclint"
	"github.com/simon-lentz/yammm/internal/yammmtest"
)

// commandTree returns the tree as executeC builds it.
func commandTree() *cobra.Command {
	root := newRootCmd("test")
	initHelpAndCompletion(root)
	return root
}

// commands returns c and every command under it.
func commands(c *cobra.Command) []*cobra.Command {
	all := []*cobra.Command{c}
	for _, sub := range c.Commands() {
		all = append(all, commands(sub)...)
	}
	return all
}

// The golden holds every command's path, operands, flags and enumerated values: the CLI surface.
func TestCommandTree_IsTheCommittedSurface(t *testing.T) {
	t.Parallel()
	var b strings.Builder
	for _, c := range commands(commandTree()) {
		b.WriteString(c.CommandPath())
		if _, operands, ok := strings.Cut(c.Use, " "); ok {
			b.WriteString(" " + operands)
		}
		if c.Hidden {
			b.WriteString(" hidden")
		}
		b.WriteString("\n")
		writeFlags(&b, c, c.LocalNonPersistentFlags(), "")
		writeFlags(&b, c, c.PersistentFlags(), " (persistent)")
	}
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

// A flag legal only on another command is reported. The table holds cobra's help and completion commands and
// its help and version flags.
func TestDocumentedInvocationsExist(t *testing.T) {
	t.Parallel()
	var table []doclint.Command
	for _, c := range commands(commandTree()) {
		var flags []doclint.Flag
		add := func(f *pflag.Flag) {
			flags = append(flags, doclint.Flag{Name: f.Name, Shorthand: f.Shorthand, NoValue: f.NoOptDefVal != ""})
		}
		c.LocalFlags().VisitAll(add)
		c.InheritedFlags().VisitAll(add)
		table = append(table, doclint.Command{Path: strings.Join(strings.Fields(c.CommandPath())[1:], " "), Flags: flags})
	}
	n := doclint.AssertInvocationsExist(t, "../../..", doclint.CommandRules{Program: "yammm", Commands: table})
	assert.GreaterOrEqual(t, n, 55, "the walk is not reaching the Markdown")
}

// Only a bool flag takes no value, so a word after any other flag is its value and no operand.
func TestCommandTree_OnlyABoolFlagTakesNoValue(t *testing.T) {
	t.Parallel()
	for _, c := range commands(commandTree()) {
		check := func(f *pflag.Flag) {
			assert.Equal(t, f.Value.Type() == "bool", f.NoOptDefVal != "", "%s --%s", c.CommandPath(), f.Name)
		}
		c.LocalFlags().VisitAll(check)
		c.InheritedFlags().VisitAll(check)
	}
}

// An unknown flag, an unknown subcommand and too many operands are cobra's own refusals, on every command.
func TestRun_CobraRefusalsAreUsage(t *testing.T) {
	t.Parallel()
	var lines [][]string
	for _, c := range commands(commandTree()) {
		path := strings.Fields(c.CommandPath())[1:]
		lines = append(lines, append(slices.Clone(path), "--no-such-flag"))
		if c.HasSubCommands() {
			lines = append(lines, append(slices.Clone(path), "no-such-command"))
		}
		many := slices.Repeat([]string{"x"}, 20)
		if c.Args != nil && c.Args(c, many) != nil {
			lines = append(lines, append(slices.Clone(path), many...))
		}
	}
	require.NotEmpty(t, lines)
	for _, args := range lines {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			t.Parallel()
			var stdout, stderr bytes.Buffer
			assert.Equal(t, cli.ExitUsage, Run(t.Context(), "test", args, &stdout, &stderr), stderr.String())
		})
	}
}
