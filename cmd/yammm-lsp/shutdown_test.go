package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
	"testing"
)

func TestIsCleanShutdown(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"EOF", io.EOF, true},
		{"wrapped EOF", fmt.Errorf("read stdin: %w", io.EOF), true},
		{"closed file", os.ErrClosed, true},
		{"wrapped closed file", fmt.Errorf("read: %w", os.ErrClosed), true},
		{"EPIPE", syscall.EPIPE, true},
		{"wrapped EPIPE", fmt.Errorf("write: %w", syscall.EPIPE), true},
		{"a broken pipe in the message alone", errors.New("header line \"broken pipe\" is no field"), false},
		{"EPIPE in the message alone", errors.New("Content-Length \"EPIPE\" is not a length"), false},
		{"unexpected EOF is not a clean close", io.ErrUnexpectedEOF, false},
		{"a real failure", errors.New("decode message: invalid content length"), false},
		{"permission denied", os.ErrPermission, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := isCleanShutdown(tt.err); got != tt.want {
				t.Errorf("isCleanShutdown(%v) = %t, want %t", tt.err, got, tt.want)
			}
		})
	}
}
