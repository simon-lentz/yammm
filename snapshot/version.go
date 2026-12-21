package snapshot

import (
	"fmt"
	"strconv"

	"github.com/simon-lentz/yammm/diagnostic"
)

// acceptVersion returns an E_SNAPSHOT_UNSUPPORTED_VERSION issue and false when v is not currentVersion, the one
// version this package reads.
func acceptVersion(v int) (diagnostic.Issue, bool) {
	if v == currentVersion {
		return diagnostic.Issue{}, true
	}
	iss := diagnostic.NewIssue(diagnostic.Error, E_SNAPSHOT_UNSUPPORTED_VERSION,
		fmt.Sprintf("unsupported snapshot format version %d (supported: %d)", v, currentVersion)).
		WithDetail(diagnostic.DetailKeyVersion, strconv.Itoa(v)).
		Build()
	return iss, false
}
