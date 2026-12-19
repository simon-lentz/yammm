package snapshot_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/raceskip"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/snapshot"
)

// sbUnderCount names why a document holding a break of a and one of b draws fewer issues than the two draw
// apart.
type sbUnderCount struct {
	cause string
	a, b  []string
}

var sbUnderCounts = []sbUnderCount{
	{
		cause: "One schema change fixes every position that names a type, so a type that cannot hold a root is one break.",
		a:     []string{"group of a part type", "root of a part type"},
		b:     []string{"duplicate of a part type"},
	},
	{
		cause: "A refused stored key is that one break, so a record's key is not compared with it.",
		a:     []string{"duplicate instance whose key disagrees with its property"},
		b:     []string{"duplicate stating another key than its instance"},
	},
	{
		cause: "A root whose key a check refused holds no (one) count and no record fact.",
		a: []string{
			"stored key component not a scalar",
			"stored key disagrees with its property",
			"stored key of another arity",
		},
		b: []string{
			"absent record beside an edge under a (one) association",
			"absent record beside two edges under a (one) association",
			"absent record twice beside an edge under a (one) association",
			"absent record twice beside two edges under a (one) association",
			"absent record under an optional (one) association beside two edges",
			"edge to a refused root's stated address beside an accepted one under a (one) association",
			"empty record under a (one) association beside an edge and a target_missing record",
			"record outside its bounds beside an edge under a (one) association",
			"record with no source row at one key, beside another root holding nothing under its association",
			"refused absent record beside an absent record and two edges under a (one) association",
			"target_missing record naming a root",
			"two edges under a (one) association",
		},
	},
	{
		cause: "No check judges the records at an address two roots stand at.",
		a: []string{
			"absent record twice under a (one) association",
			"empty record twice under a (many) association",
			"record with no source row under one association, beside a root holding nothing under another",
			"root with no record under a required association",
			"two records outside their bounds under a (one) association",
		},
		b: []string{
			"two roots at one address, the second holding an edge the first has an absent record for",
		},
	},
	{
		cause: "One association reports each record fact and its (one) count once, and the two rows edit its records.",
		a: []string{
			"record with no source row at one key, beside another root holding nothing under its association",
		},
		b: []string{
			"absent record beside an edge under a (one) association",
			"absent record twice beside an edge under a (one) association",
			"empty record under a (one) association beside an edge and a target_missing record",
			"record outside its bounds beside an edge under a (one) association",
			"record with an undocumented reason beside an edge under a (one) association",
			"target_missing record naming a root beside an edge under a required (one) association",
		},
	},
	{
		cause: "One association reports each record fact and its (one) count once, and the two rows edit its records.",
		a: []string{
			"absent record beside an edge under a (one) association",
		},
		b: []string{
			"absent record beside two edges under a (one) association",
			"absent record twice beside an edge under a (one) association",
			"absent record twice beside two edges under a (one) association",
			"refused absent record beside an absent record and two edges under a (one) association",
		},
	},
	{
		cause: "One association reports each record fact and its (one) count once, and the two rows edit its records.",
		a: []string{
			"record outside its bounds beside an edge under a (one) association",
		},
		b: []string{
			"absent record beside two edges under a (one) association",
			"absent record twice beside two edges under a (one) association",
			"edge to a refused root's stated address beside an accepted one under a (one) association",
			"empty record under a (one) association beside an edge and a target_missing record",
			"refused absent record beside an absent record and two edges under a (one) association",
		},
	},
	{
		cause: "One association reports each record fact and its (one) count once, and the two rows edit its records.",
		a: []string{
			"absent record twice beside an edge under a (one) association",
		},
		b: []string{
			"absent record beside two edges under a (one) association",
			"absent record twice beside two edges under a (one) association",
			"refused absent record beside an absent record and two edges under a (one) association",
		},
	},
	{
		cause: "One association reports each record fact and its (one) count once, and the two rows edit its records.",
		a: []string{
			"empty record under a (one) association beside an edge and a target_missing record",
		},
		b: []string{
			"absent record twice beside two edges under a (one) association",
			"edge to a refused root's stated address beside an accepted one under a (one) association",
			"refused absent record beside an absent record and two edges under a (one) association",
		},
	},
	{
		cause: "One association reports each record fact and its (one) count once, and the two rows edit its records.",
		a: []string{
			"absent record beside two edges under a (one) association",
		},
		b: []string{
			"empty record under a (one) association beside an edge and a target_missing record",
		},
	},
	{
		cause: "One association reports each record fact and its (one) count once, and the two rows edit its records.",
		a: []string{
			"target_missing record naming a root beside an edge under a required (one) association",
		},
		b: []string{
			"edge to a refused root's stated address beside an accepted one under a (one) association",
		},
	},
	{
		cause: "An edge a check refused is no (one) count and no record beside another.",
		a: []string{
			"edge target row out of range under a required association",
		},
		b: []string{
			"absent record beside an edge under a (one) association",
			"empty record under a (one) association beside an edge and a target_missing record",
			"record outside its bounds beside an edge under a (one) association",
		},
	},
	{
		cause: "A duplicate record a check refused resolves no conflict.",
		a: []string{
			"duplicate stating a parent key",
			"duplicate stating a relation",
		},
		b: []string{
			"duplicate whose conflict is another root",
			"duplicate whose conflict is no root",
			"duplicate whose conflict key is empty",
			"duplicate whose conflict key has another arity",
		},
	},
	{
		cause: "A record states a parent once, whichever of its fields say so.",
		a: []string{
			"duplicate stating a parent key",
		},
		b: []string{
			"duplicate stating a relation",
		},
	},
	{
		cause: "A duplicate record a check refused resolves no conflict.",
		a: []string{
			"duplicate with no row",
		},
		b: []string{
			"duplicate instance stating another row",
			"duplicate instance whose key disagrees with its property",
			"duplicate instance with an undeclared property",
			"duplicate whose conflict is another root",
		},
	},
	{
		cause: "The two rows edit one child, so the siblings no longer share a key.",
		a: []string{
			"(many) sibling whose key is its neighbour's and not its property's",
			"composed child of another type",
			"composed child with no row",
		},
		b: []string{
			"two (many) siblings at the key of one whose key is not its property's",
		},
	},
	{
		cause: "The two rows state one member of one object, which is one break.",
		a: []string{
			"edge under an undeclared relation",
		},
		b: []string{
			"refused edge whose target is no root",
		},
	},
}

