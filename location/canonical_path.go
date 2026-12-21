package location

import (
	"path/filepath"
	"strings"

	"golang.org/x/text/unicode/norm"
)

// canonicalPath is a file-backed source identity: an absolute path in NFC, written with forward slashes.
type canonicalPath struct {
	path string
}

func (c canonicalPath) String() string {
	return c.path
}

func (c canonicalPath) IsZero() bool {
	return c.path == ""
}

// identityOf writes a resolved host path as an identity. A network share's root takes a trailing separator,
// because filepath.Clean keeps `\\server\share\` and `\\server\share` as two spellings of one directory.
func identityOf(host string) canonicalPath {
	if vol := filepath.VolumeName(host); len(vol) > 2 && host == vol {
		host += string(filepath.Separator)
	}
	return canonicalPath{path: filepath.ToSlash(norm.NFC.String(host))}
}

// looksLikeAbsolute reports whether s starts as an absolute path does on some host. The answer is the same on
// every host, so a synthetic identifier cannot collide with a file-backed one.
func looksLikeAbsolute(s string) bool {
	if strings.HasPrefix(s, "/") || strings.HasPrefix(s, `\\`) {
		return true
	}
	return len(s) >= 3 && isLetter(s[0]) && s[1] == ':' && (s[2] == '/' || s[2] == '\\')
}

func isLetter(c byte) bool {
	return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')
}
