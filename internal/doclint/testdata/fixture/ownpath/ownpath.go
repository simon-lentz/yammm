// Package path shares its name with the standard library's path, which it
// imports, so [path.Join] names the import's Join, which this package lacks.
package path

import "path"

// Clean cleans p as the standard library's path does.
func Clean(p string) string { return path.Clean(p) }
