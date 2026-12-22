package cli_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/graph/snapshot"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/cli"
	"github.com/simon-lentz/yammm/internal/cli/clitest"
	"github.com/simon-lentz/yammm/schema"
)

// people returns a document of persons, the first on line 2.
func people(persons ...string) string {
	return "{\"Person\": [\n" + strings.Join(persons, ",\n") + "\n]}"
}

// findings names each issue by its code and place and by its related places.
func findings(issues []clitest.Issue) []string {
	place := func(span *clitest.Span, source, at string) string {
		if span == nil {
			return path.Base(source) + " " + at
		}
		return fmt.Sprintf("%s:%d", path.Base(span.Source), span.Start.Line)
	}
	var out []string
	for _, i := range issues {
		parts := []string{i.Code + " " + place(i.Span, i.SourceName, i.Path)}
		for _, r := range i.Related {
			parts = append(parts, r.Message+" "+place(r.Span, r.SourceName, r.Path))
		}
		out = append(out, strings.Join(parts, ", "))
	}
	return out
}

// A target the document holds and refuses draws its own refusal alone. Every holder of a key after the first
// draws E_DUPLICATE_PK once, whichever holders the validator refused.
func TestDataCommands_JudgeTheDocumentAndNotTheGraph(t *testing.T) {
	t.Parallel()
	const (
		refusedBoss = `{"id": "boss", "manager": {"_target_id": "boss"}}`
		bossB       = `{"id": "boss", "name": "B", "manager": {"_target_id": "boss"}}`
		bossC       = `{"id": "boss", "name": "C", "manager": {"_target_id": "boss"}}`
		workerA     = `{"id": "a", "name": "A", "manager": {"_target_id": "boss"}}`
		workerB     = `{"id": "b", "name": "B", "manager": {"_target_id": "boss"}}`
		strayA      = `{"id": "a", "name": "A", "manager": {"_target_id": "nobody"}}`
	)
	for _, c := range []struct {
		name   string
		schema string
		files  []string // the contents of a.json and b.json
		want   []string
	}{
		{"a refused target", "managers", []string{people(refusedBoss, workerA, workerB)}, []string{
			"E_MISSING_REQUIRED a.json:2",
		}},
		{"a target the document never states", "managers", []string{people(refusedBoss, strayA, workerB)}, []string{
			"E_MISSING_REQUIRED a.json:2", "E_UNRESOLVED_REQUIRED a.json:3",
		}},
		{"a refused target of the relation's type", "teams", []string{`{"Team": [{"id": "t"}], "Person": [
{"id": "p", "name": "P", "team": {"_target_id": "t"}}
]}`}, []string{"E_MISSING_REQUIRED a.json:1"}},
		{"a refused root of another type with the target's key", "teams", []string{people(
			`{"id": "p", "name": "P", "team": {"_target_id": "t"}}`, `{"id": "t", "team": {"_target_id": "t"}}`,
		)}, []string{"E_UNRESOLVED_REQUIRED a.json:2", "E_MISSING_REQUIRED a.json:3"}},
		{"a duplicate the graph refuses", "managers", []string{people(bossB, bossC)}, []string{
			"E_DUPLICATE_PK a.json:3, first declared here a.json:2",
		}},
		{"a refused first holder", "managers", []string{people(refusedBoss, bossB)}, []string{
			"E_MISSING_REQUIRED a.json:2", "E_DUPLICATE_PK a.json:3, first declared here a.json:2",
		}},
		{"a refused last holder", "managers", []string{people(bossB, refusedBoss)}, []string{
			"E_DUPLICATE_PK a.json:3, first declared here a.json:2", "E_MISSING_REQUIRED a.json:3",
		}},
		{"a refused first holder of three", "managers", []string{people(refusedBoss, bossB, bossC)}, []string{
			"E_MISSING_REQUIRED a.json:2",
			"E_DUPLICATE_PK a.json:3, first declared here a.json:2", "E_DUPLICATE_PK a.json:4, first declared here a.json:2",
		}},
		{"two refused holders", "managers", []string{people(refusedBoss, refusedBoss)}, []string{
			"E_MISSING_REQUIRED a.json:2", "E_DUPLICATE_PK a.json:3, first declared here a.json:2", "E_MISSING_REQUIRED a.json:3",
		}},
		{"three refused holders", "managers", []string{people(refusedBoss, refusedBoss, refusedBoss)}, []string{
			"E_MISSING_REQUIRED a.json:2", "E_DUPLICATE_PK a.json:3, first declared here a.json:2", "E_MISSING_REQUIRED a.json:3",
			"E_DUPLICATE_PK a.json:4, first declared here a.json:2", "E_MISSING_REQUIRED a.json:4",
		}},
		{"a key the validator cannot read", "managers", []string{people(
			`{"id": 7, "name": "A", "manager": {"_target_id": "boss"}}`,
			`{"id": 7, "name": "B", "manager": {"_target_id": "boss"}}`, bossC,
		)}, []string{"E_TYPE_MISMATCH a.json:2", "E_TYPE_MISMATCH a.json:3"}},
		{"a key two files hold", "managers", []string{people(bossB), people(bossC)}, []string{
			"E_DUPLICATE_PK b.json:2, first declared here a.json:2",
		}},
		{"a target one file refuses and another names", "managers", []string{people(refusedBoss), people(workerA, bossB)}, []string{
			"E_MISSING_REQUIRED a.json:2", "E_DUPLICATE_PK b.json:3, first declared here a.json:2",
		}},
	} {
		dir := t.TempDir()
		var paths []string
		for i, content := range c.files {
			paths = append(paths, filepath.Join(dir, []string{"a.json", "b.json"}[i]))
			require.NoError(t, os.WriteFile(paths[i], []byte(content), 0o600))
		}
		for command, args := range dataCommands(t, "testdata/"+c.schema+".yammm", paths...) {
			t.Run(c.name+"/"+command, func(t *testing.T) {
				t.Parallel()
				r := clitest.Run(t, args...)
				assert.Equal(t, cli.ExitValidation, r.Code)
				assert.Equal(t, c.want, findings(r.Issues(t)), r.Stderr)
			})
		}
	}
}

