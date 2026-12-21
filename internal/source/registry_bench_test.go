package source_test

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/source"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
)

func BenchmarkRegistry_Register(b *testing.B) {
	id := yammmtest.Must(location.NewSourceID("test://bench.yammm"))
	for name, content := range map[string][]byte{
		"small":             []byte("type Person {\n  name: string\n  age: int\n}\n"),
		"1000 ASCII lines":  bytes.Repeat([]byte("type Person { name: string; age: int }\n"), 1000),
		"1000 lines of CJK": bytes.Repeat([]byte("type 人物 { 名前: string; 年齢: int }\n"), 1000),
	} {
		b.Run(name, func(b *testing.B) {
			for b.Loop() {
				require.NoError(b, source.NewRegistry().Register(id, content))
			}
		})
	}
}

func BenchmarkRegistry_PositionAt(b *testing.B) {
	reg := source.NewRegistry()
	id := yammmtest.Must(location.NewSourceID("test://bench.yammm"))
	require.NoError(b, reg.Register(id, []byte("type Person {\n  name: string\n  age: int\n}\n")))
	for b.Loop() {
		_ = reg.PositionAt(id, 25)
	}
}
