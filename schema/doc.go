// Package schema loads YAMMM schemas and gives read access to them. docs/SPEC.md defines the language.
//
// # Loading Schemas
//
// Load from file
//
//	s, err := schema.Load(ctx, "schema.yammm")
//
// Load from string (imports disallowed)
//
//	s, err := schema.LoadString(ctx, source, "schema.yammm")
//
// Load from in-memory sources with an explicit entry point
//
//	s, err := schema.LoadSourcesWithEntry(ctx, sources, entryPath, schema.WithModuleRoot(moduleRoot))
//
// A load that fails returns a zero Schema and, save for an option it refuses, a *[diagnostic.ResultError]
// holding its failures, read with errors.AsType and tested by code with errors.Is. A Fatal failure, which
// [diagnostic.Result.HasFatal] reports on the error's Result, is a load that could not start or finish for
// one of these reasons:
//
//   - an I/O failure, a cancellation, or an internal fault (E_INTERNAL)
//   - no sources, an entry path that names none, a source key the loader refuses, or two keys that name one
//     source
//   - a source name that is not valid UTF-8 or holds a character that does not print
//   - a source whose header cannot be parsed (E_SYNTAX)
//
// The error holds at most 100 failures the load collected, and a Fatal that ended the load beside them. An I/O
// failure keeps the host's error, so errors.Is(err, fs.ErrNotExist) is true when [Load] finds no file at its
// path. [WithSourcesTo] gives the sources of a load that fails, and a warning, info or hint reaches the caller
// through [WithWarnings] alone.
//
// # Module Root
//
// A load with a module root reads no import from outside it. The root of a [Load] is the first of these:
//
//   - the directory that [WithModuleRoot] names
//   - the nearest ancestor of the entry that holds a yammm.mod file
//   - the entry's directory
//
// A yammm.mod file can be empty. One that holds more than blank lines and # comments fails the load with
// E_LOAD_MODULE_ROOT_MALFORMED. The ancestors are those of the symlink-resolved entry path, so a file that
// only a symlinked spelling reaches needs [WithModuleRoot].
//
// # Source Keys and Synthetic Roots
//
// A source key of [LoadSourcesWithEntry] or [WithOverlay] names a file. An empty key, a root, a bare Windows
// volume, and a key that ends in a separator or in a "." or ".." element are refused with E_LOAD_IO_FAILURE.
//
// Under [WithSyntheticRoot] a source keyed "a/b.yammm" has the identity "embedded://app/a/b.yammm" on every
// host. A key that is absolute once cleaned, holds a backslash, or holds a character that does not print is
// refused too. A key can climb above the root with "..", and an import cannot.
//
// A synthetic root is normalized: its scheme in lower case, its text in NFC and its path cleaned. Its scheme
// has two or more characters and is not "string", which [LoadString] uses. After the scheme it holds ASCII
// letters and digits, the marks - . _ ~ ! $ & ' ( ) * + , ; =, characters past ASCII that print, and the
// characters / : @ in its path alone. A change of root changes every SourceID and [TypeID] of the load.
//
// # Constraint System
//
// A load builds every [Constraint] from its DSL form. The zero value of a bounded kind, such as
// FloatConstraint{}, is that kind with no bounds. Use [ResolveAlias] to unwrap an alias.
//
// # Structural Hash
//
// [StructuralHash] covers each rule that decides what instance data is valid, for every member of
// [Schema.Closure]. Closure membership is hashed, so the digest moves on a change to an imported schema this
// schema never references. The Schema Identity section of docs/SPEC.md states the input in full. The digest
// leaves out:
//
//   - invariant names, annotations, documentation comments, source spans and source paths
//   - the entry schema's direct import set and its import aliases
//   - which member owns a supertype, and which data type a property names
//
// So a test that compares a generated package's SchemaHash constant with StructuralHash cannot see stale
// generated code after a change the digest leaves out.
//
// # Merged Views and Property Identity
//
// A property inherited from several direct supertypes carries the union of their annotations. When that union
// differs from the declaration's own annotations, the entry in [Type.AllProperties] is a synthesized copy,
// not the Property its declaring type holds in [Type.Properties]. A map keyed by declared properties and read
// back while iterating a merged view must look up through [Property.Origin], or the copy misses the table:
//
//	name, ok := dtFieldNames[p.Origin()]
//
// # Immutability
//
// A loaded schema is immutable, and so is every value it hands out, so both are safe for concurrent use. An
// accessor over records, or over the references that name them, returns an iterator, and an accessor over
// plain values returns a fresh slice.
//
// # Type Identity
//
// == on two [Type] handles compares records, and a graph judges a record by the schema object. [TypeID]
// states when two handles name one type.
package schema
