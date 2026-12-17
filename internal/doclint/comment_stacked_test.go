package doclint_test

import (
	"strings"
	"testing"
)

func TestAssertDocCommentsRender_ReportsAStackedDoc(t *testing.T) {
	t.Parallel()
	r, _ := runCommentGate(t)
	if !r.reports("naming Stacked, not Carrier") {
		t.Errorf("a doc stacked onto its neighbour was not reported: %v", r.msgs)
	}
	if !r.reports("naming unexportedStacked, not unexportedCarrier") {
		t.Errorf("an unexported stacked doc was not reported: %v", r.msgs)
	}
	// A doc may open with its own declaration's name, or with a name from another file.
	for _, m := range r.msgs {
		if strings.Contains(m, "naming Carrier, not") || strings.Contains(m, "naming Elsewhere") {
			t.Errorf("an ordinary doc was reported as stacked: %s", m)
		}
	}
}
