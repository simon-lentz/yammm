package docstate

import (
	"testing"

	"github.com/google/go-cmp/cmp"
)

// An analysis reads the text of the first opened of the documents that name
// one source, so the order is the open order, whatever order the map yields.
func TestInOpenOrder_ListsTheFirstOpenedFirst(t *testing.T) {
	t.Parallel()
	d := &Overlay{}
	uris := []string{"file:///z.yammm", "file:///a.yammm", "file:///m.yammm", "file:///b.yammm"}
	for i, uri := range uris {
		d.OpenDocument(uri, 1, string(rune('0'+i)))
	}
	want := []Opened{{"file:///z.yammm", "0"}, {"file:///a.yammm", "1"}, {"file:///m.yammm", "2"}, {"file:///b.yammm", "3"}}
	for range 20 {
		if diff := cmp.Diff(want, d.InOpenOrder()); diff != "" {
			t.Fatalf("InOpenOrder() mismatch (-want +got):\n%s", diff)
		}
	}
}