func (u sbUnderCount) names(a, b string) bool {
	return slices.Contains(u.a, a) && slices.Contains(u.b, b) || slices.Contains(u.a, b) && slices.Contains(u.b, a)
}

func sbUnderCause(a, b string) (string, bool) {
	for _, u := range sbUnderCounts {
		if u.names(a, b) {
			return u.cause, true
		}
	}
	return "", false
}

// sbJudged counts the failures of a read beside the required record's warning, which each record draws alone
// under revalidation.
func sbJudged(res diag.Result) int {
	n := 0
	for issue := range res.Issues() {
		if (issue.Severity() == diag.Fatal || issue.Severity() == diag.Error) && issue.Code() != diag.W_SNAPSHOT_UNRESOLVED_REQUIRED {
			n++
		}
	}
	return n
}

// sbApply applies each list of edits, and reports false where an edit no longer matches once: the two rows
// then write to one place.
func sbApply(doc string, edits ...[][2]string) (string, bool) {
	for _, list := range edits {
		for _, e := range list {
			if strings.Count(doc, e[0]) != 1 {
				return "", false
			}
			doc = strings.Replace(doc, e[0], e[1], 1)
		}
	}
	return doc, true
}

func sbRevalidated(row sbRow) int {
	n := 0
	for _, w := range row.want {
		if w.onlyReval {
			n++
		}
	}
	return n
}

