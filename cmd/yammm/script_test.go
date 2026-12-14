package main

import (
	"os"
	"testing"

	"github.com/rogpeppe/go-internal/testscript"

	"github.com/simon-lentz/yammm/internal/yammmtest"
)

// TestMain registers run as the `yammm` command for testscript, so a script re-executes this test binary and
// captures what the shipped binary writes.
func TestMain(m *testing.M) {
	testscript.Main(m, map[string]func(){
		"yammm": func() { os.Exit(run()) },
	})
}

// testscript can assert only pass or fail, so the in-process tests own the exact exit codes.
func TestScripts(t *testing.T) {
	t.Parallel()
	testscript.Run(t, testscript.Params{
		Dir:           "testdata/script",
		UpdateScripts: yammmtest.Update(),
	})
}
