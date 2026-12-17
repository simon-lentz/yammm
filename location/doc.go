// Package location identifies a source and a place in it: [SourceID], the identity of a source; [Position], a
// point in its text; and [Span], a range of its text.
//
// # File-backed identities
//
// [SourceIDFromPath] and [ResolveSourcePath] ask the filesystem what it calls a file. The identity's text is:
//   - absolute, with no "." or ".." segment
//   - valid UTF-8 in NFC
//   - written with "/" as its separator on every host
//   - resolved as far as the process can look: symbolic links are followed, and each component is spelled as
//     the host's answer spells it
//
// Two spellings that resolve to one host path give one identity. A file that two host paths reach, through a
// hard link, a firmlink or a bind mount, keeps two identities.
//
// An identity is not a path to open: NFC can change its bytes. Read a file through the path as given, or
// through the host path [ResolveSourcePath] returns.
//
// Case is read from the filesystem and not folded. On darwin and Windows the host's answer gives the spelling
// the volume holds. On any other host the typed case stays, so on a case-folding filesystem each spelling of
// a file has its own identity.
//
// On Windows a backslash is a separator, a SUBST drive resolves to its directory and a mapped drive to its
// share. On Unix a backslash is a file-name character, and a leading "//" names the root.
//
// # A ".." is evaluated on the text
//
// A ".." in a path is evaluated before anything is looked up, so "dir/link/../x" names "dir/x" whatever
// "dir/link" resolves to. The schema loader and the command-line tool do the same, so one path names one file
// in all of them. On Unix the kernel instead takes the parent of the directory it reached, and can name
// another file. A ".." inside a link's target is read as the host reads it.
//
// A path that ends in a separator or a "." element names a directory. One whose last element is not a
// directory is refused, as is a path under a regular file, with an error that matches syscall.ENOTDIR and
// never [fs.ErrNotExist].
//
// # Paths that do not exist yet
//
// A path resolves as far as it exists, and the missing tail is kept as typed, so the identity of a file
// before it is written equals the one after. A component the process cannot traverse ends the resolution in
// the same way. A dangling link resolves to the path the kernel will reach through it. A cycle of dangling
// links is refused, with ELOOP on Unix, and so is a path whose resolution passes through a form longer than
// the host allows.
//
// # Descriptor paths
//
// On every host but Windows, /dev/stdin, /dev/stdout, /dev/stderr, /dev/fd/N and, on Linux, an entry of a
// procfs descriptor table name an open descriptor. When the descriptor holds no directory, the path resolves
// to the descriptor's own name, such as /dev/fd/3. A path whose links reach one keeps its typed last element.
package location