// The instances of the merged file are earlier holders of their keys, named by the path the file records.
func TestSnapshotSaveInto_TheMergedFileHoldsItsKeys(t *testing.T) {
	t.Parallel()
	base := clitest.Save(t, "testdata/managers.yammm",
		clitest.WriteFile(t, "base.json", `{"Person": [{"id": "boss", "name": "Boss", "manager": {"_target_id": "boss"}}]}`))
	for name, c := range map[string]struct {
		more string
		want []string
	}{
		"a refused holder and a refused target": {
			people(
				`{"id": "boss", "manager": {"_target_id": "boss"}}`,
				`{"id": "z", "name": "Z", "manager": {"_target_id": "q"}}`,
				`{"id": "q", "manager": {"_target_id": "q"}}`,
			),
			[]string{
				"E_DUPLICATE_PK more.json:2, first declared here base.json $.Person[0]",
				"E_MISSING_REQUIRED more.json:2", "E_MISSING_REQUIRED more.json:4",
			},
		},
		"a refused holder and a valid one": {
			people(
				`{"id": "boss", "manager": {"_target_id": "boss"}}`,
				`{"id": "boss", "name": "B2", "manager": {"_target_id": "boss"}}`,
			),
			[]string{
				"E_DUPLICATE_PK more.json:2, first declared here base.json $.Person[0]",
				"E_MISSING_REQUIRED more.json:2",
				"E_DUPLICATE_PK more.json:3, first declared here base.json $.Person[0]",
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := clitest.Run(t, "snapshot", "save", "--json", "-o", filepath.Join(t.TempDir(), "out.ys"), "--into", base,
				"testdata/managers.yammm", clitest.WriteFile(t, "more.json", c.more))
			assert.Equal(t, cli.ExitValidation, r.Code)
			assert.Equal(t, c.want, findings(r.Issues(t)), r.Stderr)
		})
	}
}

