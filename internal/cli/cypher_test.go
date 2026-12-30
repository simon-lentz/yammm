package cli_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/internal/cli"
	"github.com/simon-lentz/yammm/internal/cli/clitest"
)

// cypherCommands are the commands that take the label and edition flags. Nothing listens on port 1, so a
// diff that connects exits 3.
var cypherCommands = map[string][]string{
	"gen --to cypher": {"gen", "--to", "cypher"},
	"neo4j diff":      {"neo4j", "diff", "--uri", "neo4j://127.0.0.1:1"},
}

// The schema does not exist, so a value judged after the read would exit 3.
func TestCypherConfig_RefusesAValueNotSpelledExactly(t *testing.T) {
	t.Parallel()
	for command, args := range cypherCommands {
		for _, value := range []string{"bogus", "Community", "COMMUNITY", "Enterprise"} {
			t.Run(command+", --edition "+value, func(t *testing.T) {
				t.Parallel()
				r := clitest.Run(t, slices.Concat(args, []string{"--edition", value, "testdata/missing.yammm"})...)
				assert.Equal(t, cli.ExitUsage, r.Code)
				assert.Equal(t, "error: invalid --edition \""+value+"\": must be enterprise or community\n", r.Stderr)
				assert.Empty(t, r.Stdout)
			})
		}
	}
}

func TestCypherConfig_AnEmptySeparatorIsTheDefault(t *testing.T) {
	t.Parallel()
	r := clitest.Run(t, "gen", "--to", "cypher", "--separator", "", "testdata/valid.yammm")
	assert.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Contains(t, r.Stdout, "FOR (n:`test__Person`)")
}

// The graph type of a new database comes before the constraints, and those before the indexes.
func TestGenerateCypher_OrdersTheStatements(t *testing.T) {
	t.Parallel()
	path := clitest.WriteFile(t, "a.yammm", "schema \"a\"\n\ntype T {\n\tid String primary\n\ts String @index\n\t--> R (_) T\n}\n")
	r := clitest.Run(t, "gen", "--to", "cypher", path)
	assert.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	var kinds []string
	for line := range strings.Lines(r.Stdout) {
		kind, _, _ := strings.Cut(line, "`")
		kinds = append(kinds, kind)
	}
	assert.Equal(t, []string{
		"CYPHER 25 ALTER CURRENT GRAPH TYPE ADD { (:", "CYPHER 25 ALTER CURRENT GRAPH TYPE ADD { (:",
		"CREATE CONSTRAINT ", "CREATE INDEX ",
	}, kinds)
}

// Every generator judges the labels, and the setting is reported once.
func TestGenerateCypher_JudgesTheLabelFlagsOnce(t *testing.T) {
	t.Parallel()
	for command, args := range cypherCommands {
		for _, tt := range []struct{ flag, value, stderr string }{
			{"--separator", "::", `label prefix "" and separator "::" compose no node label: the separator is not ASCII letters, digits and underscores`},
			{"--prefix", "1bad ", `label prefix "1bad " and separator "__" compose no node label: the prefix is not an ASCII letter or underscore followed by ASCII letters, digits and underscores`},
		} {
			t.Run(command+", "+tt.flag, func(t *testing.T) {
				t.Parallel()
				r := clitest.Run(t, slices.Concat(args, []string{tt.flag, tt.value, "testdata/valid.yammm"})...)
				assert.Equal(t, cli.ExitValidation, r.Code)
				assert.Equal(t, "error[E_NEO4J_INVALID_IDENTIFIER]: "+tt.stderr+"\n", r.Stderr)
				assert.Empty(t, r.Stdout)
			})
		}
	}
}

// Neo4j has no nested collection type. A type with no label carries its properties to no node, so it is not
// judged.
func TestGenerateCypher_RefusesANestedCollectionOnEachEdition(t *testing.T) {
	t.Parallel()
	nested := clitest.WriteFile(t, "nested.yammm", `schema "g"

type P {
	id String primary
	m List<List<Integer>>
	v List<Vector[2]>
}

type Q {
	id String primary
}
`)
	unlabelled := clitest.WriteFile(t, "unlabelled.yammm", `schema "ga"

abstract type Q {
	id String primary
	m List<List<Integer>>
}

type R {
	id String primary
}
`)
	for _, flags := range [][]string{
		nil,
		{"--edition", "community"},
	} {
		for command, args := range cypherCommands {
			t.Run(strings.Join(append([]string{command}, flags...), " "), func(t *testing.T) {
				t.Parallel()
				r := clitest.Run(t, slices.Concat(args, flags, []string{nested})...)
				assert.Equal(t, cli.ExitValidation, r.Code)
				assert.Empty(t, r.Stdout)
				assert.Equal(t, 2, strings.Count(r.Stderr, "E_NEO4J_UNSUPPORTED_TYPE"), r.Stderr)
				assert.Contains(t, r.Stderr, `property "m"`)
				assert.Contains(t, r.Stderr, `property "v"`)
			})
		}
		t.Run(strings.Join(append([]string{"no label"}, flags...), " "), func(t *testing.T) {
			t.Parallel()
			r := clitest.Run(t, slices.Concat(cypherCommands["gen --to cypher"], flags, []string{unlabelled})...)
			assert.Equal(t, cli.ExitOK, r.Code)
			assert.Contains(t, r.Stdout, "ga__R")
			assert.NotContains(t, r.Stderr, "E_NEO4J_UNSUPPORTED_TYPE")
		})
	}
}

// A warning is kept beside the error of the same schema.
func TestGenerateCypher_ReportsAWarningBesideAnError(t *testing.T) {
	t.Parallel()
	for command, args := range cypherCommands {
		t.Run(command, func(t *testing.T) {
			t.Parallel()
			r := clitest.Run(t, slices.Concat(args, []string{"--edition", "community", "testdata/nested_collection.yammm"})...)
			assert.Equal(t, cli.ExitValidation, r.Code)
			assert.Empty(t, r.Stdout)
			assert.Equal(t, 1, strings.Count(r.Stderr, "E_NEO4J_UNSUPPORTED_TYPE"), r.Stderr)
			assert.Equal(t, 1, strings.Count(r.Stderr, "W_NEO4J_EDITION_CONSTRAINT_OMITTED"), r.Stderr)
		})
	}
}