// The pair draws the sum, or less for a cause [sbUnderCounts] names or where a refused root is not
// revalidated. The table is exact: every pair it names draws less.
func TestRead_TwoBreaksDrawTheIssuesOfEach(t *testing.T) {
	t.Parallel()
	// The race detector multiplies the cost of each Verify.
	raceskip.Skip(t)
	s, doc := singleBreakDoc(t)
	rows := sbRows()
	verify := func(mode sbMode, text string) int {
		return sbJudged(diagtest.CaptureErr(t, func(warn func(diag.Issue)) error {
			return snapshot.Verify(t.Context(), rehashDocument(t, []byte(text)), s, append([]snapshot.Option{snapshot.WithWarnings(warn)}, mode.opts...)...)
		}))
	}
	apart := make([]int, len(rows))
	var plain map[[2]int]int
	for _, mode := range sbModes() {
		for i, row := range rows {
			text, ok := sbApply(doc, row.edits)
			if !ok {
				t.Fatalf("row %q does not apply", row.name)
			}
			apart[i] = verify(mode, text)
		}
		pairs := make(map[[2]int]int)
		for i, a := range rows {
			for j := i + 1; j < len(rows); j++ {
				b := rows[j]
				text, ok := sbApply(doc, a.edits, b.edits)
				if !ok {
					continue
				}
				n := verify(mode, text)
				pairs[[2]int{i, j}] = n
				sum := apart[i] + apart[j]
				cause, named := sbUnderCause(a.name, b.name)
				switch {
				case n > sum:
					t.Errorf("%s: %q and %q draw %d issues, more than their %d apart", mode.name, a.name, b.name, n, sum)
				case n < sum && !named && !sbLostToRevalidation(mode, plain[[2]int{i, j}], n, sbRevalidated(a)+sbRevalidated(b)):
					t.Errorf("%s: %q and %q draw %d issues of their %d apart, for no named cause", mode.name, a.name, b.name, n, sum)
				case n == sum && named && !mode.reval:
					t.Errorf("%s: %q and %q draw all %d issues, and the table names %q", mode.name, a.name, b.name, n, cause)
				}
			}
		}
		if !mode.reval {
			plain = pairs
		}
	}
}

// sbLostToRevalidation reports whether a pair's count holds every issue its plain read draws and at most
// revalued findings beside them.
func sbLostToRevalidation(mode sbMode, plain, n, revalued int) bool {
	return mode.reval && revalued > 0 && n >= plain && n <= plain+revalued
}

// It leaves two records the validator reads as one, whichever the document writes first. A lone one is read
// as the data it is.
func TestRead_ADanglingEdgeBesideAnotherRecordStopsRevalidation(t *testing.T) {
	t.Parallel()
	const (
		sound    = `{"target_type":1,"target_key":["c1"],"properties":{"since":99999}}`
		dangling = `{"target_type":1,"target_key":["c7"],"properties":{"since":1999}}`
		other    = `{"target_type":1,"target_key":["c8"],"properties":{"since":99999}}`
	)
	s, doc := singleBreakDoc(t)
	for _, c := range []struct {
		name   string
		edges  string
		record string
		want   []diag.Code
	}{
		{"the sound edge first", sound + `,` + dangling, "", []diag.Code{diag.E_SNAPSHOT_DANGLING_REFERENCE}},
		{"the sound edge last", dangling + `,` + sound, "", []diag.Code{diag.E_SNAPSHOT_DANGLING_REFERENCE}},
		{"two edges that name no root", dangling + `,` + other, "", []diag.Code{diag.E_SNAPSHOT_DANGLING_REFERENCE, diag.E_SNAPSHOT_DANGLING_REFERENCE}},
		{"one edge that names no root beside a record", dangling, sbLost("p1", "EMPLOYER", 1, `["c9"]`, `{"since":99999}`), []diag.Code{diag.E_SNAPSHOT_DANGLING_REFERENCE, diag.W_SNAPSHOT_UNRESOLVED_REQUIRED}},
		{"one edge that names no root", other, "", []diag.Code{diag.E_SNAPSHOT_DANGLING_REFERENCE, diag.E_CONSTRAINT_FAIL}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			edited := editOnce(t, doc, sbEmployer, `"EMPLOYER":[`+c.edges+`]`)
			if c.record != "" {
				edited = editOnce(t, edited, sbUnresolved, sbUnresolved+c.record+`,`)
			}
			res := diagtest.CaptureErr(t, func(warn func(diag.Issue)) error {
				return snapshot.Verify(t.Context(), rehashDocument(t, []byte(edited)), s, snapshot.WithRevalidation(diag.Error), snapshot.WithIssueLimit(0), snapshot.WithWarnings(warn))
			})
			// The document's two required records at p2 draw their warning at this severity.
			if n := sbFailures(res) - 2; n != len(c.want) {
				t.Errorf("%d issues beside the two records' warnings, want %v: %s", n, c.want, res)
			}
			for _, code := range c.want {
				if !hasCode(res, code) {
					t.Errorf("no %s: %s", code, res)
				}
			}
		})
	}
}

