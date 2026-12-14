package snapshot

import (
	"fmt"
	"strconv"

	"github.com/simon-lentz/yammm/diag"
)

// acceptVersion returns an E_SNAPSHOT_UNSUPPORTED_VERSION issue and false when v is outside [minV, maxV]. The
// bounds are parameters so a test can stand in for an older reader.
func acceptVersion(v, minV, maxV int) (diag.Issue, bool) {
	if v >= minV && v <= maxV {
		return diag.Issue{}, true
	}
	var supported string
	if minV == maxV {
		supported = strconv.Itoa(minV)
	} else {
		supported = fmt.Sprintf("[%d, %d]", minV, maxV)
	}
	iss := diag.NewIssue(diag.Error, diag.E_SNAPSHOT_UNSUPPORTED_VERSION,
		fmt.Sprintf("unsupported snapshot format version %d (supported: %s)", v, supported)).
		WithDetail(diag.DetailKeyVersion, strconv.Itoa(v)).
		Build()
	return iss, false
}
