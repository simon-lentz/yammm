package main

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/internal/cli"
)

// The header-only renderer has its own copy and its own test.
func TestSnapshotInfo_FullTextStatesTheAttestation(t *testing.T) {
	t.Parallel()

	file := filepath.Join(t.TempDir(), "a.ys")
	saveFixture(t, file)

	code, out, errOut := executeCmdOutput(t, "snapshot", "info", file)
	if code != cli.ExitOK {
		t.Fatalf("exit code = %d, want %d\nstderr:\n%s", code, cli.ExitOK, errOut)
	}
	if !strings.Contains(out, "Attested:") {
		t.Errorf("the full report does not state the attestation:\n%s", out)
	}
	if !strings.Contains(out, "values=true associations=true") {
		t.Errorf("the attestation line does not carry the claim:\n%s", out)
	}
}
