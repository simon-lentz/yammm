package snapshot

import (
	"fmt"
	"strconv"

	"github.com/simon-lentz/yammm/diag"
)

// acceptVersion returns an E_SNAPSHOT_UNSUPPORTED_VERSION issue and false when v is not currentVersion, the one
// version this package reads.
func acceptVersion(v int) (diag.Issue, bool) {
	if v == currentVersion {
		return diag.Issue{}, true
	}
	iss := diag.NewIssue(diag.Error, diag.E_SNAPSHOT_UNSUPPORTED_VERSION,
		fmt.Sprintf("unsupported snapshot format version %d (supported: %d)", v, currentVersion)).
		WithDetail(diag.DetailKeyVersion, strconv.Itoa(v)).
		Build()
	return iss, false
}