const rootlessTypeSchema = `schema "rl"

abstract type Base {
	id String primary
	--> OWNER (one) Company
	--> PATRON (_:one) Company
}

type Company {
	id String primary
}
`

// It owes no required association and is in no (one) count. A break its records show by themselves stays its
// own.
func TestRead_ARootOfATypeThatCannotHoldOneHoldsNoAddress(t *testing.T) {
	t.Parallel()
	s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadString(t.Context(), rootlessTypeSchema, "rl.yammm", schema.WithWarnings(warn))
	})
	if diagtest.Err(res) != nil {
		t.Fatalf("schema: %s", res)
	}
	g := graph.New(s)
	vi, res := diagtest.Issues(t, func() (instance.ValidInstance, error) {
		return instance.NewValidator(s).ValidateOne(t.Context(), "Company", instance.RawInstance{Properties: map[string]any{"id": "c1"}})
	})
	if diagtest.Err(res) != nil {
		t.Fatalf("validate: %s", res)
	}
	if err := g.Add(t.Context(), vi); err != nil {
		t.Errorf("Add: %v", err)
	}
	data, res := diagtest.Issues(t, func() ([]byte, error) {
		return snapshot.Marshal(t.Context(), g.Snapshot())
	})
	if diagtest.Err(res) != nil {
		t.Fatalf("Marshal: %s", res)
	}
	doc := string(data)
	doc = editOnce(t, doc, `"types":[{"schema":"rl","name":"Company"}]`, `"types":[{"schema":"rl","name":"Base"},{"schema":"rl","name":"Company"}]`)
	doc = strings.Replace(doc, `{"type":0,"items":[{"key":["c1"]`, `{"type":1,"items":[{"key":["c1"]`, 1)
	const absent = `{"source_type":0,"source_key":["b1"],"relation":"OWNER","target_type":1,"target_key":null,"required":true,"reason":"absent"}`
	const optional = `{"source_type":0,"source_key":["b1"],"relation":"PATRON","target_type":1,"target_key":null,"required":false,"reason":"absent"}`
	root := func(edges string) [2]string {
		return [2]string{`"instances":[`, `"instances":[{"type":0,"items":[{"key":["b1"],"properties":{"id":"b1"},` + edges + `"provenance":null}]},`}
	}
	for _, c := range []struct {
		name  string
		edits [][2]string
		want  int
	}{
		{"holding nothing under a required association", [][2]string{root(``)}, 1},
		{"holding two edges under a (one) association", [][2]string{root(`"edges":{"OWNER":[{"target_type":1,"target_key":["c1"],"properties":{}},{"target_type":1,"target_key":["c1"],"properties":{}}]},`)}, 1},
		{"holding two absent records", [][2]string{root(``), {sbUnresolved, sbUnresolved + absent + `,` + absent}}, 1},
		{"holding an absent record under an optional association", [][2]string{root(``), {sbUnresolved, sbUnresolved + optional}}, 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			edited := doc
			for _, e := range c.edits {
				edited = editOnce(t, edited, e[0], e[1])
			}
			read := diagtest.CaptureErr(t, func(warn func(diag.Issue)) error {
				return snapshot.Verify(t.Context(), rehashDocument(t, []byte(edited)), s, snapshot.WithIssueLimit(0), snapshot.WithWarnings(warn))
			})
			if sbFailures(read) != c.want || !hasCode(read, diag.E_SNAPSHOT_INVALID_ROOT) {
				t.Errorf("the reader draws %d issues, want %d: %s", sbFailures(read), c.want, read)
			}
		})
	}
}

