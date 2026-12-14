package main

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/simon-lentz/yammm/cmd/yammm/internal/cli"
	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/termtext"
	"github.com/simon-lentz/yammm/neo4j"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/schema/cypher"
)

func newNeo4jDiffCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "diff <schema.yammm>",
		Short: "Compare schema constraints and indexes against a live Neo4j database",
		Long: "Compares the constraints and indexes `yammm gen --to cypher` emits for the schema with a live database's:\n" +
			"matched, drifted, to-create and to-drop, and for an index also unverified (present, but still populating or not reporting its vector configuration).\n\n" +
			"A plan with any drift, create or drop, in either half, exits 1, and outranks an unverifiable definition, " +
			"which exits 3; a database whose constraints or indexes cannot be read exits 3; nothing is applied. " +
			"An undeclared index on a schema-owned label can be planned for a drop — declare it with @index/@@index/@vector/@fulltext/@@fulltext to keep it.",
		Args: cobra.ExactArgs(1),
		RunE: withDiagnostics(runNeo4jDiff),
	}

	// The desired side is the script `yammm gen --to cypher` emits, so this command takes its whole flag set.
	registerConnectionFlags(cmd)
	registerLabelFlags(cmd, "")
	registerConstraintFlags(cmd, "")

	registerModuleRootFlag(cmd)
	return cmd
}

func runNeo4jDiff(cmd *cobra.Command, args []string, sink *cli.DiagnosticSink) error {
	uri, _ := cmd.Flags().GetString("uri")
	username, _ := cmd.Flags().GetString("username")
	password, _ := cmd.Flags().GetString("password")
	database, _ := cmd.Flags().GetString("database")

	if uri == "" {
		return cli.Usagef("--uri is required (or set YAMMM_NEO4J_URI)")
	}
	driver, err := cli.NewNeo4jDriver(cmd.Context(), uri, username, password)
	if err != nil {
		return err
	}
	defer driver.Close(cmd.Context())
	c, err := constraintConfig(cmd)
	if err != nil {
		return err
	}

	schemaPath := args[0]
	absSchemaPath, err := schemaOperand(schemaPath)
	if err != nil {
		return err
	}

	moduleRoot, loadOpts, err := moduleRootOptions(cmd, sink)
	if err != nil {
		return err
	}
	s, loadErr := schema.Load(cmd.Context(), absSchemaPath, loadOpts...)
	if err := reportSchemaLoad(sink, s, moduleRoot, absSchemaPath, loadErr); err != nil {
		return err
	}

	connect := func(ctx context.Context) (cli.QueryRunner, error) {
		if err := cli.VerifyNeo4j(ctx, driver, uri); err != nil {
			return nil, err
		}
		return cli.DriverQueries(driver), nil
	}
	return diffSchema(cmd.Context(), cmd.OutOrStdout(), sink, connect, database, c, s)
}

// diffSchema generates the desired side of s under c and adds its issues to sink, then connects, reads the
// remote state and reports the plan to w. A schema the generators refuse is reported without a connection.
func diffSchema(ctx context.Context, w io.Writer, sink *cli.DiagnosticSink,
	connect func(context.Context) (cli.QueryRunner, error), database string,
	c cypher.Config, s schema.Schema,
) error {
	_, _, generated := generateCypher(c, s)
	sink.Add(generated)
	if cli.Failed(generated) {
		return cli.Exit(cli.ExitForResult(generated))
	}
	sink.Flush()

	run, err := connect(ctx)
	if err != nil {
		return err
	}

	state, err := fetchRemoteState(ctx, run, database)
	if err != nil {
		return err
	}
	// Diff generates again from the same c and s, whose issues are already added, so it gets no warnings
	// callback and only its remote rows' failures are kept.
	plan, err := neo4j.Diff(c, s, state.constraints, state.indexes)
	if err != nil {
		result := cli.FailureIssues(err)
		sink.Add(remoteRowIssues(result))
		return cli.Exit(cli.ExitForResult(result))
	}

	reportPlan(w, plan)
	return cli.ExitBecause(neo4jDiffExit(plan), neo4jDiffReason(plan))
}

// neo4jDiffReason states what [neo4jDiffExit] reads in plan: the changes, or the indexes it could not verify.
func neo4jDiffReason(plan neo4j.Plan) string {
	cs, is := plan.Constraints, plan.Indexes
	constraints := len(cs.Drift) + len(cs.Create) + len(cs.Drop)
	indexes := len(is.Drift) + len(is.Create) + len(is.Drop)
	if constraints+indexes > 0 {
		return fmt.Sprintf("the database differs from the schema: %d constraint and %d index change(s) in the plan", constraints, indexes)
	}
	return fmt.Sprintf("%d index(es) could not be verified", len(is.Unverified))
}

