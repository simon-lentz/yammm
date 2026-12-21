package gen

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/internal/cli"
	"github.com/simon-lentz/yammm/internal/ident"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/schema/cypher"
	"github.com/simon-lentz/yammm/schema/gogen"
	"github.com/simon-lentz/yammm/schema/markdown"
)

func New() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "gen <schema.yammm>",
		Short: "Generate source artifacts from a schema",
		Long: `Generate artifacts from a yammm schema.

Targets:

  --to go          A single file of typed Go structs for every schema type
                   (including imported types), named Enum/DataType types and
                   their value constants, a Date type when a position emits
                   Date, EDGE_ association structs, a Graph aggregate, and the
                   embedded schema source with its SchemaHash. Output is
                   stdlib-only. Use --initialisms to upper-case extra acronyms
                   (e.g. JWT,OIDC) in generated identifiers; they merge with
                   the default golint acronym set, and each is one or more
                   letters.

  --to cypher      One Cypher script that provisions the schema in Neo4j:
                   every constraint, then every index, one statement per line,
                   each ended by ";", for cypher-shell or a driver session.
                   --edition, --node-keys and --type-constraints shape the
                   constraints; --prefix and --separator compose the labels,
                   and must match the graph's for neo4j diff to compare it.

  --to md          A self-contained Markdown reference document: a Mermaid
                   class diagram of every type in the import closure, per-type
                   sections (property tables, relations, invariants), and
                   data-type tables. Use --no-class-diagram to omit the
                   diagram section, or --no-class-members to keep the
                   diagram and drop the member lines inside each class.

Use --module-root to resolve module-style imports against a root directory other
than the schema's own (e.g. a repository root); for the go target the embedded
source keys are relative to that root.`,
		Args: cobra.ExactArgs(1),
		RunE: cli.WithDiagnostics(run),
	}
	cmd.Flags().String("to", "", "target: go, cypher or md (required)")
	cli.RegisterChoices(cmd, "to", targets)
	cmd.Flags().String("package", "", "go target: generated package name (default: derived from schema name)")
	cmd.Flags().StringP("output", "o", "", "output file path (default: stdout)")
	cmd.Flags().Var(&acronymsValue{}, "initialisms", "go target: extra acronyms to upper-case in generated names, e.g. JWT,OIDC")
	cli.RegisterModuleRootFlag(cmd)
	cmd.Flags().Bool("no-class-diagram", false, "md target: omit the Mermaid class-diagram section")
	cmd.Flags().Bool("no-class-members", false, "md target: omit the member lines inside each diagram class")
	cli.RegisterLabelFlags(cmd, "cypher target: ")
	cli.RegisterConstraintFlags(cmd, "cypher target: ")
	_ = cmd.MarkFlagRequired("to")
	return cmd
}

// rejectInapplicableFlags refuses a flag given for a target it does not apply to. It reads Changed and not
// the value, so an explicit empty value is refused too.
func rejectInapplicableFlags(cmd *cobra.Command, target string) error {
	perTarget := []struct{ flag, target string }{
		{"package", "go"},
		{"initialisms", "go"},
		{"no-class-diagram", "md"},
		{"no-class-members", "md"},
		{"separator", "cypher"},
		{"prefix", "cypher"},
		{"edition", "cypher"},
		{"node-keys", "cypher"},
		{"type-constraints", "cypher"},
	}
	for _, pf := range perTarget {
		if pf.target != target && cmd.Flags().Changed(pf.flag) {
			return cli.Usagef("flag --%s applies only to --to %s", pf.flag, pf.target)
		}
	}
	return nil
}

// target is what gen generates.
type target int

const (
	goTarget target = iota
	cypherTarget
	mdTarget
)

var targets = []cli.Choice[target]{{Name: "go", Value: goTarget}, {Name: "cypher", Value: cypherTarget}, {Name: "md", Value: mdTarget}}

// acronymsValue is --initialisms' value, a [cobra.SliceValue] so that completion offers the flag again.
// Unlike StringSlice it keeps an empty acronym, for run to refuse.
type acronymsValue struct{ vals []string }

var _ cobra.SliceValue = (*acronymsValue)(nil)

