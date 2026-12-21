package jsondata_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/internal/jsondata"
)

// The document's one element holds a long string and then a fault, beside the same document without it.
func BenchmarkParse_FaultPlacement(b *testing.B) {
	for _, size := range []int{1 << 10, 1 << 16, 1 << 20} {
		long := strings.Repeat("x", size)
		for _, c := range []struct{ name, doc string }{
			{"clean", `{"A": [{"s": "` + long + `", "t": 1}]}`},
			{"fault", `{"A": [{"s": "` + long + `" "t": 1}]}`},
		} {
			b.Run(fmt.Sprintf("%s/%dKiB", c.name, size>>10), func(b *testing.B) {
				data := []byte(c.doc)
				b.SetBytes(int64(len(data)))
				for b.Loop() {
					jsondata.Parse(b.Context(), testSource, data)
				}
			})
		}
	}
}
