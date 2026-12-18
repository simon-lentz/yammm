package yammmtest

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// probeTB records a helper's failure without stopping the test.
type probeTB struct {
	testing.TB
	errored bool
	fataled bool
	msg     string
}

func (p *probeTB) Helper() {}

func (p *probeTB) Errorf(format string, args ...any) {
	p.errored = true
	p.msg = fmt.Sprintf(format, args...)
}

func (p *probeTB) Fatalf(format string, args ...any) {
	p.fataled = true
	p.msg = fmt.Sprintf(format, args...)
}

func withUpdate(t *testing.T, v bool) {
	t.Helper()
	old := *update
	*update = v
	t.Cleanup(func() { *update = old })
}

func TestGolden_UpdateCreatesAndCompareMatches(t *testing.T) {
	t.Chdir(t.TempDir())

	withUpdate(t, true)
	Golden(t, "sample", []byte("hello\nworld\n"))

	got, err := os.ReadFile(filepath.Join("testdata", "sample.golden"))
	require.NoError(t, err)
	require.Equal(t, "hello\nworld\n", string(got))

	withUpdate(t, false)
	Golden(t, "sample", []byte("hello\nworld\n")) // must pass against the committed bytes
}

func TestGolden_MismatchReportsDiff(t *testing.T) {
	t.Chdir(t.TempDir())

	withUpdate(t, true)
	Golden(t, "sample", []byte("hello\n"))
	withUpdate(t, false)

	probe := &probeTB{TB: t}
	Golden(probe, "sample", []byte("other\n"))
	require.True(t, probe.errored, "mismatch should t.Errorf (errored=%v fataled=%v)", probe.errored, probe.fataled)
	require.False(t, probe.fataled, "mismatch should t.Errorf (errored=%v fataled=%v)", probe.errored, probe.fataled)
	assert.Contains(t, probe.msg, "-want +got")
}

func TestGolden_MissingFileIsFatalWithHint(t *testing.T) {
	t.Chdir(t.TempDir())

	// Under a real `go test -update` run the update path would create the missing golden and not fail.
	withUpdate(t, false)

	probe := &probeTB{TB: t}
	Golden(probe, "absent", []byte("x"))
	require.True(t, probe.fataled, "missing golden should t.Fatalf")
	assert.Contains(t, probe.msg, "-update")
}

func TestGoldenJSON_RoundTrip(t *testing.T) {
	t.Chdir(t.TempDir())

	type shape struct {
		Name  string `json:"name"`
		Count int    `json:"count"`
	}
	v := shape{Name: "a", Count: 2}

	withUpdate(t, true)
	GoldenJSON(t, "shape", v)

	got, err := os.ReadFile(filepath.Join("testdata", "shape.golden"))
	require.NoError(t, err)
	want := "{\n  \"name\": \"a\",\n  \"count\": 2\n}\n"
	require.Equal(t, want, string(got))

	withUpdate(t, false)
	GoldenJSON(t, "shape", v)
}

func TestDiff_PassAndFail(t *testing.T) {
	Diff(t, []int{1, 2}, []int{1, 2})

	probe := &probeTB{TB: t}
	Diff(probe, []int{1, 2}, []int{1, 3})
	require.True(t, probe.errored, "unequal values should t.Errorf")
	assert.Contains(t, probe.msg, "-want +got")
}

func TestUpdate_ReflectsFlag(t *testing.T) {
	withUpdate(t, true)
	assert.True(t, Update(), "Update() should be true under -update")
	withUpdate(t, false)
	assert.False(t, Update(), "Update() should be false without -update")
}
