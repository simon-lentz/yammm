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
// # Conventions for test helpers
//
// A helper named assert reports and continues, and one named must or require stops the test. Every helper
// calls t.Helper. A builder returns its value and never stores the testing.T, and teardown registers with
// t.Cleanup. A table's expectation fields are named want, wantErr and wantCode.
//
// New test code does not import github.com/stretchr/testify. depguard enforces it, and .golangci.yml lists
// the files that still do.
package yammmtest
