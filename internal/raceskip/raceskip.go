// Package raceskip lets a test skip under the race detector without leaving the suite: scripts/test.sh runs
// again, without -race, each package whose tests import this one. Use it for a test whose measurement the
// detector distorts, or whose cost it multiplies while the module runs on one goroutine, never to hide a race.
package raceskip

import "testing"

// Skip skips tb when the test binary was built with the race detector. Call it from the test's own package.
func Skip(tb testing.TB) {
	tb.Helper()
	if enabled {
		tb.Skip("skipped under the race detector; the suite runs this test again without -race")
	}
}