// remoteRowIssues keeps the issues of result that judge a remote row.
func remoteRowIssues(result diag.Result) diag.Result {
	collector := diag.NewCollector(0)
	for issue := range result.Issues() {
		if issue.Code() == neo4j.E_NEO4J_INVALID_REMOTE_OBJECT {
			collector.Collect(issue)
		}
	}
	return collector.Result()
}

func reportPlan(w io.Writer, plan neo4j.Plan) {
	printConstraintDiff(w, &plan.Constraints)
	printIndexDiff(w, &plan.Indexes)
}

// remoteState is the constraints and the indexes the database reported.
type remoteState struct {
	constraints []neo4j.RemoteConstraint
	indexes     []neo4j.RemoteIndex
}

// fetchRemoteState reads both halves of the database side through run.
func fetchRemoteState(ctx context.Context, run cli.QueryRunner, database string) (remoteState, error) {
	records, err := run(ctx, database, neo4j.ShowConstraints)
	if err != nil {
		return remoteState{}, cli.Runtimef("fetch constraints: %v", err)
	}

	constraints, err := neo4j.ParseConstraints(records)
	if err != nil {
		return remoteState{}, cli.Runtimef("parse constraints: %v", err)
	}
	if n := untypedRemoteObjects(len(constraints), func(i int) string { return constraints[i].Type }); n > 0 {
		return remoteState{}, unreadableProjection(n, len(constraints), "constraint", "SHOW CONSTRAINTS")
	}

	// Index and constraint names share one namespace, so the plan needs the index rows to know whether a
	// CREATE CONSTRAINT would be refused.
	indexRecords, err := run(ctx, database, neo4j.ShowIndexes)
	if err != nil {
		return remoteState{}, cli.Runtimef("fetch indexes: %v", err)
	}
	indexes, err := neo4j.ParseIndexes(indexRecords)
	if err != nil {
		return remoteState{}, cli.Runtimef("parse indexes: %v", err)
	}
	if n := untypedRemoteObjects(len(indexes), func(i int) string { return indexes[i].Type }); n > 0 {
		return remoteState{}, unreadableProjection(n, len(indexes), "index", "SHOW INDEXES")
	}
	return remoteState{constraints: constraints, indexes: indexes}, nil
}

// untypedRemoteObjects counts parsed remote objects with no type. The parsers refuse a record with no name,
// so a missing type means this command's projection did not return its type column.
func untypedRemoteObjects(n int, typeAt func(int) string) int {
	untyped := 0
	for i := range n {
		if typeAt(i) == "" {
			untyped++
		}
	}
	return untyped
}

// unreadableProjection is the runtime failure for an unreadable type column, since a plan built without those
// objects would be a partial reading. The message is two lines, each printed as an error of its own.
func unreadableProjection(untyped, total int, object, query string) error {
	return cli.Runtimef(
		"%d of %d %s record(s) came back with no type; the %s projection this command issues did not return a readable 'type' column\n"+
			"every such %s is unclassifiable, so no comparison is reported rather than one built from a partial reading; this usually means the server is newer than this yammm build",
		untyped, total, object, query, object)
}

// neo4jDiffExit maps the plan onto an exit code. Drift wins, and an unverified index must not exit 0, or a
// drift gate would read "no drift" from a comparison that never ran.
func neo4jDiffExit(plan neo4j.Plan) int {
	cs, is := plan.Constraints, plan.Indexes
	if len(cs.Drift)+len(cs.Create)+len(cs.Drop)+len(is.Drift)+len(is.Create)+len(is.Drop) > 0 {
		return cli.ExitValidation
	}
	if len(is.Unverified) > 0 {
		return cli.ExitRuntime
	}
	return cli.ExitOK
}

func printMatchedLine(w io.Writer, noun string, matched int) {
	if matched > 0 {
		reportLine(w, "matched: %d %s", matched, noun)
	}
}

// tally is one bucket of a summary line: its count and the words after it.
type tally struct {
	n    int
	what string
}

