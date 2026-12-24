package neo4j

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/internal/cli"
	"github.com/simon-lentz/yammm/internal/termtext"
	"github.com/simon-lentz/yammm/neo4j"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/schema/cypher"
)

func newDiffCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "diff <schema.yammm>",
		Short: "Compare a schema's graph type, constraints and indexes against a live Neo4j database",
		Long: "Compares the graph type, constraints and indexes `yammm gen --to cypher` emits for the schema with a live database's:\n" +
			"matched, drifted, to-create and to-drop, and for an index also unverified (present, but still populating or not reporting its vector configuration).\n\n" +
			"A plan with any drift, create or drop exits 1, and outranks an unverifiable definition, " +
			"which exits 3; a database whose constraints or indexes cannot be read exits 3; nothing is applied. " +
			"With --script, the output is the plan as a script for cypher-shell, which applies every change to the graph type in one transaction. " +
			"An undeclared index on a schema-owned label can be planned for a drop — declare it with @index/@@index/@vector/@fulltext/@@fulltext to keep it.",
		Args: cobra.ExactArgs(1),
		RunE: cli.WithDiagnostics(runDiff),
	}

	// The desired side is the script `yammm gen --to cypher` emits, so this command takes its whole flag set.
	registerConnectionFlags(cmd)
	cli.RegisterLabelFlags(cmd, "")
	cli.RegisterEditionFlag(cmd, "")
	cmd.Flags().Bool("script", false, "write the plan as a cypher-shell script instead of the report")

	cli.RegisterModuleRootFlag(cmd)
	return cmd
}

func runDiff(cmd *cobra.Command, args []string, sink *cli.DiagnosticSink) error {
	uri, _ := cmd.Flags().GetString("uri")
	username, _ := cmd.Flags().GetString("username")
	password, _ := cmd.Flags().GetString("password")
	database, _ := cmd.Flags().GetString("database")

	if uri == "" {
		return cli.Usagef("--uri is required (or set YAMMM_NEO4J_URI)")
	}
	// The driver reads an empty name as the user's home database.
	if database == "" {
		return cli.Usagef("invalid --database \"\": the name is empty")
	}
	driver, err := newDriver(cmd.Context(), uri, username, password)
	if err != nil {
		return err
	}
	defer driver.Close(cmd.Context())
	c, err := cli.CypherConfig(cmd)
	if err != nil {
		return err
	}

	s, err := cli.LoadSchema(cmd, sink, args[0])
	if err != nil {
		return err
	}

	connect := func(ctx context.Context) (queryRunner, error) {
		if err := verifyConnectivity(ctx, driver, uri); err != nil {
			return nil, err
		}
		return driverQueries(driver), nil
	}
	write := reportPlan
	if script, _ := cmd.Flags().GetBool("script"); script {
		write = writeScript
	}
	return diffSchema(cmd.Context(), cmd.OutOrStdout(), sink, connect, database, c, s, write)
}

// diffSchema generates the desired side of s under c and adds its issues to sink, then connects, reads the
// remote state and writes the plan to w. A schema the generators refuse is reported without a connection.
func diffSchema(ctx context.Context, w io.Writer, sink *cli.DiagnosticSink,
	connect func(context.Context) (queryRunner, error), database string,
	c cypher.Config, s schema.Schema, write func(io.Writer, neo4j.Plan) error,
) error {
	_, generated := cli.GenerateCypher(c, s)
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

	if err := write(w, plan); err != nil {
		return err
	}
	return cli.ExitBecause(diffExit(plan), diffReason(plan))
}

// diffReason states what [diffExit] reads in plan: the changes, or the indexes it could not verify.
func diffReason(plan neo4j.Plan) string {
	elements, constraints, indexes := changes(plan)
	if elements+constraints+indexes > 0 {
		return fmt.Sprintf("the database differs from the schema: %d graph type, %d constraint and %d index change(s) in the plan", elements, constraints, indexes)
	}
	return fmt.Sprintf("%d index(es) could not be verified", len(plan.Indexes.Unverified))
}

// changes counts the changes of each part of plan.
func changes(plan neo4j.Plan) (elements, constraints, indexes int) {
	gt, cs, is := plan.GraphType, plan.Constraints, plan.Indexes
	return len(gt.Drift) + len(gt.Create) + len(gt.Drop), len(cs.Drift) + len(cs.Create) + len(cs.Drop), len(is.Drift) + len(is.Create) + len(is.Drop)
}

// remoteRowIssues keeps the issues of result that judge a remote row.
func remoteRowIssues(result diagnostic.Result) diagnostic.Result {
	collector := diagnostic.NewCollector(diagnostic.NoLimit)
	for issue := range result.Issues() {
		if issue.Code() == neo4j.E_NEO4J_INVALID_REMOTE_OBJECT {
			collector.Collect(issue)
		}
	}
	return collector.Result()
}

func reportPlan(w io.Writer, plan neo4j.Plan) error {
	printGraphTypeDiff(w, &plan.GraphType)
	printConstraintDiff(w, &plan.Constraints)
	printIndexDiff(w, &plan.Indexes)
	return nil
}

