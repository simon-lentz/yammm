// Package lsputil provides URI/path utilities and position conversion for LSP.
package lsputil

import (
	"fmt"
	"net/url"
	"path/filepath"
	"runtime"
	"strings"
)

// URIToPath converts a file URI to a host path by RFC 8089. An empty authority
// names a local file, and so does "localhost", on Windows only before a drive
// letter. Another authority names a UNC path on Windows, \\host\share\..., so
// file://localhost/C$/x is \\localhost\C$\x; every other host refuses it, as
// it refuses an authority with a port. On Windows a drive letter is read in either case and as
// its percent escape, so file:///c%3A/x and file:///C:/x both name C:\x, and
// file://%3F/... names the extended path \\?\... that [PathToURI] writes so. A
// separator percent-encoded inside a segment (%2F, and %5C on Windows) names no
// file and is refused.
func URIToPath(uri string) (string, error) {
	return uriToPath(uri, runtime.GOOS)
}

// extendedAuthority is the authority PathToURI writes for an extended path,
// \\?\..., which net/url escapes and then refuses to parse.
const extendedAuthority = "file://%3F/"

func uriToPath(uri, goos string) (string, error) {
	windows := goos == "windows"
	extended := windows && len(uri) >= len(extendedAuthority) && strings.EqualFold(uri[:len(extendedAuthority)], extendedAuthority)
	parsed := uri
	if extended {
		parsed = "file:///" + uri[len(extendedAuthority):]
	}
	u, err := url.Parse(parsed)
	if err != nil {
		return "", fmt.Errorf("parse URI %q: %w", uri, err)
	}
	if u.Scheme != "file" {
		return "", fmt.Errorf("not a file URI: %s", uri)
	}
	if u.Path == "" {
		return "", fmt.Errorf("file URI %q names no path", uri)
	}
	escaped := strings.ToUpper(u.EscapedPath())
	if strings.Contains(escaped, "%2F") || (windows && strings.Contains(escaped, "%5C")) {
		return "", fmt.Errorf("file URI %q encodes a separator inside a path segment", uri)
	}
	if extended {
		return `\\?` + strings.ReplaceAll(u.Path, "/", `\`), nil
	}
	if u.Port() != "" {
		return "", fmt.Errorf("file URI %q names the port %q: a file URI names no port", uri, u.Port())
	}
	local := u.Host == "" || strings.EqualFold(u.Host, "localhost") && (!windows || namesDrive(u.Path))
	if !local {
		if !windows {
			return "", fmt.Errorf("file URI %q names the host %q: only a local file can be opened here", uri, u.Host)
		}
		return `\\` + u.Host + strings.ReplaceAll(u.Path, "/", `\`), nil
	}
	path := u.Path
	if !windows {
		return path, nil
	}
	// /C:/path -> C:/path, and /C: -> C:/, the drive's root.
	if namesDrive(path) {
		path = path[1:]
		if len(path) == 2 {
			path += "/"
		}
	}
	return strings.ReplaceAll(path, "/", `\`), nil
}

// PathToURI converts a host path to a file URI by RFC 8089: file:///C:/x for a
// Windows drive path, file://host/share/x for a UNC path, file://%3F/x for an
// extended path \\?\x, and file:///x for a POSIX path. A relative path is made
// absolute first.
func PathToURI(path string) string {
	// filepath.Abs can only fail if os.Getwd() fails (e.g., deleted CWD). In
	// that case, producing a relative-path URI is the best we can do —
	// callers cannot handle an error from this utility.
	if !filepath.IsAbs(path) {
		if absPath, err := filepath.Abs(path); err == nil {
			path = absPath
		}
	}
	return pathToURI(path, runtime.GOOS)
}

func pathToURI(path, goos string) string {
	u := url.URL{Scheme: "file"}
	if goos != "windows" {
		u.Path = path
		return u.String()
	}
	path = strings.ReplaceAll(path, `\`, "/")
	switch {
	case strings.HasPrefix(path, "//"):
		host, rest, _ := strings.Cut(path[2:], "/")
		u.Host, u.Path = host, "/"+rest
	case len(path) >= 2 && isWindowsDriveLetter(path[0]) && path[1] == ':':
		u.Path = "/" + path
	default:
		u.Path = path
	}
	return u.String()
}

// namesDrive reports whether a URI path begins with a Windows drive, /C:.
func namesDrive(path string) bool {
	return len(path) >= 3 && path[0] == '/' && isWindowsDriveLetter(path[1]) && path[2] == ':'
}

// isWindowsDriveLetter reports whether c is a valid Windows drive letter (A-Z, a-z).
func isWindowsDriveLetter(c byte) bool {
	return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')
}

// IsMarkdownURI returns true if the URI refers to a markdown file (.md or .markdown).
// Detection uses filepath.Ext on the filesystem path (not raw URI suffix) to avoid
// false positives from query strings or fragments.
func IsMarkdownURI(uri string) bool {
	path, err := URIToPath(uri)
	if err != nil {
		return false
	}
	ext := strings.ToLower(filepath.Ext(path))
	return ext == ".md" || ext == ".markdown"
}

// IsYammmURI returns true if the URI refers to a yammm file (.yammm).
func IsYammmURI(uri string) bool {
	path, err := URIToPath(uri)
	if err != nil {
		return false
	}
	return strings.ToLower(filepath.Ext(path)) == ".yammm"
}
