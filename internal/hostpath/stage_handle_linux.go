package hostpath

import (
	"os"
	"path/filepath"
	"strconv"

	"golang.org/x/sys/unix"
)

// searchOnly opens a directory as a location alone, which needs no permission
// on it, and every *at call takes it as its directory.
const searchOnly = unix.O_PATH

// ownName returns the path Linux names d's directory by, read from the
// process's descriptor table, which spells it from the root however the walk
// reached it.
func (d stageDir) ownName() (string, bool) {
	p, err := os.Readlink("/proc/self/fd/" + strconv.Itoa(d.fd))
	return p, err == nil && filepath.IsAbs(p)
}
