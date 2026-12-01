package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/simon-lentz/yammm/internal/doclint"
)

// TestDocumentedInvocationsExist points the invocation gate at every tracked
// Markdown file: each `yammm …` example names a command
// the CLI has and flags that command defines, so a flag legal only on another
// command is reported. The table is read from newRootCmd's tree as executeC
// builds it, cobra's help and completion commands and the help and version
// flags included.
func TestDocumentedInvocationsExist(t *testing.T) {
	t.Parallel()
	n := doclint.AssertInvocationsExist(t, "../..", doclint.CommandRules{
		Program:  "yammm",
		Commands: executedCommandTable(),
	})
	// The floor sits just under the count at the tree that set it, so a walk
	// that stops reaching the Markdown fails instead of passing over nothing.
	if n < invocationFloor {
		t.Errorf("read only %d invocations; the walk is not reaching the Markdown", n)
	}
	t.Logf("read %d invocations", n)
}

const invocationFloor = 110

// executedCommandTable returns newRootCmd's table as executeC builds the tree:
// cobra's help and completion commands included.
func executedCommandTable() []doclint.Command {
	root := newRootCmd("test")
	initHelpAndCompletion(root)
	return commandTable(root)
}

// commandTable returns every visible command under root with the flags it
// accepts, inherited ones included, as root holds them: a flag cobra would add
// only once it has found a command is no flag of the table.
func commandTable(root *cobra.Command) []doclint.Command {
	var cmds []*cobra.Command
	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		cmds = append(cmds, c)
		for _, sub := range c.Commands() {
			if !sub.Hidden {
				walk(sub)
			}
		}
	}
	walk(root)
	table := make([]doclint.Command, 0, len(cmds))
	for _, c := range cmds {
		var flags []doclint.Flag
		visitFlags(c, func(f *pflag.Flag) {
			flags = append(flags, doclint.Flag{
				Name:      f.Name,
				Shorthand: f.Shorthand,
				NoValue:   f.NoOptDefVal != "",
			})
		})
		table = append(table, doclint.Command{
			Path:  strings.Join(strings.Fields(c.CommandPath())[1:], " "),
			Flags: flags,
		})
	}
	return table
}

// visitFlags calls fn for each flag c accepts, its own and those it inherits.
func visitFlags(c *cobra.Command, fn func(*pflag.Flag)) {
	c.LocalFlags().VisitAll(fn)
	c.InheritedFlags().VisitAll(fn)
}

// TestCommandTable_HoldsWhatCobraAccepts pins the table the gate reads: the
// commands executeC adds, a help flag and the inherited flags on every command,
// every flag one cobra defines there, NoValue exactly on the boolean flags, and
// no hidden command. executeC defines the help and version flags before cobra's
// lookup, so the table holds them only when the lookup knows them.
func TestCommandTable_HoldsWhatCobraAccepts(t *testing.T) {
	t.Parallel()
	byPath := make(map[string]map[string]doclint.Flag)
	for _, c := range executedCommandTable() {
		flags := make(map[string]doclint.Flag)
		for _, f := range c.Flags {
			flags[f.Name] = f
		}
		byPath[c.Path] = flags
	}
	for _, path := range []string{"", "help", "completion", "completion bash", "check", "snapshot save", "neo4j diff"} {
		flags, ok := byPath[path]
		if !ok {
			t.Errorf("the table has no command %q", path)
			continue
		}
		if f, ok := flags["help"]; !ok || f.Shorthand != "h" || !f.NoValue {
			t.Errorf("%q: help flag = %+v, %v; want -h taking no value", path, f, ok)
		}
		if f, ok := flags["json"]; !ok || !f.NoValue {
			t.Errorf("%q: json flag = %+v, %v; want it inherited, taking no value", path, f, ok)
		}
		if f := flags["no-color"]; !f.NoValue {
			t.Errorf("%q: no-color flag = %+v; want it inherited, taking no value", path, f)
		}
	}
	if f, ok := byPath[""]["version"]; !ok || f.Shorthand != "" || !f.NoValue {
		t.Errorf("the program's version flag = %+v, %v; want --version alone, taking no value", f, ok)
	}
	if _, ok := byPath["check"]["version"]; ok {
		t.Error("check inherits --version, which cobra defines on the program alone")
	}

	cli := newRootCmd("test")
	initHelpAndCompletion(cli)
	table := commandTable(cli)
	for _, c := range table {
		cmd, _, err := cli.Find(strings.Fields(c.Path))
		if err != nil {
			t.Fatalf("%q: %v", c.Path, err)
		}
		names := make(map[string]bool)
		for _, f := range c.Flags {
			names[f.Name] = true
			pf := cmd.Flags().Lookup(f.Name)
			if pf == nil {
				pf = cmd.InheritedFlags().Lookup(f.Name)
			}
			if pf == nil {
				t.Errorf("%q: the table holds --%s, which cobra does not define there", c.Path, f.Name)
				continue
			}
			if isBool := pf.Value.Type() == "bool"; f.NoValue != isBool {
				t.Errorf("%q: --%s NoValue = %v, but its value type is %s", c.Path, f.Name, f.NoValue, pf.Value.Type())
			}
		}
		for _, want := range []string{"help", "json", "no-color"} {
			if !names[want] {
				t.Errorf("%q: the table has no --%s", c.Path, want)
			}
		}
	}
	if len(table) < 18 {
		t.Errorf("the table holds %d commands; the walk is not reaching the tree", len(table))
	}

	root := &cobra.Command{Use: "prog"}
	root.AddCommand(&cobra.Command{Use: "shown"}, &cobra.Command{Use: "secret", Hidden: true})
	var paths []string
	for _, c := range commandTable(root) {
		paths = append(paths, c.Path)
	}
	if !slices.Equal(paths, []string{"", "shown"}) {
		t.Errorf("commandTable paths = %q, want the program and its visible command", paths)
	}
}
