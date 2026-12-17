package markdown

import (
	"strings"
	"testing"
)

// A merged row is a synthesized copy that appears in no type's own property slice, so a lookup by its pointer
// would write "from " with no owner.
func TestPropertyTable_MergedAnnotationProperty(t *testing.T) {
	t.Parallel()
	s := loadSources(t, map[string][]byte{
		"entry.yammm": []byte(`schema "main"

import "base.yammm" as base

abstract type Audited {
	amount String @writeOnce
}

type C extends base.A, Audited {
	name String primary
}
`),
		"base.yammm": []byte(`schema "base"

abstract type A {
	amount String
}
`),
	})

	got := sectionFor(t, s, "C")
	if !strings.Contains(got, "from base.A") {
		t.Errorf("merged amount row should name the declaring ancestor as displayed (base.A); got:\n%s", got)
	}
}
