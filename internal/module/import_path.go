package module

import (
	"errors"
	"fmt"
	"path"
	"strings"
	"unicode"

	"github.com/simon-lentz/yammm/location"
	"golang.org/x/text/unicode/norm"
)

// Windows reads a backslash as a separator and every other host as part of a file name.
var errImportBackslash = errors.New("an import path separates its segments with / and holds no backslash")

var errImportNoFile = errors.New("an import path ends in a file name, and this one ends in none")

// No terminal prints a control character, Unicode class Cc, and Windows refuses those below U+0020.
var errImportControl = errors.New("an import path holds no control character")

var errImportWindowsChar = errors.New(`an import path holds none of the characters : * ? " < > |, which Windows refuses in a file name`)

var errImportElementEnd = errors.New(`an import path element ends in neither "." nor a space, which Windows drops from a file name`)

var errImportDevice = errors.New(`an import path element is not a Windows device name (CON, PRN, AUX, NUL, COM or LPT and a digit 1 to 9 or a superscript ¹, ² or ³, CONIN$ or CONOUT$), whatever follows its first "."`)

// NamesNoFile reports whether importPath ends in no file name: it is empty, ends in a separator, or its last
// segment is a dot segment.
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

// CheckImportPath refuses a path that does not name one file on every host. It refuses a backslash, a control
// character, any of :*?"<>|, a path that [NamesNoFile] reports, and an element other than the dot elements
// that ends in a dot or a space or is a Windows device name before its first dot. The elements are those of
// [ImportFileName].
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

// isWindowsDevice reports whether elem names a Windows device. Windows ignores ASCII case, the text after the
// first dot, and spaces before it.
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

// SyntheticImportKey returns the key a load under schema.WithSyntheticRoot looks an import up by. It resolves
// importPath as text, from importerKey's directory for "./" and "../" and from the root otherwise, and adds
// ".yammm" when absent. It refuses a key or an import path the loader refuses, and an import whose key climbs
// above the root ([KeyLeavesRoot]), even from an importer whose own key does.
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

// KeyLeavesRoot reports whether key, a slash-separated key relative to a synthetic root, is absolute or
// climbs above the root once cleaned and in NFC: "./C:/x" cleans to a drive. A source key may climb above the
// root, and an import that reaches such a key is refused.
func KeyLeavesRoot(key string) bool {
	c := norm.NFC.String(path.Clean(key))
	if c == ".." || strings.HasPrefix(c, "../") {
		return true
	}
	_, err := location.NewSourceID(c)
	return errors.Is(err, location.ErrAbsolutePathSourceID)
}

// IsRelative reports whether an import path resolves from its importer's directory, and not from the root.
func IsRelative(importPath string) bool {
	return strings.HasPrefix(importPath, "./") || strings.HasPrefix(importPath, "../")
}

// ImportKeyText resolves an import path against its importer's key as text.
func ImportKeyText(importerKey, importPath string) string {
	if IsRelative(importPath) {
		return path.Join(path.Dir(importerKey), importPath)
	}
	return importPath
}

// ImportFileName returns the file name an import path resolves to: the path, with ".yammm" added when absent.
func ImportFileName(relativePath string) string {
	if strings.HasSuffix(relativePath, ".yammm") {
		return relativePath
	}
	return relativePath + ".yammm"
}
