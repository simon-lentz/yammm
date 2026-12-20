package snapshot_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/cli"
	"github.com/simon-lentz/yammm/internal/cli/clitest"
)

func TestVerify_JudgesItsOperandsInOrder(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		schema, snapshot, want string
	}{
		{"", "", "schema file"},
		{"a.yammm", "", "snapshot file"},
		{"a.yammm", "a.ys", "module root"},
	} {
		r := clitest.Run(t, "snapshot", "verify", c.schema, c.snapshot, "--module-root", "")
		assert.Equal(t, cli.ExitUsage, r.Code)
		assert.Contains(t, r.Stderr, "resolve "+c.want+` ""`)
	}
}

// The structural checks still run when the integrity check is skipped.
func TestVerify_SkipsTheIntegrityCheckAlone(t *testing.T) {
	t.Parallel()
	valid := readFile(t, validSnapshot)
	for name, doc := range map[string]string{
		"an edited body": replaceIn(t, valid, `"name":"Alice"`, `"name":"AlicX"`),
		"no hash":        integrityMember.ReplaceAllLiteralString(valid, `"integrity_hash":""`),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			path := clitest.WriteFile(t, "a.ys", doc)
			assertRefusesFile(t, "E_SNAPSHOT_INTEGRITY_MISMATCH", "/", "a.ys", "snapshot", "verify", validSchema, path)
			r := clitest.Run(t, "snapshot", "verify", "--skip-integrity-check", validSchema, path)
			assert.Equal(t, clitest.Result{Code: cli.ExitOK}, r)
		})
	}
}

func TestVerify_NamesTheFileItRefuses(t *testing.T) {
	t.Parallel()
	for _, doc := range []string{"{}", `{"yammm_snapshot": "not an object"}`} {
		bad := clitest.WriteFile(t, "bad.ys", doc)
		assertRefusesFile(t, "E_SNAPSHOT_MALFORMED", "/", "bad.ys", "snapshot", "verify", validSchema, bad)
		assertRefusesFile(t, "E_SNAPSHOT_MALFORMED", "/", "bad.ys", "snapshot", "verify", "--skip-integrity-check", validSchema, bad)
	}
}

// Every finding prints, past the count a limited collector keeps.
func TestVerify_RevalidatePrintsEachFindingAsAWarning(t *testing.T) {
	t.Parallel()
	const n = 150
	schemaPath := clitest.WriteFile(t, "rv.yammm", `schema "rv"

type P {
    id String primary
    age Integer required
    ! "adult" age >= 18
}
`)
	rows := make([]string, n)
	for i := range rows {
		rows[i] = fmt.Sprintf(`{"id": "p%03d", "age": 30}`, i)
	}
	saved := clitest.Save(t, schemaPath, clitest.WriteFile(t, "rv.json", `{"P": [`+strings.Join(rows, ",")+"]}"))
	edited := replaceIn(t, readFile(t, saved), `"age":30`, `"age":5`)
	for _, args := range [][]string{
		{"--revalidate", schemaPath, clitest.WriteFile(t, "sealed.ys", seal(t, edited))},
		{"--revalidate", "--skip-integrity-check", schemaPath, clitest.WriteFile(t, "edited.ys", edited)},
	} {
		r := clitest.Run(t, append([]string{"snapshot", "verify"}, args...)...)
		assert.Equal(t, cli.ExitOK, r.Code)
		assert.Empty(t, r.Stdout)
		assert.Equal(t, n, strings.Count(r.Stderr, "warning[E_INVARIANT_FAIL]"), r.Stderr)
		assert.NotContains(t, r.Stderr, "dropped")
		for i := range n {
			assert.Contains(t, r.Stderr, fmt.Sprintf(`revalidation of rv#P[["p%03d"]]: adult`, i))
		}
	}
}

// The library decodes the instances section first, so its peak memory scales with the document.
func TestVerify_TheHelpPromisesNoMemoryBound(t *testing.T) {
	t.Parallel()
	r := clitest.Run(t, "snapshot", "verify", "--help")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Contains(t, r.Stdout, "without materialising the snapshot")
	assert.NotContains(t, r.Stdout, "without loading the full snapshot into memory")
}