// printDiffSummary writes the trailing tally line. excluded has its own line, since the diff did not compare
// those objects, and "0 to drop" must not read as the whole database.
func printDiffSummary(w io.Writer, prefix, noun string, excluded int, buckets ...tally) {
	total := 0
	parts := make([]string, len(buckets))
	for i, b := range buckets {
		total += b.n
		parts[i] = fmt.Sprintf("%d %s", b.n, b.what)
	}
	fmt.Fprintln(w)
	reportLine(w, "%ssummary: %s (total: %d)", prefix, strings.Join(parts, ", "), total)
	if excluded > 0 {
		reportLine(w, "%snote: %d database %s were not compared — on a label or relationship type this schema does not declare, or of a kind it cannot express",
			prefix, excluded, noun)
	}
}

// labelList renders a remote object's labels in Neo4j's multi-label syntax, and an empty list as "no label".
// A RELATIONSHIP row's names are relationship types, and the text says so.
func labelList(entityType string, labelsOrTypes []string) string {
	if strings.EqualFold(entityType, "RELATIONSHIP") {
		if len(labelsOrTypes) == 0 {
			return "no relationship type"
		}
		return "relationship type " + strings.Join(labelsOrTypes, "|")
	}
	if len(labelsOrTypes) == 0 {
		return "no label"
	}
	return strings.Join(labelsOrTypes, "|")
}

func printConstraintDiff(w io.Writer, diff *neo4j.ConstraintDiff) {
	printMatchedLine(w, "constraints", len(diff.Match))

	for _, d := range diff.Drift {
		reportLine(w, "drift: %s (%s)", d.Desired.Name, d.Reason)
		printBlockers(w, "  blocker: ", d.Blockers)
	}

	for _, c := range diff.Create {
		reportLine(w, "create: %s", c.Statement)
	}

	for _, d := range diff.Drop {
		reportLine(w, "drop: %s (name: %s)", d.CreateStatement, d.Name)
	}

	printDiffSummary(w, "", "constraint(s)", diff.Excluded,
		tally{len(diff.Match), "matched"}, tally{len(diff.Drift), "drifted"},
		tally{len(diff.Create), "to create"}, tally{len(diff.Drop), "to drop"})
}

func printIndexDiff(w io.Writer, diff *neo4j.IndexDiff) {
	printMatchedLine(w, "indexes", len(diff.Match))

	for _, d := range diff.Drift {
		reportLine(w, "index drift: %s (%s)", d.Desired.Name, d.Reason)
		printBlockers(w, "  index blocker: ", d.Blockers)
	}

	for _, c := range diff.Create {
		reportLine(w, "index create: %s", c.Statement)
	}

	for _, d := range diff.Drop {
		reportLine(w, "index drop: %s (%s on %s)", d.Name, d.Type, labelList(d.EntityType, d.LabelsOrTypes))
	}

	// Listed apart from matches, so an unchecked index is never read as in sync.
	for _, u := range diff.Unverified {
		reportLine(w, "index unverified: %s (%s)", u.Desired.Name, u.Reason)
	}

	printDiffSummary(w, "index ", "index(es)", diff.Excluded,
		tally{len(diff.Match), "matched"}, tally{len(diff.Drift), "drifted"},
		tally{len(diff.Create), "to create"}, tally{len(diff.Drop), "to drop"},
		tally{len(diff.Unverified), "unverified"})

	if n := len(diff.Unverified); n > 0 {
		reportLine(w, "index note: %d index(es) could not be fully verified", n)
	}
}

// printBlockers writes one line per object a drift's create needs dropped, the constraints first. Pairing
// matches on identity as well as name, so a blocker can appear nowhere else in the report.
func printBlockers(w io.Writer, prefix string, b neo4j.Blockers) {
	for _, c := range b.Constraints {
		reportLine(w, "%s%s %q on %s(%s)", prefix, blockerKind(c.Type, "constraint"), c.Name,
			labelList(c.EntityType, c.LabelsOrTypes), strings.Join(c.Properties, ", "))
	}
	for _, i := range b.Indexes {
		line := fmt.Sprintf("%s%s %q on %s(%s)", prefix, blockerKind(i.Type, "index"), i.Name,
			labelList(i.EntityType, i.LabelsOrTypes), strings.Join(i.Properties, ", "))
		if i.OwningConstraint != "" {
			line += fmt.Sprintf(", which backs constraint %q: drop the constraint", i.OwningConstraint)
		}
		reportLine(w, "%s", line)
	}
}

// reportLine writes one line of the report through [termtext.String], since a remote object's text is the
// server's and could act on the terminal.
func reportLine(w io.Writer, format string, args ...any) {
	fmt.Fprintln(w, termtext.String(fmt.Sprintf(format, args...)))
}

func blockerKind(typ, noun string) string {
	if typ == "" {
		return noun
	}
	return typ + " " + noun
}