// String renders no acronyms as "", so pflag's help prints no "(default ...)".
func (a *acronymsValue) String() string {
	if len(a.vals) == 0 {
		return ""
	}
	return "[" + strings.Join(a.vals, ",") + "]"
}

func (a *acronymsValue) Type() string { return "strings" }

func (a *acronymsValue) Set(s string) error {
	a.vals = append(a.vals, strings.Split(s, ",")...)
	return nil
}

func (a *acronymsValue) GetSlice() []string { return a.vals }

func run(cmd *cobra.Command, args []string, sink *cli.DiagnosticSink) error {
	to, _ := cmd.Flags().GetString("to")
	outputPath, _ := cmd.Flags().GetString("output")

	target, err := cli.Choose("to", to, targets)
	if err != nil {
		return err
	}
	if err := rejectInapplicableFlags(cmd, to); err != nil {
		return err
	}
	// An empty -o names no file and is not stdout.
	if cmd.Flags().Changed("output") {
		if err := cli.CheckOperand("output file", outputPath); err != nil {
			return err
		}
		if err := cli.CheckOutput(outputPath, sink.Format()); err != nil {
			return err
		}
	}
	var cypherConfig cypher.Config
	if target == cypherTarget {
		c, err := cli.CypherConfig(cmd)
		if err != nil {
			return err
		}
		cypherConfig = c
	}
	// These are usage errors whatever the schema holds, so they are judged before the load.
	if pkgName, _ := cmd.Flags().GetString("package"); cmd.Flags().Changed("package") {
		if err := gogen.CheckPackageName(pkgName); err != nil {
			return cli.Usagef("invalid --package %q: a Go package name is an identifier other than a keyword, \"_\" or \"documentation\"", pkgName)
		}
	}
	initialisms := cmd.Flags().Lookup("initialisms").Value.(cobra.SliceValue).GetSlice()
	for _, a := range initialisms {
		if !ident.IsInitialism(a) {
			return cli.Usagef("invalid --initialisms %q: an acronym is one or more letters", a)
		}
	}

	s, err := cli.LoadSchema(cmd, sink, args[0])
	if err != nil {
		return err
	}
	var data []byte
	if target == cypherTarget {
		var genResult diagnostic.Result
		data, genResult = cypherScript(cypherConfig, s)
		sink.Add(genResult)
		if cli.Failed(genResult) {
			return cli.Exit(cli.ExitForResult(sink.Result()))
		}
	}
	// Warnings precede the generated artifact.
	sink.Flush()

	switch target {
	case goTarget:
		pkgName, _ := cmd.Flags().GetString("package")
		var opts []gogen.Option
		if pkgName != "" {
			opts = append(opts, gogen.WithPackageName(pkgName))
		}
		if len(initialisms) > 0 {
			opts = append(opts, gogen.WithInitialisms(initialisms...))
		}
		data, err = gogen.Marshal(s, opts...)
	case mdTarget:
		noDiagram, _ := cmd.Flags().GetBool("no-class-diagram")
		noMembers, _ := cmd.Flags().GetBool("no-class-members")
		data, err = markdown.Marshal(s,
			markdown.WithClassDiagram(!noDiagram),
			markdown.WithClassMembers(!noMembers))
	}
	if err != nil {
		return cli.Runtimef("generate %s: %v", to, err)
	}

	if outputPath == "" {
		// The sink reports a failed write of standard output.
		fmt.Fprintf(cmd.OutOrStdout(), "%s", data)
		return nil
	}
	if err := cli.WriteFile(cmd.Context(), outputPath, data); err != nil {
		return sink.AddFailure(fmt.Errorf("write output: %w", err))
	}
	return nil
}

// cypherScript renders every constraint, then every index, each statement on its own line and ended by ";".
// The script is nil on an error.
func cypherScript(c cypher.Config, s schema.Schema) ([]byte, diagnostic.Result) {
	constraints, indexes, result := cli.GenerateCypher(c, s)
	if cli.Failed(result) {
		return nil, result
	}
	var b strings.Builder
	for _, con := range constraints {
		b.WriteString(con.Statement + ";\n")
	}
	for _, idx := range indexes {
		b.WriteString(idx.Statement + ";\n")
	}
	return []byte(b.String()), result
}
