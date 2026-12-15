// The Windows clock behind process times ticks too coarsely for these runs.

//go:build unix

package markdown

import (
	"strings"
	"testing"
	"time"

	"github.com/simon-lentz/yammm/internal/costratio"
	"github.com/simon-lentz/yammm/internal/raceskip"
)

// maxLinearRatio separates eight times the lines at linear cost, 5 to 11, from a mapping quadratic in a cell's
// lines, 30 to 52.
const maxLinearRatio = 32

// Marshal maps each read of the whole document to the doc comments in one pass, so a long comment costs time
// linear in its lines. goldmark's link parser alone is superlinear in a block's reference links.
func TestMarshal_ALongDocCommentCostsLinearTime(t *testing.T) {
	raceskip.Skip(t)
	for _, tt := range []struct {
		name, position, line string
		definition           bool
	}{
		{"a cell", "property", "a `b` c <br>\n", false},
		{"a cell beside a definition", "property", "a `b` [x] c\n", true},
		{"a block", "type", "Some <b>bold</b> text and `<i>` code.\n", false},
	} {
		ratio := costratio.Ratio(t, 8000, func(n int) time.Duration {
			docs := map[string]string{tt.position: strings.Repeat(tt.line, n)}
			if tt.definition {
				docs["schema"] = "[x]: /u"
			}
			s := loadSources(t, schemaWithDocs(docs))
			start := costratio.CPUTime(t)
			if _, err := Marshal(s); err != nil {
				t.Fatal(err)
			}
			return costratio.CPUTime(t) - start
		})
		if ratio >= maxLinearRatio {
			t.Errorf("%s: eight times the lines cost %.0f times the time, want under %d", tt.name, ratio, maxLinearRatio)
		}
	}
}
