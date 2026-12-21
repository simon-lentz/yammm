package mdsnippet_test

import (
	"fmt"

	"github.com/simon-lentz/yammm/internal/mdsnippet"
)

// recorder is a [mdsnippet.TB] that keeps each failure message, so a test reaches a gate's failure path.
type recorder struct{ msgs []string }

func (r *recorder) Helper() {}

func (r *recorder) Errorf(format string, args ...any) {
	r.msgs = append(r.msgs, fmt.Sprintf(format, args...))
}

func block(tag, content string) mdsnippet.Block {
	return mdsnippet.Block{Tag: tag, Content: content, File: "test.md", Line: 1}
}
