package lsp

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/internal/cli"
)

func TestOpenLog(t *testing.T) {
	t.Parallel()
	levels := []slog.Level{levelTrace, slog.LevelDebug, slog.LevelInfo, slog.LevelWarn, slog.LevelError}
	for i, level := range []string{"trace", "debug", "info", "warn", "error"} {
		var stderr bytes.Buffer
		logger, closeLog, err := openLog(&stderr, level, "")
		if err != nil {
			t.Fatalf("level %q: %v", level, err)
		}
		for _, l := range levels {
			logger.Log(t.Context(), l, "a line")
		}
		closeLog()
		if got, want := strings.Count(stderr.String(), "\n"), len(levels)-i; got != want {
			t.Errorf("level %q logged %d levels, want %d:\n%s", level, got, want, stderr.String())
		}
	}
	if _, _, err := openLog(io.Discard, "verbose", ""); cli.ExitForError(err) != cli.ExitUsage {
		t.Errorf("an unknown level = %v, want a usage error", err)
	}
}

func TestOpenLog_AppendsToTheFile(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "server.log")
	if err := os.WriteFile(path, []byte("existing\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	logger, closeLog, err := openLog(&stderr, "info", path)
	if err != nil {
		t.Fatal(err)
	}
	logger.Info("appended")
	closeLog()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(data); !strings.HasPrefix(got, "existing\n") || !strings.Contains(got, "appended") {
		t.Errorf("the file holds %q, want its text kept and the log after it", got)
	}
	if stderr.Len() != 0 {
		t.Errorf("stderr holds %q beside a log file", stderr.String())
	}
}

// The server reads os.Stdin to its end and closes os.Stdout, so the test swaps both and must not run in parallel.
func TestNew_ServesUnderTheGivenVersion(t *testing.T) {
	null, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	stdin, stdout := os.Stdin, os.Stdout
	os.Stdin, os.Stdout = null, null
	defer func() { os.Stdin, os.Stdout = stdin, stdout }()

	var stderr bytes.Buffer
	cmd := New("v9.8.7")
	cmd.SetErr(&stderr)
	cmd.SetArgs(nil)
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stderr.String(), `"version":"v9.8.7"`) {
		t.Errorf("the log does not state the version:\n%s", stderr.String())
	}
}

func TestIsDisconnect(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name string
		err  error
		want bool
	}{
		{"EOF", io.EOF, true},
		{"wrapped EOF", fmt.Errorf("read stdin: %w", io.EOF), true},
		{"closed file", os.ErrClosed, true},
		{"wrapped closed file", fmt.Errorf("read: %w", os.ErrClosed), true},
		{"EOF in the message alone", errors.New("Content-Length \"EOF\" is not a length"), false},
		{"unexpected EOF", io.ErrUnexpectedEOF, false},
		{"another failure", errors.New("decode message: invalid content length"), false},
		{"permission denied", os.ErrPermission, false},
	} {
		if got := isDisconnect(tt.err); got != tt.want {
			t.Errorf("%s: isDisconnect(%v) = %t, want %t", tt.name, tt.err, got, tt.want)
		}
	}
}
