package hostpath

import "golang.org/x/sys/unix"

// searchOnly opens a directory for search alone, which needs no read permission.
const searchOnly = unix.O_SEARCH

// ownName names d's directory when it is /dev/fd or /dev, the two directories
// that hold darwin's descriptor paths, judged by the file d holds.
func (d stageDir) ownName() (string, bool) {
	var held unix.Stat_t
	if unix.Fstat(d.fd, &held) != nil {
		return "", false
	}
	for _, dir := range []string{"/dev/fd", "/dev"} {
		var st unix.Stat_t
		if unix.Stat(dir, &st) == nil && st.Dev == held.Dev && st.Ino == held.Ino {
			return dir, true
		}
	}
	return "", false
}
