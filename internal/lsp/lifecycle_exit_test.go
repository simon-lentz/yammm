package lsp_test

import (
	"errors"
	"testing"
	"time"

	lsp "github.com/simon-lentz/yammm/internal/lsp"
)

// exit before shutdown ends the session with the protocol's exit code 1, which
// RunStdio reports as ErrExitWithoutShutdown.
func TestServer_ExitBeforeShutdownEndsRunStdioWithItsError(t *testing.T) {
	input, next, done := startSession(t)
	writeMessage(t, input, initializeBody)
	next("1")
	writeMessage(t, input, `{"jsonrpc":"2.0","method":"exit"}`)
	select {
	case err := <-done:
		if !errors.Is(err, lsp.ErrExitWithoutShutdown) {
			t.Errorf("RunStdio after exit alone = %v, want %v", err, lsp.ErrExitWithoutShutdown)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("RunStdio did not return after exit")
	}
}
