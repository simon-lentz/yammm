package source_test

import (
	"bytes"
	"testing"

	"github.com/simon-lentz/yammm/internal/source"
)

func BenchmarkNewText(b *testing.B) {
	for name, content := range map[string][]byte{
		"small":             []byte("type Person {\n  name: string\n  age: int\n}\n"),
		"1000 ASCII lines":  bytes.Repeat([]byte("type Person { name: string; age: int }\n"), 1000),
		"1000 lines of CJK": bytes.Repeat([]byte("type 人物 { 名前: string; 年齢: int }\n"), 1000),
	} {
		b.Run(name, func(b *testing.B) {
			for b.Loop() {
				_ = source.NewText(content)
			}
		})
	}
}

func BenchmarkText_Position(b *testing.B) {
	text := source.NewText([]byte("type Person {\n  name: string\n  age: int\n}\n"))
	for b.Loop() {
		_ = text.Position(25)
	}
}