// The document refuses an entry type of the missing target's name and key. The merged file's root targets the
// deep schema's type, so E_UNRESOLVED_REQUIRED stays.
func TestSnapshotSaveInto_ReportsAMissingTargetOfARootTheEntryCannotName(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for name, src := range map[string]string{
		"entry.yammm": `schema "entry"

import "./base" as base

type Beacon {
	id String primary
	--> LINK (one) Target
}

type Target {
	id String primary
	n Integer[0, 5]
}
`,
		"base.yammm": `schema "base"

import "./deep" as deep

type Basin {
	id String primary
	--> LIGHT (_:one) deep.Beacon
}
`,
		"deep.yammm": `schema "deep"

type Beacon {
	id String primary
	--> LINK (one) Target
}

type Target {
	id String primary
}
`,
	} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(src), 0o600))
	}
	entry := filepath.Join(dir, "entry.yammm")
	s := loadSchema(t, entry)
	var deep schema.Schema
	for member := range s.Closure() {
		if member.Name() == "deep" {
			deep = member
		}
	}
	beacon, err := instance.NewValidator(deep).ValidateOne(t.Context(), "Beacon",
		instance.RawInstance{Properties: map[string]any{"id": "b1", "link": map[string]any{"_target_id": "t1"}}})
	require.NoError(t, err)
	g := graph.New(s)
	require.NoError(t, g.Add(t.Context(), beacon))
	data, err := snapshot.Marshal(t.Context(), g.Snapshot())
	require.NoError(t, err)

	r := clitest.Run(t, "snapshot", "save", "--json", "-o", filepath.Join(dir, "out.ys"),
		"--into", clitest.WriteFile(t, "base.ys", string(data)), entry,
		clitest.WriteFile(t, "refused.json", `{"Target": [{"id": "t1", "n": 99}]}`))
	assert.Equal(t, cli.ExitValidation, r.Code)
	issues := r.Issues(t)
	require.Equal(t, []string{"E_CONSTRAINT_FAIL", "E_UNRESOLVED_REQUIRED"}, clitest.Codes(issues), r.Stderr)
	assert.Equal(t, "deep#Beacon", issues[1].Detail(diagnostic.DetailKeyType))
}

// The duplicate of a holder the validator refused and the one [graph.Graph.Add] raises read alike, and both
// cut a long key in the message.
func TestCheck_WordsEveryDuplicateAlike(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("t", 100)
	for _, c := range []struct{ name, key, message string }{
		{"a short key", "t", `duplicate primary key ["t"] for type "Team"`},
		{"a long key", long, `duplicate primary key ["` + long[:30] + `… (104 bytes) for type "Team"`},
	} {
		want := clitest.Issue{Severity: "error", Code: "E_DUPLICATE_PK", Message: c.message, Details: []clitest.Detail{
			{Key: diagnostic.DetailKeyType, Value: "Team"}, {Key: diagnostic.DetailKeyPK, Value: `["` + c.key + `"]`},
		}}
		refused := fmt.Sprintf(`{"id": %q}`, c.key)
		valid := fmt.Sprintf(`{"id": %q, "name": "A"}`, c.key)
		for _, d := range []struct {
			name  string
			teams []string
			want  []clitest.Issue
		}{
			{"a refused holder, then two valid", []string{refused, valid, valid}, []clitest.Issue{want, want}},
			{"a valid holder, then a refused one", []string{valid, refused}, []clitest.Issue{want}},
		} {
			t.Run(c.name+"/"+d.name, func(t *testing.T) {
				t.Parallel()
				r := clitest.Run(t, "--json", "check", "testdata/teams.yammm",
					clitest.WriteFile(t, "data.json", `{"Team": [`+strings.Join(d.teams, ",")+`]}`))
				var got []clitest.Issue
				for _, i := range r.Issues(t) {
					if i.Code == want.Code {
						i.Span, i.SourceName, i.Path, i.Related = nil, "", "", nil
						got = append(got, i)
					}
				}
				assert.Equal(t, d.want, got)
			})
		}
	}
}

