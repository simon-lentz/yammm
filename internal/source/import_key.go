package source

import (
	"errors"
	"fmt"
	"path"
	"strings"

	"github.com/simon-lentz/yammm/location"
	"golang.org/x/text/unicode/norm"
)

// errImportBackslash refuses an import path holding a backslash, which Windows
// reads as a separator and every other host as part of a file name, so the path
// would name a different file on each.
var errImportBackslash = errors.New("an import path separates its segments with / and holds no backslash")

// errImportNoFile refuses an import path that names a directory or nothing.
var errImportNoFile = errors.New("an import path ends in a file name, and this one ends in none")

// NamesNoFile reports whether importPath ends in no file name: it is empty,
// ends in a separator, or its last segment is a dot segment. Such a path is
// refused, and no alias is derived from it.
func NamesNoFile(importPath string) bool {
	if strings.HasSuffix(importPath, "/") {
		return true
	}
	switch path.Base(importPath) {
	case ".", "..":
		return true
	}
	return false
}

// CheckImportPath refuses a path no host reads alike and a path whose last
// segment is absent or a dot segment, which the extension rule would turn into
// a dotfile. A path that ends in a separator ends in no file name, so it is
// refused on its text, as the go command refuses "fmt/" with "trailing slash".
func CheckImportPath(importPath string) error {
	if strings.ContainsRune(importPath, '\\') {
		return errImportBackslash
	}
	if NamesNoFile(importPath) {
		return errImportNoFile
	}
	return nil
}

// SyntheticImportKey returns the key a load under schema.WithSyntheticRoot looks
// an import up by: importPath resolved as text against importerKey, from the
// importer's directory for "./" and "../" and from the root otherwise, with
// ".yammm" added when absent. A generator that keys its embedded sources by it
// writes the keys the re-load asks for. It refuses a key or an import path the
// loader refuses, among them an import whose key climbs above the root
// ([KeyLeavesRoot]), even from an importer whose own key does.
func SyntheticImportKey(importerKey, importPath string) (string, error) {
	if err := CheckImportPath(importPath); err != nil {
		return "", err
	}
	importer, err := NormalizeSyntheticKey(importerKey)
	if err != nil {
		return "", fmt.Errorf("importer: %w", err)
	}
	key, err := NormalizeSyntheticKey(ImportFileName(ImportKeyText(importer, importPath)))
	if err != nil {
		return "", fmt.Errorf("import %q: %w", importPath, err)
	}
	if KeyLeavesRoot(key) {
		return "", fmt.Errorf("import %q resolves to %q, %w", importPath, key, ErrKeyAboveRoot)
	}
	return key, nil
}

// ErrKeyAboveRoot is what [SyntheticImportKey] wraps when an import's key
// leaves the root: a wider root may hold it.
var ErrKeyAboveRoot = errors.New("above the synthetic root")

// KeyLeavesRoot reports whether key, a slash-separated key relative to a
// synthetic root, is absolute or climbs above the root once cleaned and in
// NFC, the form [NormalizeSyntheticKey] judges: "./C:/x" cleans to a drive. The
// root bounds imports: a source key may climb above it, and an import that
// reaches such a key is refused.
func KeyLeavesRoot(key string) bool {
	c := norm.NFC.String(path.Clean(key))
	if c == ".." || strings.HasPrefix(c, "../") {
		return true
	}
	_, err := location.NewSourceID(c)
	return errors.Is(err, location.ErrAbsolutePathSourceID)
}

// ImportKeyText resolves an import path against its importer's key as text.
func ImportKeyText(importerKey, importPath string) string {
	if strings.HasPrefix(importPath, "./") || strings.HasPrefix(importPath, "../") {
		return path.Join(path.Dir(importerKey), importPath)
	}
	return importPath
}

// ImportFileName returns the file name an import path resolves to: the path
// itself when it ends in ".yammm", else the path with ".yammm" added. An import
// never resolves to a file named by the bare path, of whatever content type, by
// the extension rule docs/SPEC.md states.
func ImportFileName(relativePath string) string {
	if strings.HasSuffix(relativePath, ".yammm") {
		return relativePath
	}
	return relativePath + ".yammm"
}
