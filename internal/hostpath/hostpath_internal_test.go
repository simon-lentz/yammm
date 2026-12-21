package hostpath

import (
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
)

// A host need not hold a link in its root or on another volume, so these rows run without one.
func TestFollowLink_JoinsATargetToTheRootOrVolume(t *testing.T) {
	t.Parallel()
	sep := string(filepath.Separator)
	assert.Equal(t, sep+"t", followLink(sep+"l", "t"))
	if runtime.GOOS == "windows" {
		assert.Equal(t, `D:\t`, followLink(`D:\d\l`, `\t`))
	}
}
