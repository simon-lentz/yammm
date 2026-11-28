package main

import (
	"os"
	"testing"
)

// TestMain runs the server when the test re-executes this binary as one.
func TestMain(m *testing.M) {
	if os.Getenv(serveEnv) != "" {
		main()
		return
	}
	os.Exit(m.Run())
}

const serveEnv = "YAMMM_LSP_TEST_SERVE"
