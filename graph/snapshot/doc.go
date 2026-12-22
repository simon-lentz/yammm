// Package snapshot reads and writes a [graph.Snapshot] as a .ys document, a JSON format that keeps its
// instances, edges, compositions, duplicates and unresolved records. Provenance survives as source name and
// path, with a zero span.
//
//	data, err := snapshot.Marshal(ctx, snap)
//	loaded, err := snapshot.Unmarshal(ctx, data, s)
//
//	for entry, err := range snapshot.ScanDir(ctx, dir) {
//	    if err != nil { /* the scan stopped */ }
//	    if entry.Err != nil { /* this file failed; the next one follows */ }
//	    fmt.Println(entry.Header)
//	}
//
// # What a reader refuses
//
// [Unmarshal], [Verify], [Stat] and [UpdateMetadata] hold the whole document, and refuse with
// [E_SNAPSHOT_MALFORMED]:
//   - a top level that is not the format's four keys, in order, each once and none null, with nothing
//     after it
//   - an object that repeats a member name, or spells a declared one in another case
//   - a string encoding/json would rewrite: one that is not valid UTF-8, or that holds half of a surrogate
//     pair
//
// Every reader refuses a features entry, and a created_at that is no RFC 3339 time or that states a leap
// second or the zero time.
//
// [ReadHeader] and [ScanDir] stop at the end of the types table. They judge the strings up to it, and refuse
// a top level that is no object, a first section other than the header and a missing types section. No call
// caps its input. An [io.LimitReader] bounds what ReadHeader reads, and a header it cuts is refused as a
// truncated one.
//
// [Unmarshal] and [Verify] also refuse a document that breaks a fact of the graph package doc's "Structural
// facts", or holds two roots at one address ([graph.E_DUPLICATE_PK]). No option excuses them. [Stat] runs
// checks that need no schema, so Unmarshal can refuse a document that Stat accepts. A value outside its
// constraint, a missing required property and a broken invariant are no structural facts: [WithRevalidation]
// reports them.
//
// The integrity hash is an unkeyed SHA-256. It detects corruption and stops no deliberate edit, since anyone
// can recompute it. The header's [graph.Attestation] is the writer's word and not a proof, and it
// claims nothing of a rejected duplicate's values.
//
// # Files
//
// [WriteFile] and [ScanDir] evaluate a ".." in a path on its text, as the schema loader does, so it cancels
// the element before it and follows no symbolic link. A path that climbs out of the working directory is made
// absolute.
//
// [WriteFile] stages the bytes under a name of its own, such as snap.12345.ys.tmp for snap.ys. Concurrent
// writers of one path each commit their bytes whole, and the last rename wins. The file mode is 0o666 under
// the process umask. The parent directory is not synced, so on some filesystems the rename is not durable
// across a crash. A crash before the rename leaves a staging file, whose name ends in [TmpSuffix]. WriteFile
// does not check that the bytes are a valid document.
//
// WriteFile follows a symbolic link at the path as the kernel does, and a dangling link creates its file. It
// refuses before it stages anything:
//   - a cycle of links, with an error matching syscall.ELOOP
//   - a path that ends in a separator or a "." element, with an error matching syscall.EISDIR when it is a
//     directory, and syscall.ENOTDIR when its last element is a file, sits under one, or does not exist in an
//     existing directory
//
// [ScanDir] admits a regular file whose name ends in ".ys", and a symbolic link so named whose target is a
// regular file or cannot be read. A broken link yields an entry with an E_SNAPSHOT_IO error. An empty dir
// fails as a missing directory does, and a dir that is a file, or sits under one, fails with an error
// matching syscall.ENOTDIR.
//
// # Updating metadata
//
// [UpdateMetadata] keeps the bytes of every header member except metadata and integrity_hash. It writes the
// members in the order and the indent [Marshal] writes, and a member the format does not declare after them.
// It decodes no instance, so a body [Unmarshal] refuses for its instances is updated and still refused.
//
// # Errors
//
// A call returns nil, an error naming an option it does not take or a value outside an option's domain, or a
// *[diagnostic.ResultError]. [WriteFile] returns its own error, and [UpdateMetadata] can return the one its
// edit function gave. An issue below failure severity is never in an error.
//
// An issue for an I/O failure, a cancelled context or a library fault (E_INTERNAL) is Fatal. An Error issue
// refuses the input. [ReadHeader] checks ctx at entry alone. A function panics on a zero schema, a zero
// snapshot or a nil edit where it needs one. [ScanDir] panics when it is called, not when its sequence runs.
//
// # Wire format versions
//
// This package reads only the version it writes, version 4. It refuses any other with
// [E_SNAPSHOT_UNSUPPORTED_VERSION] and does not migrate it. A type is stated by its schema's name and
// its own, and not by a source path, so a document reads against the same schema loaded from another
// directory. A version 4 document of an earlier release can hold a duplicate record that names a parent.
// [Unmarshal], [Verify] and [Stat] refuse it with [E_SNAPSHOT_MALFORMED].
//
// # Concurrency
//
// All functions of this package are safe for concurrent use.
package snapshot
