package main

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/internal/cli"
)

func TestNeo4jDiff_EnvVarSatisfiesURI(t *testing.T) {
	// Loopback port 1 refuses a connection at once. A localhost:7687 can have a running Neo4j.
	t.Setenv("YAMMM_NEO4J_URI", "neo4j://127.0.0.1:1")

	code := executeCmd(t, "neo4j", "diff", "testdata/valid.yammm")
	// A URI the command never read would be exit 2.
	assert.Equal(t, cli.ExitRuntime, code)
}

// The command gets past flag parsing to the refused port, so the exit is not the usage code.
func TestNeo4jDiff_AcceptsConfigFlags(t *testing.T) {
	t.Parallel()
	code := executeCmd(t, "neo4j", "diff", "--uri", "neo4j://127.0.0.1:1",
		"--edition", "community", "--separator", "__", "testdata/valid.yammm")
	assert.NotEqual(t, 2, code)
}