// The number it reads as can read back where the literal does not.
func TestRead_ARefusedKeyIsNamedAsSpelled(t *testing.T) {
	t.Parallel()
	s, doc := singleBreakDoc(t)
	root := func(key string) [][2]string {
		return [][2]string{{sbC2, `{"key":` + key + `,"properties":{"id":"c2"},"provenance":null}`}}
	}
	employer := [2]string{sbEmployer, `"EMPLOYER":[{"target_type":1,"target_key":[[2.0]],"properties":{"since":1999}}]`}
	for _, c := range []struct {
		name  string
		edits [][2]string
		want  string
		pk    string
	}{
		{"a negative zero", root(`[-0]`), `stores key [-0], whose component 0`, `[-0]`},
		{"a number another rendering reads back", root(`[1.0]`), `stores key [1.0], whose component 0`, `[1.0]`},
		{"a nested number", root(`[[1.0]]`), `stores key [[1.0]], whose component 0`, `[[1.0]]`},
		{
			"a nested number of a duplicate's instance",
			[][2]string{{sbDups, sbDups + `{"type":1,"key":[[1.0]],"instance":{"key":[[1.0]],"properties":{"id":"c1"},"provenance":null},"conflict":{"type":1,"key":["c1"]}},`}},
			`stores key [[1.0]], whose component 0`, `[[1.0]]`,
		},
		{
			"a duplicate record's own key",
			[][2]string{{sbDups, sbDups + `{"type":1,"key":[1.0],` + sbDupInstance + `,"conflict":{"type":1,"key":["c1"]}},`}},
			`duplicate record 0 states key [1.0], whose component 0 is not a scalar graph.ParseKey reads back`, `[1.0]`,
		},
		{
			"a duplicate record with no key of its own",
			[][2]string{{sbDups, sbDups + `{"type":1,` + sbDupInstance + `,"conflict":{"type":1,"key":["c1"]}},`}},
			`states key [] but its instance carries ["c1"]`, "",
		},
		{"an edge's target", [][2]string{employer}, `carries target key [[2.0]], whose component 0`, ""},
		{
			"an edge's target and its refused source",
			[][2]string{employer, {sbP1, `{"key":[1.0],"properties":{"age":30,"id":"p1"},"edges":{`}},
			`edge 0 of [1.0] under "EMPLOYER" carries target key [[2.0]]`, "",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			edited := doc
			for _, e := range c.edits {
				edited = editOnce(t, edited, e[0], e[1])
			}
			res := diagtest.CaptureErr(t, func(warn func(diag.Issue)) error {
				return snapshot.Verify(t.Context(), rehashDocument(t, []byte(edited)), s, snapshot.WithIssueLimit(0), snapshot.WithWarnings(warn))
			})
			if !strings.Contains(res.String(), c.want) {
				t.Fatalf("the refusal does not name the key as spelled: %s", res)
			}
			if c.pk == "" {
				return
			}
			for issue := range res.Issues() {
				if !strings.Contains(issue.Message(), c.want) {
					continue
				}
				for _, d := range issue.Details() {
					if d.Key == diag.DetailKeyPK && d.Value != c.pk {
						t.Errorf("the detail names %s, want %s", d.Value, c.pk)
					}
				}
			}
		})
	}
}

// Its key is read for its address before the key rule refuses it.
func TestRead_ARootOfATypeThatCannotHoldOneNamesItsKeyAsSpelled(t *testing.T) {
	t.Parallel()
	s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadString(t.Context(), rootlessTypeSchema, "rl.yammm", schema.WithWarnings(warn))
	})
	if diagtest.Err(res) != nil {
		t.Fatalf("schema: %s", res)
	}
	g := graph.New(s)
	data, res := diagtest.Issues(t, func() ([]byte, error) {
		return snapshot.Marshal(t.Context(), g.Snapshot())
	})
	if diagtest.Err(res) != nil {
		t.Fatalf("Marshal: %s", res)
	}
	doc := string(data)
	doc = editOnce(t, doc, `"types":[]`, `"types":[{"schema":"rl","name":"Base"}]`)
	doc = editOnce(t, doc, `"instances":[]`, `"instances":[{"type":0,"items":[{"key":[[1.0]],"properties":{"id":"b1"},"provenance":null}]}]`)
	read := diagtest.CaptureErr(t, func(warn func(diag.Issue)) error {
		return snapshot.Verify(t.Context(), rehashDocument(t, []byte(doc)), s, snapshot.WithIssueLimit(0), snapshot.WithWarnings(warn))
	})
	if !strings.Contains(read.String(), `stores key [[1.0]], whose component 0`) {
		t.Errorf("the refusal does not name the key as spelled: %s", read)
	}
}
