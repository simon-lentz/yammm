// Package yammmtest holds the test support every package's suite shares.
//
// # Golden files
//
// [Golden] and [GoldenJSON] rewrite a package's golden files when its tests run with -update:
//
//	go test ./schema/cypher/... -update
//
// Only a test binary that imports yammmtest registers the flag, so name the package: go test ./... -update
// fails with "flag provided but not defined" in a package without goldens.
//
// # Cost ratios
//
// [CostRatio] tells a run whose cost grows linearly with its size from one whose cost grows faster, and a test
// times each run with CPUTime, which other processes' load does not move. CPUTime counts every test running in
// the process, so a test that calls it is a top-level test that does not call t.Parallel. The Windows clock
// behind process times is too coarse for these runs, so CPUTime and a test that calls it are built on unix
// alone.
//
// # Conventions for test helpers
//
// A helper named assert reports and continues, and one named must or require stops the test. Every helper
// calls t.Helper. A builder returns its value and never stores the testing.T, and teardown registers with
// t.Cleanup. A table's expectation fields are named want, wantErr and wantCode.
package yammmtest
