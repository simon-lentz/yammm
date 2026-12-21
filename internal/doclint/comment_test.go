package doclint_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/internal/doclint"
	"github.com/simon-lentz/yammm/internal/yammmtest"
)

func TestAssertDocCommentsRender_ReportsEveryDocGoDocDoesNotShow(t *testing.T) {
	t.Parallel()
	root := materialize(t, "commentfixture")
	r := &recorder{}
	checked := doclint.AssertDocCommentsRender(r, root)
	yammmtest.Diff(t, []string{
		"detached/detached.go:4:1: a blank line separates this comment block from Orphan, so go/doc shows no documentation for it",
		"detached/detached.go:10:2: a blank line separates this comment block from OrphanConst, so go/doc shows no documentation for it",
		"detached/detached.go:22:2: a blank line separates this comment block from Holder.OrphanField, so go/doc shows no documentation for it",
		"detached/detached.go:37:1: this doc comment opens by naming Stacked, not Carrier, so it documents the wrong declaration",
		"detached/detached.go:45:1: this doc comment opens by naming unexportedStacked, not unexportedCarrier, so it documents the wrong declaration",
		"emphasis/emphasis.go:4:1: doc comment uses * or _ emphasis, which go/doc/comment renders literally",
		"emphasis/emphasis.go:7:1: doc comment uses a ``` fence, which go/doc/comment renders literally",
		"emphasis/emphasis.go:14:1: doc comment uses * or _ emphasis, which go/doc/comment renders literally",
		"emphasis/emphasis.go:25:1: doc comment uses a ``` fence, which go/doc/comment renders literally",
	}, relativeReports(root, r.msgs))
	assert.Equal(t, 22, checked)
}
