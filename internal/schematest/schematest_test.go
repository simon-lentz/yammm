package schematest_test

import (
	"fmt"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/schematest"
	"github.com/simon-lentz/yammm/schema"
)

func TestConstraint_ReturnsTheConstraintTheTextStates(t *testing.T) {
	t.Parallel()

	for _, text := range []string{
		"String", "String[1, 10]", "Integer[_, 5]", "Float[0.5, _]", "Boolean",
		"Timestamp", "Date", "UUID", `Enum["a", "b"]`, `Pattern["^a$"]`,
		"Vector[3]", "List<String>[1, _]", "List<List<Date>>",
	} {
		assert.Equal(t, text, schematest.Constraint(t, text).String())
	}
}

func TestConstraint_ResolvesADeclaredDataType(t *testing.T) {
	t.Parallel()

	c := schematest.Constraint(t, "Name", "type Name = String[1, _]")
	require.IsType(t, schema.AliasConstraint{}, c)
	assert.Equal(t, "String[1, _]", schema.ResolveAlias(c).String())
}

func TestConstraint_FailsTheTestOnATextTheLoadRefuses(t *testing.T) {
	t.Parallel()
	got := fatalOf(t, func(tb *recordingTB) { schematest.Constraint(tb, "Integer[5, 1]") })
	assert.Contains(t, got.message, `schematest.Constraint("Integer[5, 1]")`)
}

func TestTypeID_NamesTheTypeOfTheSourceItWasGiven(t *testing.T) {
	t.Parallel()
	first := schematest.TypeID(t, "a.yammm", "T")
	require.False(t, first.IsZero())
	assert.Equal(t, first, schematest.TypeID(t, "a.yammm", "T"))
	assert.NotEqual(t, first, schematest.TypeID(t, "b.yammm", "T"))
}

func TestTypeID_FailsTheTestOnANameTheLoadRefuses(t *testing.T) {
	t.Parallel()
	got := fatalOf(t, func(tb *recordingTB) { schematest.TypeID(tb, "a.yammm", "lower") })
	assert.Contains(t, got.message, "schematest.TypeID: load lower")
}

// The name closes the fixture's type and opens another, so the load accepts it and declares no type of that
// name.
func TestTypeID_FailsTheTestOnANameTheSchemaDoesNotDeclare(t *testing.T) {
	t.Parallel()
	const name = "T {\n\tid String primary\n}\n\ntype U"
	got := fatalOf(t, func(tb *recordingTB) { schematest.TypeID(tb, "a.yammm", name) })
	assert.Contains(t, got.message, "the schema declares no type")
}

// fatalOf runs run on its own goroutine, since a Fatalf ends the goroutine.
func fatalOf(t *testing.T, run func(*recordingTB)) *recordingTB {
	t.Helper()
	tb := &recordingTB{TB: t}
	done := make(chan struct{})
	go func() {
		defer close(done)
		run(tb)
	}()
	<-done
	return tb
}

type recordingTB struct {
	testing.TB

	fatal   bool
	message string
}

func (r *recordingTB) Helper() {}

func (r *recordingTB) Fatalf(format string, args ...any) {
	r.fatal = true
	r.message = fmt.Sprintf(format, args...)
	runtime.Goexit()
}
