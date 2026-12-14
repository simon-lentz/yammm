package source

import (
	"errors"
	"fmt"
	"path"
	"strings"
	"unicode"

	"github.com/simon-lentz/yammm/location"
	"golang.org/x/text/unicode/norm"
)

// errImportBackslash refuses an import path holding a backslash, which Windows
// reads as a separator and every other host as part of a file name, so the path
// would name a different file on each.
var errImportBackslash = errors.New("an import path separates its segments with / and holds no backslash")

// errImportNoFile refuses an import path that names a directory or nothing.
var errImportNoFile = errors.New("an import path ends in a file name, and this one ends in none")

// errImportControl refuses an import path holding a control character, Unicode
// class Cc: no terminal prints one, and Windows refuses those below U+0020 in a
// file name.
var errImportControl = errors.New("an import path holds no control character")

// errImportWindowsChar refuses an import path holding a character Windows
// refuses in a file name.
var errImportWindowsChar = errors.New(`an import path holds none of the characters : * ? " < > |, which Windows refuses in a file name`)

// errImportElementEnd refuses an element that ends in a dot or a space, which
// Windows drops from a file name, so the element would name another file there.
var errImportElementEnd = errors.New(`an import path element ends in neither "." nor a space, which Windows drops from a file name`)

// errImportDevice refuses an element Windows reads as a device whatever
// follows its first dot.
var errImportDevice = errors.New(`an import path element is not a Windows device name (CON, PRN, AUX, NUL, COM or LPT and a digit 1 to 9 or a superscript ¹, ² or ³, CONIN$ or CONOUT$), whatever follows its first "."`)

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
//
// A path names one file on every host: it holds no backslash, no control
// character and none of : * ? " < > |, and no element of the file it names
// ([ImportFileName]) but "." and ".." ends in a dot or a space or is a Windows
// device name before its first dot. This is the Windows half of x/mod's
// file-path element rule, judged on every host; x/mod's allow-list of
// characters is not, since no host refuses the rest.
func CheckImportPath(importPath string) error {
	if strings.ContainsRune(importPath, '\\') {
		return errImportBackslash
	}
	if strings.ContainsFunc(importPath, unicode.IsControl) {
		return errImportControl
	}
	if strings.ContainsAny(importPath, `:*?"<>|`) {
		return errImportWindowsChar
	}
	if NamesNoFile(importPath) {
		return errImportNoFile
	}
	for elem := range strings.SplitSeq(ImportFileName(importPath), "/") {
		switch {
		case elem == ".", elem == "..":
		case strings.HasSuffix(elem, ".") || strings.HasSuffix(elem, " "):
			return fmt.Errorf("%w: %q", errImportElementEnd, elem)
		case isWindowsDevice(elem):
			return fmt.Errorf("%w: %q", errImportDevice, elem)
		}
	}
	return nil
}

// isWindowsDevice reports whether elem names a Windows device: its text before
// the first dot, with trailing spaces removed as Windows removes them, is,
// ignoring ASCII case, CON, PRN, AUX, NUL, COM or LPT and a digit 1 to 9 or a
// superscript one, two or three, CONIN$ or CONOUT$.
func isWindowsDevice(elem string) bool {
	base, _, _ := strings.Cut(elem, ".")
	base = strings.TrimRight(base, " ")
	switch {
	case len(base) == 3:
		return strings.EqualFold(base, "CON") || strings.EqualFold(base, "PRN") ||
			strings.EqualFold(base, "AUX") || strings.EqualFold(base, "NUL")
	case len(base) >= 4 && (strings.EqualFold(base[:3], "COM") || strings.EqualFold(base[:3], "LPT")):
		switch base[3:] {
		case "1", "2", "3", "4", "5", "6", "7", "8", "9", "\u00b9", "\u00b2", "\u00b3":
			return true
		}
		return false
	}
	return strings.EqualFold(base, "CONIN$") || strings.EqualFold(base, "CONOUT$")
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
