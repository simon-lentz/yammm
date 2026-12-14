// Package hostpath holds the module's one rule for turning a path someone typed into the path the process
// hands the kernel.
//
// A ".." the path itself holds is evaluated on the text first. [Text] applies that step to every path the
// command-line tool reads or writes, to the entry schema.Load reads, and to the path snapshot.WriteFile
// writes, and [Resolve] takes the same step for an identity. A POSIX kernel would instead take the parent of
// the directory it reached, which differs after a symbolic link; a Windows kernel evaluates the text.
//
// Everything after that step is the kernel's. A symbolic link's target is read uncleaned: on Unix each ".."
// in it takes the parent of the directory reached on disk. [Hop] and [Parent] build paths the same way.
// [filepath.Clean], [filepath.Dir] and [filepath.Join] would cancel a ".." against the component before it,
// so a file staged beside a target could land in another directory.
//
// A descriptor path names an open descriptor, not a file. [Descriptor] judges one by its name, because it
// stats as whatever its descriptor holds.
package hostpath

import (
	"os"
	"path/filepath"
	"strings"
)

// Text returns the path the process hands the kernel for p: p cleaned on its text. A path that climbs out of
// the working directory is made absolute, as [filepath.Abs] spells it, and any other relative path stays
// relative. A path that ends in a separator or a dot element returns ending in a separator, so the kernel
// still requires a directory there. The empty path is returned unchanged, so the kernel refuses it.
func Text(p string) (string, error) {
	if p == "" {
		return p, nil
	}
	c := filepath.Clean(p)
	if !filepath.IsAbs(c) && (c == ".." || strings.HasPrefix(c, ".."+string(filepath.Separator))) {
		abs, err := filepath.Abs(c)
		if err != nil {
			return "", err //nolint:wrapcheck // the caller names the path it was given
		}
		c = abs
	}
	if NamesDirectory(p) && !os.IsPathSeparator(c[len(c)-1]) {
		c += string(filepath.Separator)
	}
	return c, nil
}

// Parent returns the directory that holds p's last element, as the kernel reaches it: p without that element
// and the separators before it, and nothing cleaned. The parent of a relative single element is ".", and the
// parent of a root is the root.
func Parent(p string) string {
	vol := len(filepath.VolumeName(p))
	root := vol
	if root < len(p) && os.IsPathSeparator(p[root]) {
		root++
	}
	i := len(p)
	for i > root && os.IsPathSeparator(p[i-1]) {
		i--
	}
	for i > root && !os.IsPathSeparator(p[i-1]) {
		i--
	}
	j := i
	for j > root && os.IsPathSeparator(p[j-1]) {
		j--
	}
	switch {
	case j > root:
		return p[:j]
	case root > vol:
		return p[:root]
	default:
		// A relative element, or a drive-relative one on Windows.
		return p[:vol] + "."
	}
}

// followLink returns the path the kernel reaches through the link at link, whose target is dest, not empty.
// Nothing is cleaned, so the kernel evaluates each dot-dot element of dest.
func followLink(link, dest string) string {
	switch {
	case filepath.IsAbs(dest), filepath.VolumeName(dest) != "":
		return dest
	case os.IsPathSeparator(dest[0]):
		return filepath.VolumeName(link) + dest
	}
	dir := Parent(link)
	if os.IsPathSeparator(dir[len(dir)-1]) {
		return dir + dest
	}
	return dir + string(filepath.Separator) + dest
}
