package hostpath

import (
	"os"
	"path/filepath"
	"strconv"

	"golang.org/x/sys/unix"
)

// searchOnly opens a directory as a location alone, which needs no permission on it.
const searchOnly = unix.O_PATH

// ownName returns the path Linux names d's directory by, spelled from the root however the walk reached it.
func (d stageDir) ownName() (string, bool) {
	p, err := os.Readlink("/proc/self/fd/" + strconv.Itoa(d.fd))
	return p, err == nil && filepath.IsAbs(p)
}
