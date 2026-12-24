// Package module states how an import path names a file: the module root it resolves against, the paths that
// name one file on every host, and the keys of sources held in memory.
//
// # The marker rule
//
// The module root of a schema on disk is the nearest directory above it that holds a [Marker] file. Module-style
// imports resolve against it, and the loader's import sandbox is opened at it.
//
// A marker is a regular file, or a symbolic link to one, that holds only blank lines and comment lines. A
// line ends at LF, CR, or CR LF, as a schema's line does. A blank line holds only spaces and tabs, and a
// comment line's first byte after its spaces and tabs is '#'. A UTF-8 byte order mark is refused, which
// reserves the byte for a later marker format. A marker larger than 64 KiB is malformed. A malformed marker
// fails the load and is never read as no marker.
package module
