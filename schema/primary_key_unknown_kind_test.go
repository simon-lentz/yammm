package schema_test

import (
	"testing"

	"github.com/simon-lentz/yammm/diag"
)

// An invariant that reads an association's target key must read the composite key the target declares, and
// draw no issue of its own.
func TestPrimaryKey_AKeyOfUnknownKindStaysInItsTypesKey(t *testing.T) {
	t.Parallel()
	for _, key := range []struct {
		decl string
		want map[diag.Code]int
	}{
		{"Vector[0]", map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_INVALID_PRIMARY_KEY_TYPE: 1}},
		{"Nope", map[diag.Code]int{diag.E_UNKNOWN_TYPE: 1}},
	} {
		res := loadStringErr(t, `schema "s"
type T {
	id `+key.decl+` primary
	k String primary
}
type U {
	id String primary
	--> REL (one) T
	! "x" REL[0] - 1 > 0
}
`)
		wantCounts(t, res, key.want)
	}
}