// The faulted part can hold the target's instance, in any file the command reads. A refused type tag names no
// declared type, so the report stays, and so does one for an association left out or empty.
func TestCheck_ReportsNoMissingTargetAfterAParseFault(t *testing.T) {
	t.Parallel()
	schemaPath := clitest.WriteFile(t, "t.yammm", `schema "t"

type Team {
    id String primary
}

type Person {
    id String primary
    --> TEAM (one) Team
    --> CLUBS (one:many) Team
}
`)
	const (
		linked = `"Person":[{"id":"p","team":{"_target_id":"t"},"clubs":[{"_target_id":"t"}]},{"id":"q","clubs":[]}]`
		whole  = `{"Person":[{"id":"r","team":{"_target_id":"zzz"},"clubs":[{"_target_id":"s"}]}],"Team":[{"id":"s"}]}`
		cut    = `{"Team":[{"id":`
	)
	unlinked := []string{`CLUBS ["q"] empty`, `TEAM ["q"] absent`}
	for _, c := range []struct {
		name  string
		files []string
		fault string
		want  []string // the relation, source key and reason of each E_UNRESOLVED_REQUIRED
	}{
		{"a document cut short", []string{"{" + linked + `,"Team":[{"id":`}, "E_DATA_PARSE", unlinked},
		{"a string that is not valid UTF-8", []string{"{" + linked + ",\"Team\":[{\"id\":\"t\xff\"}]}"}, "E_DATA_PARSE", unlinked},
		{"a repeated member", []string{"{" + linked + `,"Team":[{"id":"t","id":"t"}]}`}, "E_DATA_PARSE", unlinked},
		{"a refused type tag", []string{"{" + linked + `,"team":[{"id":"t"}]}`}, "E_INVALID_TYPE_TAG", []string{
			`CLUBS ["p"] target_missing`, `CLUBS ["q"] empty`, `TEAM ["p"] target_missing`, `TEAM ["q"] absent`,
		}},
		{"a whole file before a cut one", []string{whole, cut}, "E_DATA_PARSE", nil},
		{"a cut file before a whole one", []string{cut, whole}, "E_DATA_PARSE", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			args := []string{"check", "--json", schemaPath}
			for _, content := range c.files {
				args = append(args, clitest.WriteFile(t, "data.json", content))
			}
			r := clitest.Run(t, args...)
			assert.Equal(t, cli.ExitValidation, r.Code)
			issues := r.Issues(t)
			assert.Contains(t, clitest.Codes(issues), c.fault, r.Stderr)
			var got []string
			for _, i := range issues {
				if i.Code == "E_UNRESOLVED_REQUIRED" {
					got = append(got, strings.Join([]string{i.Detail(diagnostic.DetailKeyRelation), i.Detail(diagnostic.DetailKeyPK), i.Detail(diagnostic.DetailKeyReason)}, " "))
				}
			}
			slices.Sort(got)
			assert.Equal(t, c.want, got, r.Stderr)
		})
	}
}

func TestAssembleGraph_ACancelledRunReportsNoDuplicateOfARefusedInstance(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "testdata/teams.yammm")
	data := clitest.WriteFile(t, "data.json", `{"Team": [{"id": "t"}, {"id": "t", "name": "A"}]}`)
	require.True(t, assemble(t.Context(), s, nil, data).result.HasCode(graph.E_DUPLICATE_PK))
	for at, run := range assembleCancelled(t, s, data) {
		assert.True(t, run.result.HasCode(diagnostic.E_CONTEXT_CANCELLED), "check %d", at+1)
		assert.False(t, run.result.HasCode(graph.E_DUPLICATE_PK), "check %d: %s", at+1, run.result)
	}
}

// person is one generated Person, read without the validator.
type person struct {
	id      any // a string, or an int no String key reads
	named   bool
	manager any // a string target, an int no key reads, or nil for an absent field
}