// writeScript writes the plan for cypher-shell, which runs a statement outside :begin and :commit in a
// transaction of its own. It refuses a remote name that could act on the terminal, since an escaped one names
// no object.
func writeScript(w io.Writer, plan neo4j.Plan) error {
	var b strings.Builder
	for _, statements := range plan.Transactions() {
		if len(statements) > 1 {
			b.WriteString(":begin\n")
		}
		for _, statement := range statements {
			if safe := termtext.String(statement); safe != statement {
				return cli.Runtimef("no script can hold a name that could act on the terminal: %s", safe)
			}
			b.WriteString(statement + ";\n")
		}
		if len(statements) > 1 {
			b.WriteString(":commit\n")
		}
	}
	fmt.Fprint(w, b.String())
	return nil
}

// remoteState is the constraints and the indexes the database reported.
type remoteState struct {
	constraints []neo4j.RemoteConstraint
	indexes     []neo4j.RemoteIndex
}

// fetchRemoteState reads both halves of the database side through run.
func fetchRemoteState(ctx context.Context, run queryRunner, database string) (remoteState, error) {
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

// diffExit maps the plan onto an exit code. Drift wins, and an unverified index must not exit 0, or a
// drift gate would read "no drift" from a comparison that never ran.
func diffExit(plan neo4j.Plan) int {
	if elements, constraints, indexes := changes(plan); elements+constraints+indexes > 0 {
		return cli.ExitValidation
	}
	if len(plan.Indexes.Unverified) > 0 {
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

// printDiffSummary writes the trailing tally line. excluded has its own line, which says why with
// notCompared, since the diff did not compare those objects and "0 to drop" must not read as the whole
// database.
func printDiffSummary(w io.Writer, prefix, noun string, excluded int, notCompared string, buckets ...tally) {
	total := 0
	parts := make([]string, len(buckets))
	for i, b := range buckets {
		total += b.n
		parts[i] = fmt.Sprintf("%d %s", b.n, b.what)
	}
	fmt.Fprintln(w)
	reportLine(w, "%ssummary: %s (total: %d)", prefix, strings.Join(parts, ", "), total)
	if excluded > 0 {
		reportLine(w, "%snote: %d database %s were not compared — %s", prefix, excluded, noun, notCompared)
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

func printGraphTypeDiff(w io.Writer, diff *neo4j.GraphTypeDiff) {
	printMatchedLine(w, "elements", len(diff.Match))

	for _, d := range diff.Drift {
		reportLine(w, "graph type drift: %s (%s)", labelList(d.Desired.EntityType, []string{d.Desired.LabelOrType}), d.Reason)
		printBlockers(w, "  graph type blocker: ", d.Blockers)
	}

	for _, e := range diff.Create {
		reportLine(w, "graph type create: %s", e.Statement)
	}

	for _, e := range diff.Drop {
		reportLine(w, "graph type drop: %s", labelList(e.EntityType, []string{e.LabelOrType}))
	}

	printDiffSummary(w, "graph type ", "element(s)", len(diff.Excluded),
		"on a label or relationship type this schema does not declare, or under --edition community",
		tally{len(diff.Match), "matched"}, tally{len(diff.Drift), "drifted"},
		tally{len(diff.Create), "to create"}, tally{len(diff.Drop), "to drop"})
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

	printDiffSummary(w, "", "constraint(s)", len(diff.Excluded),
		"on a label or relationship type this schema does not declare, or of a kind it cannot express",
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

	for _, s := range diff.Served {
		reportLine(w, "index served: %s (by constraint %s)", s.Desired.Name, s.Constraint.Name)
	}

	printDiffSummary(w, "index ", "index(es)", len(diff.Excluded),
		"on a label this schema does not declare, of a kind it cannot express, or backing a constraint",
		tally{len(diff.Match), "matched"}, tally{len(diff.Drift), "drifted"},
		tally{len(diff.Create), "to create"}, tally{len(diff.Drop), "to drop"},
		tally{len(diff.Unverified), "unverified"}, tally{len(diff.Served), "served by a constraint"})

	if n := len(diff.Unverified); n > 0 {
		reportLine(w, "index note: %d index(es) could not be fully verified", n)
	}
}

// printBlockers writes one line per object a drift's create needs dropped, the constraints first. Pairing
// matches on identity as well as name, so a blocker can appear nowhere else in the report.
func printBlockers(w io.Writer, prefix string, b neo4j.Blockers) {
	for _, c := range b.Constraints {
		reportLine(w, "%s%s constraint %q on %s(%s)", prefix, c.Type, c.Name,
			labelList(c.EntityType, c.LabelsOrTypes), strings.Join(c.Properties, ", "))
	}
	for _, i := range b.Indexes {
		line := fmt.Sprintf("%s%s index %q on %s(%s)", prefix, i.Type, i.Name,
			labelList(i.EntityType, i.LabelsOrTypes), strings.Join(i.Properties, ", "))
		if i.OwningConstraint != "" {
			line += fmt.Sprintf(", which backs constraint %q: drop the constraint", i.OwningConstraint)
		}
		reportLine(w, "%s", line)
	}
	for _, e := range b.Elements {
		reportLine(w, "%selement on %s", prefix, labelList(e.EntityType, []string{e.LabelOrType}))
	}
}

// reportLine writes one line of the report through [termtext.String], since a remote object's text is the
// server's and could act on the terminal.
func reportLine(w io.Writer, format string, args ...any) {
	fmt.Fprintln(w, termtext.String(fmt.Sprintf(format, args...)))
}
