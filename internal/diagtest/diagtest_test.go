package diagtest_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/internal/diagtest"
)

func TestFailures_ReportsAnErrorWithNoDiagnostics(t *testing.T) {
	t.Parallel()
	tb := &recordingTB{TB: t}
	res := diagtest.Failures(tb, errors.New("refused option"))
	if assert.Len(t, tb.errors, 1) {
		assert.Equal(t, "diagtest: the call failed with no diagnostics: refused option", tb.errors[0])
	}
	assert.Zero(t, res.Len())
}

// recordingTB records Errorf instead of failing the test.
type recordingTB struct {
	testing.TB
	errors []string
}

func (r *recordingTB) Helper() {}

func (r *recordingTB) Errorf(format string, args ...any) {
	r.errors = append(r.errors, fmt.Sprintf(format, args...))
}