func (p person) MarshalJSON() ([]byte, error) {
	props := map[string]any{"id": p.id}
	if p.named {
		props["name"] = "n"
	}
	if p.manager != nil {
		props["manager"] = map[string]any{"_target_id": p.manager}
	}
	return json.Marshal(props)
}

func (p person) valid() bool {
	_, keyed := p.id.(string)
	_, targeted := p.manager.(string)
	return keyed && p.named && (p.manager == nil || targeted)
}

func randomPeople(r *rand.Rand, n int) []person {
	ids := []any{"a", "b", "c", "d", 7}
	targets := []any{"a", "b", "c", "d", "x", 7, nil}
	out := make([]person, n)
	for i := range out {
		out[i] = person{id: ids[r.IntN(len(ids))], named: r.IntN(5) < 3, manager: targets[r.IntN(len(targets))]}
	}
	return out
}

// modelVerdict returns the sorted duplicates and unresolved managers of doc merged into base: an earlier
// instance of either holds a key it states, and a target is missing when neither holds its key.
func modelVerdict(base, doc []person) []string {
	installed := map[string]bool{}
	var sources []person
	for _, p := range base {
		if k, _ := p.id.(string); p.valid() && !installed[k] {
			installed[k] = true
			sources = append(sources, p)
		}
	}
	var want []string
	held := maps.Clone(installed)
	for _, p := range doc {
		k, ok := p.id.(string)
		if !ok {
			continue
		}
		if held[k] {
			want = append(want, fmt.Sprintf("E_DUPLICATE_PK [%q] ", k))
		}
		held[k] = true
		if p.valid() && !installed[k] {
			installed[k] = true
			sources = append(sources, p)
		}
	}
	for _, p := range sources {
		switch target, stated := p.manager.(string); {
		case !stated:
			want = append(want, fmt.Sprintf("E_UNRESOLVED_REQUIRED [%q] absent", p.id))
		case !held[target]:
			want = append(want, fmt.Sprintf("E_UNRESOLVED_REQUIRED [%q] target_missing", p.id))
		}
	}
	slices.Sort(want)
	return want
}

// verdictOf returns result's duplicates and unresolved managers as [modelVerdict] writes them.
func verdictOf(result diagnostic.Result) []string {
	var got []string
	for issue := range result.Issues() {
		if issue.Code() != graph.E_DUPLICATE_PK && issue.Code() != graph.E_UNRESOLVED_REQUIRED {
			continue
		}
		details := map[string]string{}
		for _, d := range issue.Details() {
			details[d.Key] = d.Value
		}
		got = append(got, fmt.Sprintf("%s %s %s", issue.Code(), details[diagnostic.DetailKeyPK], details[diagnostic.DetailKeyReason]))
	}
	slices.Sort(got)
	return got
}

// The documents are generated, and judged alone and merged into a graph built from other data.
func TestAssembleGraph_AgreesWithAModelOfTheDocument(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "testdata/managers.yammm")
	dir := t.TempDir()
	write := func(name string, persons []person) string {
		data, err := json.Marshal(map[string][]person{"Person": persons})
		require.NoError(t, err)
		p := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(p, data, 0o600))
		return p
	}
	r := rand.New(rand.NewPCG(12, 0)) //nolint:gosec // a fixed seed makes the documents reproducible
	for i := range 600 {
		persons := randomPeople(r, 1+r.IntN(8))
		split := 0
		if i%2 == 1 {
			split = r.IntN(len(persons) + 1)
		}
		base, doc := persons[:split], persons[split:]

		var g *graph.Graph
		if split > 0 {
			built := assemble(t.Context(), s, nil, write("base.json", base))
			require.NoError(t, built.err)
			g = built.graph
		}
		got := assemble(t.Context(), s, g, write("doc.json", doc))
		require.NoError(t, got.err)
		require.Equal(t, modelVerdict(base, doc), verdictOf(got.result), "base %+v, document %+v", base, doc)
	}
}
