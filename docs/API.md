# YAMMM Go Library API Reference

This document is the API reference for the YAMMM Go library, and it states the library's versioning policy.

The YAMMM language itself — grammar, types, expressions, constraints, and diagnostic codes — is specified in [SPEC.md](SPEC.md).

## Error Handling Conventions

A call that can fail returns `(T, error)`, or an `error` alone when it has no value to return, as `snapshot.Verify`, `snapshot.WriteFile`, `graph.Graph.Add`, `graph.Graph.Check`, `cypher.Config.CheckLabels`, `schema.CheckConstraint` and `gogen.CheckPackageName` do. `location.ResolveSourcePath` returns two values before its error, a call where the caller needs no reason, such as `instance.Validator.PrimaryKeyOf`, returns `false` as its last value, and `snapshot.ScanDir` yields an error only when the scan stops, holding a file's own failure in `ScanEntry.Err`. A call that cannot fail returns its value alone, such as `cypher.DropConstraintStatement` and `cypher.QuoteIdentifier`, and the introspection queries `neo4j.ShowConstraints` and `neo4j.ShowIndexes` are `string` constants.

**A failure is a `*diag.ResultError`.** A call that judges its input returns the Fatal and Error issues it drew as one `*diag.ResultError`, whose `Result` holds those failures alone. Read it with `errors.AsType[*diag.ResultError](err)`, which finds it through a `fmt.Errorf` `%w` tag and through `errors.Join`. Test it by code with `errors.Is(err, diag.E_IMPORT_CYCLE)`: a `diag.Code` is an error, and a `ResultError` matches every code among the failures it saw, a dropped one included. A refusal of the call itself, such as an option the call does not take, is an error with no diagnostic code. Some calls return a plain error for every failure, such as `markdown.Marshal` and `neo4j.CoerceParams`; each call's doc names what it returns.

**A cancelled call's error matches its context's under `errors.Is`.** It holds a Fatal `E_CONTEXT_CANCELLED`, save from `snapshot.ScanDir` and the `neo4j` calls, which return no diagnostic.

**Warnings go to a callback, never into the error.** A Warning, Info or Hint is not a failure, so no error holds one. A call that can draw one takes a `WithWarnings(func(diag.Issue))` option, as `go/types` takes each error through `Config.Error`: `schema.WithWarnings` for every load, `snapshot.WithWarnings` for `Unmarshal` and `Verify`, `cypher.WithWarnings` for `Config.Constraints` and `neo4j.WithWarnings` for `Diff`. The callback runs on the calling goroutine, once per issue in the order the call finds them, before the call returns. Without the option, and with a nil callback, such issues are discarded. A call that draws none takes no such option.

```go
var warnings []diag.Issue
s, err := schema.Load(ctx, "schema.yammm", schema.WithWarnings(func(i diag.Issue) {
    warnings = append(warnings, i)
}))
if err != nil {
    if re, ok := errors.AsType[*diag.ResultError](err); ok {
        fmt.Fprintln(os.Stderr, diag.NewRenderer().FormatResult(re.Result))
    }
    return fmt.Errorf("load schema: %w", err)
}
```

**Read the error first, then the value.** The two are independent, and all four combinations occur:

- A value and a nil error — success. Where the value is a slice, success covers each entry. `snapshot.ScanDir` yields one `snapshot.ScanEntry` per file, and the entry holds that file's failure in its own `Err`. A record is a handle (see [Values](#values)), so `IsZero` reports that it holds none.
- No value and an error — failure.
- A value and an error — a partial answer, and a documented contract on two surfaces. `snapshot.Stat` returns a populated summary beside an error holding the body's failures, such as `E_SNAPSHOT_INTEGRITY_MISMATCH`; `instance.Validator.Validate` returns one slot per input, a zero `ValidInstance` for each refused one, beside an error that holds every refusal. Discarding the value here loses real data.
- No value and a nil error — nothing to do. `instance.Validator.Validate` returns `nil, nil` for nil input and the empty slice for a non-nil empty input, once the type name resolves to a type that is neither abstract nor a part type; an unknown name returns `nil` beside an error, and so does the name of an abstract or part type, whatever the batch holds.

## Conventions

The exported API holds to these shapes, each the standard library's where it has one:

- **Results.** `(T, error)`, with a warnings callback for issues below failure severity: the `go/types` `Config.Error` precedent ([Error Handling Conventions](#error-handling-conventions)).
- **Settings and knobs.** A setting every call of a package shares is a field of a config struct whose zero value is the default, as `cypher.Config` is. A knob of one call is an option, one `Option` type per package. In `schema`, `snapshot` and `neo4j`, where several calls share that type, a call refuses an option it does not take with an error, with no diagnostic code, that names the option and the call. A value outside the domain its option documents is refused the same way, before the call judges its context or its input: `neo4j.NodeQueries: WithNodeChunkSize(0): want 1 or more`. No value is moved into its domain. An option that takes a map or a slice copies it. A nil `Option` is a programmer error, and the call that applies it panics, as calling a nil func does.
- **Collections.** An accessor over records returns `iter.Seq` or `iter.Seq2` and is named for what it yields, as `Schema.Types` and `Snapshot.Instances` are; a container names its iterators as `maps` and `slices` name theirs: `All`, `Keys` and `Values`. An indexed container adds `Len` and `At(i)`, as `immutable.Slice` and `immutable.Key` do ([Values](#values)).
- **Text.** A type with a display form implements `fmt.Stringer`, and one with a wire text form `encoding.TextMarshaler` too, as `snapshot.TypeRef` does.
- **Lookups.** A lookup that can miss returns `(T, bool)`, as a map index does: `Schema.TypeByID`, `Snapshot.InstanceByKey`, `immutable.Properties.Get`.
- **Exports.** A name is exported only when a consumer outside the module needs it. The module's packages share everything else through `internal/`, so no exported name exists for this module's own tests.

## Values

The validator reads a property value by the rules below. The graph, the `.ys` writer, and the write path of `neo4j` hold and write each value as a validator stored it or the `.ys` reader read it, by these rules. `neo4j.CoerceParams`, which takes a value from a caller that writes its own Cypher, reads a value at a declared key as the validator reads it and sends it as the write path sends the value the validator stores.

**The one form.** A scalar value is nil, a `bool`, a `string`, an `int64`, a `uint64`, a `float32`, a `float64`, a `json.Number` whose text is a JSON number literal, a `time.Time` or a `uuid.UUID`. A value of another signed integer kind is read as an `int64`, and one of another unsigned kind as a `uint64`. A list or a map is read element by element, and each element by these rules.

**Numbers.** An Integer is an integer Go value or an integer literal, a `json.Number` with no `.`, `e` or `E`. A float is never an Integer, whole or not, so `5.0` and `1e2` are floats. A `json.Number` is a number only when its text is a JSON number literal. At a Float, every number a finite `float64` holds is read as its nearest `float64`: an integer past 2^53 rounds to it, and `-0` keeps its sign. An integer literal past `int64` stays the literal: an Integer refuses it, and a Float reads it as its nearest `float64`. The validator and the `.ys` reader store a number a finite `float64` holds at a Float as a `float64`. No key component is an integer literal no `int64` holds or a literal no finite `float64` holds.

**Named types and pointers.** A named type whose base is a string, a bool or a number is read as its base value, so a `type Tier string` value is a `string`; `json.Number` is the one exception, and is read as itself. A slice is a list whatever its element type, a named slice type included. A pointer is no value of any form, nil or not and whatever it points to: the validator refuses it, with `E_EDGE_SHAPE_MISMATCH` where a relation takes an object or an array and with `E_TYPE_MISMATCH` at every other position, so a caller passes the value itself, and nil for none. An `immutable.Slice` is read as a list, and an `immutable.Properties` as an object where a relation takes one. A struct or an array these rules do not name, a non-nil map whose keys are not strings, a channel, a function, an `unsafe.Pointer` and a complex number are no value of any form.

**Text.** A string that is not valid UTF-8 is no text. The validator refuses it with `E_TYPE_MISMATCH` at a String, a Timestamp, a Date, a UUID, an Enum or a Pattern, before any rule of the kind reads its bytes.

**Absence.** A value that holds none is absent: nil, a nil slice, a nil map and a nil `immutable` container (`immutable.IsNilContainer`). A nil pointer, channel or function is not absent: it is a value of no form. Absent is not empty: `[]any{}` is an empty list, and a nil slice is no list. At a property, an edge property, an association and a composition, an absent value is read as the value left out, whatever the relation's multiplicity, and its key still names its member, so it is an unknown field where it names none: a required property draws `E_MISSING_REQUIRED`, a required composition `E_UNRESOLVED_REQUIRED_COMPOSITION`, a required association `graph.Check`'s `E_UNRESOLVED_REQUIRED` with the reason `absent`, and an optional one is left out. The `.ys` reader reads a property or an edge property stored as `null` the same way: the member is left out, and the next `Marshal` writes no member for it. A Neo4j write of that snapshot sets no value for the member, as for any member left out, so the `SET n += ...` it runs keeps a value an existing node holds there; v0.21.1 passed the `null`, which removed it.

**Time, date and UUID.** A valid instance holds a value at a Timestamp as text in RFC 3339 with fractional seconds. It holds a value at a Date as `2006-01-02` in the value's own location, and a value at a UUID in its canonical lowercase form. The `.ys` document writes that text; the `neo4j` write path writes a Timestamp as a ZONED DATETIME, save one at a UTC offset past 18 hours, which it refuses, and a Date as a DATE. A `time.Time` is valid at a Timestamp or a Date only when the text it is stored as parses back by the rule that checks a string at that kind. At a Timestamp a `time.Time` is rendered as RFC 3339 with fractional seconds and that text is stored as a string is, so a time and the text it renders as are held as one text.

**Keys.** A component of a primary key, a target key, or a key a duplicate or an unresolved record states must render back unchanged through `graph.FormatKey` and `graph.ParseKey`, and a key component agrees with its key property only when both are of one kind. A keyless part stores no key. Every primary-key kind stores text, so a root's stored key holds only JSON strings; a key a reference states that holds another form names no root, and revalidation judges an unresolved record's. A validator stores no other key, and the `.ys` reader refuses one with `E_SNAPSHOT_MALFORMED`.

**Nested collections.** A List whose element is a List or a Vector is valid at the validator, and each writer writes it or refuses it. The `.ys` document writes it and reads it back, by the same rules as any list. The `neo4j` write path refuses a value of one with `ErrUnsupportedListElem`, as `schema/cypher`'s DDL refuses the property with `E_NEO4J_UNSUPPORTED_TYPE`: Neo4j has no nested collection property type.

**Ownership.** Each root, each record that a `schema.Schema` or a `graph.Snapshot` holds, and `instance.ValidInstance` and `instance.ValidEdgeData`, which the validator hands out, is a handle: a struct with one unexported pointer. Other results include plain values, such as a constraint, `immutable.Properties` or `diag.Result`. `Snapshot.Attestation` returns a pointer to a copy of a plain struct, or nil. No exported method of a handle returns a pointer to its stored state or a slice of it. An invariant's compiled tree and a pattern's compiled form have no public read: `Invariant.Expression` returns an invariant's expression as text that parses to the same tree, `Invariant.Span` locates its source in `Sources.Content`, from its `!` through its expression, its doc comment left out, and `regexp.Compile` compiles a loaded pattern from `PatternConstraint.Pattern`. The text is the expression's tokens as the author wrote them, with comments removed: a gap between two tokens is one line break when it holds one, else one space, since a regexp literal cannot cross a line. A caller holds no address of a handle's record, so `*t = schema.Type{}` does not compile. Two handles are equal when they name one record, so a handle is a map key. The zero handle names no record, and `IsZero` reports it. On a zero `schema` record an accessor panics at the call, an iterator's included; a zero `schema.Sources`, and a zero record of `graph` or `instance`, answers as holding nothing, with no panic. A handle has no JSON form, and `encoding/json` writes one as `{}`. A lookup returns `(T, bool)`. A handle is a struct and no value of any form, so a handle at a property, the zero one among them, is not absent: the validator refuses it with `E_TYPE_MISMATCH`, where v0.21.1 read a nil pointer as absent.

**Collections.** An accessor over records, or over a type's references to other types (`TypeRef`, `TypeID`), returns `iter.Seq` or `iter.Seq2`, and no slice form exists. A caller that needs a slice calls `slices.Collect` on an `iter.Seq`. A slice that an accessor returns is a fresh one, such as `Annotation.Args`, `EnumConstraint.Values`, `Snapshot.Types`, `Sources.SourceIDs` and `Instance.ComposedRelations`.

## Loading Schemas

Schemas are loaded from files or in-memory sources using the `schema` package.

### Load Functions

```go
// Load from file path
s, err := schema.Load(ctx, "path/to/schema.yammm", opts...)

// Load from string content (sourceCode first, then sourceName)
s, err := schema.LoadString(ctx, content, "source-name", opts...)

// Load from in-memory sources with an explicit entry point; a relative key
// resolves under the WithModuleRoot root, joins the WithSyntheticRoot root,
// or resolves under the working directory without either
s, err := schema.LoadSourcesWithEntry(ctx, sources, entryPath, opts...)
```

A path `Load` reads, and a key `LoadSourcesWithEntry` registers under a module root on disk, names a directory when it ends in a separator or a `.` element, as a Unix kernel reads it, on every host. So `s.yammm/` and `s.yammm/.` name no file: where `s.yammm` is a regular file `Load` is refused with a Fatal `E_LOAD_IO_FAILURE` whose message ends in `not a directory` on every host, where v0.21.1 read the file. A source key names a file, so `LoadSourcesWithEntry` refuses a key in that form, and a key that is `.` or whose last element is `..`, whatever the disk holds, under a module root on disk and under `WithSyntheticRoot` alike, with a Fatal `E_LOAD_IO_FAILURE` saying the key names a directory, where v0.21.1 cleaned it to `s.yammm`.

### Load Options

Every load takes `schema.Option` values. A load refuses an option it does not take, and returns a zero `Schema` beside an error, with no diagnostic code, that names the option and the load.

| Option | Taken by | Description |
| ------ | -------- | ----------- |
| `WithModuleRoot` | `Load`, `LoadSourcesWithEntry` | Root directory for module-style imports; under these two calls an empty root sets no root. A call that refuses the option refuses an empty root too. It is the first rung of the ladder in [Module root discovery](#module-root-discovery), and under it no `yammm.mod` marker is read at all. `Load` refuses a root that is not a directory it can open with a Fatal `E_LOAD_IO_FAILURE`, whether or not the schema imports anything, and `LoadSourcesWithEntry` refuses one that is a file or lies under one; a missing root loads there |
| `WithSourcesOnly` | `LoadSourcesWithEntry` | With `true`, read imports only from the pre-registered in-memory sources: a miss errors instead of reading a file. Under a module root on disk the sandbox still judges each import first, so the root is opened, and an import whose file is on disk is held to the disk's spelling. It decides where an import is read from, never a source's identity |
| `WithSyntheticRoot` | `LoadSourcesWithEntry`, without `WithModuleRoot` | Give in-memory sources synthetic identities under a root such as `embedded://app`, so type identities do not move with the working directory (see [Synthetic source identities](#synthetic-source-identities)) |
| `WithWarnings(fn)` | every load | Receive each Warning, Info and Hint the load draws, in the order found, before the load returns; no such issue is in the load's error |

### Module root discovery

The module root is the directory that module-style imports (`import "lib/dep"`)
resolve against, and the boundary the import sandbox is opened at. `Load`
resolves it over three tiers, and each names the root's origin in an import
diagnostic's `module_root_origin` detail:

| Tier | Source of the root | Origin |
| ---- | ------------------ | ------ |
| 1 | Explicit — `WithModuleRoot`, the `--module-root` flag, or the language server's `ModuleRoot` config | `explicit` |
| 2 | Discovered — the nearest ancestor directory holding a `yammm.mod` marker | `discovered` |
| 3 | The entry schema's own directory | `default` |

An editor's workspace folder is no tier: with no marker above it, a document's
module-style import resolves against the document's own directory, in the editor
as on the command line.

Discovery is additive: with no marker anywhere above the entry file, behaviour
is exactly what it was before — the entry schema's own directory.

Discovery has no Go surface: `Load` runs it, as do the `yammm` command and the
language server, each with the one rule below, so one schema gets one root. A
caller that wants a root of its own passes `WithModuleRoot`. A malformed marker
fails the load with `E_LOAD_MODULE_ROOT_MALFORMED`, whose `module_root` detail
names the marker's directory; a marker that cannot be read fails it with a Fatal
`E_LOAD_IO_FAILURE`.

The marker's file name is `yammm.mod`.

**The marker's content rule.** In this version the file must hold only blank
lines and comment lines. A line ends at a newline as a schema's line does (LF,
CR, or CR LF), or at the end of the file. A blank line holds only spaces and tabs, and a comment line's
first byte after its spaces and tabs is `#`. Any other content — including a
UTF-8 byte order mark, a line that begins with any other white space, a directory of that name, a
dangling symlink of that name, or a file over 64 KiB — draws
`E_LOAD_MODULE_ROOT_MALFORMED` at Error severity and **fails the load**. A
marker the author wrote and the loader ignored is the failure this mechanism
exists to remove, so there is no silent fall-through. Refusing content now
reserves the whole format space: no file written today can be reinterpreted by
a later release.

**The nearest marker wins**, so a nested marker deliberately narrows a
sub-module's root.

**A discovered root widens the import sandbox.** Every import read goes through
`os.OpenRoot(moduleRoot)`, so committing a `yammm.mod` at a repository root
grants the loader read access to that whole subtree for imports. That widening
is the mechanism working — it is what makes a repository-relative import
resolve — but it is a consequence worth stating before you commit the file.

**The walk is canonical.** It runs on the symlink-resolved ancestor chain, so a
marker reachable only through a symlinked spelling of the entry path is not
consulted. Pass `WithModuleRoot` for that case.

**An explicit root reads no marker.** Tier 1 wins before discovery runs, so a
malformed `yammm.mod` above a load that passes `WithModuleRoot` is never
reported. That is what "explicit wins" means: a caller can always override a
marker it did not put there.

**Import failures name the root and where it came from.** Every diagnostic in
the import-resolution family — `E_IMPORT_RESOLVE`, `E_PATH_ESCAPE`,
`E_IMPORT_CYCLE` — carries `module_root` and `module_root_origin` details, over
the five origin values `explicit`, `discovered`, `synthetic`, `default` and
`none`, and states the same provenance in its message for the text renderer.

**A failed import read is classed by its cause.** An import path that names nothing —
no file, a name longer than the host allows, or an element the path needs as a
directory that is not one — draws
`E_IMPORT_RESOLVE`, the schema's to correct. A file the filesystem refuses to
read, such as a directory or a file the process may not read, draws a Fatal
`E_LOAD_IO_FAILURE` at the declaration, as the entry's failed read does, and
the `yammm` command exits 3. A module root on disk that cannot be opened draws
one Fatal `E_LOAD_IO_FAILURE` for the load: `Load` refuses an explicit root
before it reads any import, `LoadSourcesWithEntry` refuses a root that is a
file or lies under one before it reads any source, and
otherwise the load draws it at the first import that opens the root, whatever
the root's origin and whatever source then binds the import. The `yammm-lsp`
server is the one exception: it opens a configured root before it reads any
source, as the command line judges `--module-root`. An import whose file is on disk is held to the disk's spelling
of each element its path spells, whichever source then binds it. A directory
holding such an element that the load cannot list, one the process may search
and not read included, draws a Fatal `E_LOAD_IO_FAILURE` at the declaration.
The load lists each judged directory once, so its cost grows with the entries
those directories hold.

### Synthetic source identities

`LoadSourcesWithEntry` derives each source's `SourceID` from the module root and
the key, so the identities — and therefore every `TypeID` — carry a filesystem path. That path moves with
the working directory, the checkout, and the container mount point.
`WithSyntheticRoot` replaces it:

```go
s, err := schema.LoadSourcesWithEntry(ctx,
    gen.SerializedSources(), // a generated package's embedded sources
    gen.SerializedEntry,
    schema.WithSyntheticRoot("embedded://app"), // stands in for the module root
)
```

A source keyed `a/b/x.yammm` then has the identity `embedded://app/a/b/x.yammm`
on every machine. The root also stands in for the module root, so module-style
imports resolve under it. The root names every identity the load mints, so the
given sources are every source the load reads: an import they do not hold fails
as not among them, an import whose key is absolute once cleaned and in NFC or
climbs above the root is `E_PATH_ESCAPE` whether or not they hold it, unless
the import-path rule refuses its text first (`E_IMPORT_RESOLVE`, as for the `:`
of a drive), and the load reads no disk, whether or not `WithSourcesOnly`
is passed.

The option refuses rather than degrades. Each of these is an error:

| Condition | Why |
| --------- | --- |
| A root not of the form `scheme://authority`, optionally followed by a path — empty, `embedded://`, `embedded:`, `.`, `/abs` — one whose scheme is one letter or is `string` in any case, one whose authority is `.` or `..`, or one whose path climbs above its authority (`embedded://app/..`) | Without an authority two roots join one identity (`embedded://` and `embedded:` both gave `embedded:/main.yammm`), a root with no scheme reads as a directory, a one-letter scheme reads as a drive, and `string://` is the identity `LoadString` mints. A root is normalized once — the scheme in lower case, the text after it in NFC, the path cleaned — so `EMBEDDED://app/`, `embedded://app//` and `embedded://app/.` are all `embedded://app`. The authority keeps its case |
| A root holding, after its scheme, a character outside its set — a `?`, a `#`, a `%`, a backslash, a space, a control, format or other character that does not print, one of `" < > [ ] ^ { \| }` or a backtick, or a `:` or `@` in its authority — or text that is not valid UTF-8 | After the scheme a root holds ASCII letters and digits, `/`, the marks `- . _ ~ ! $ & ' ( ) * + , ; =`, `:` and `@` in its path alone, and a character past ASCII that prints: a letter, mark, number, punctuation or symbol, as `strconv.IsPrint` reports. It names no server, so it takes no port, no user, no query and no fragment, and no percent escape, which would give one root two spellings. The set is applied to the root in NFC, so U+1FEF GREEK VARIA, which NFC makes a backtick, is refused |
| The option beside `WithModuleRoot`, an empty root included | The two name one concept and the load can honor only one. The error names both options and carries no diagnostic code |
| The option passed to `Load` or `LoadString` | It could only ever be a silent no-op there. The error names the option and the load, and carries no diagnostic code |
| An absolute source key — as given, or once cleaned and in NFC (`./C:/x.yammm`, or a key spelled with U+212A KELVIN SIGN, which NFC makes `K`) — or one naming the root itself or a directory above it (`..`) | An absolute key collides with file-backed identities, and neither the root nor a directory above it is a source. A key that escapes the root is allowed: it keeps its leading `..` and yields a stable, distinct identity |
| A source key that ends in `/` or a `.` or `..` element (`x.yammm/`, `x.yammm/.`, `sub/x/..`) | Such a key names a directory, as it does under a module root on disk, where it is refused too; v0.21.1 cleaned it to the file it would otherwise name |
| A source key holding a backslash | Windows reads a backslash as a separator and every other host as part of a file name, so one store would name different sources on each |
| A source key holding a character that does not print — a control character, a bidi or other format character, a space past ASCII, a line or paragraph separator, a private-use or unassigned code point | Such a character renders as nothing or reorders the text around it, so two identities could read alike. Every synthetic identity the library judges is held to this rule, a `LoadString` name and `location.NewSourceID` among them. `location.NewSourceID` and `gogen.Marshal` return an error wrapping `location.ErrUnprintableSourceID`; `location.NewSourceID` judges the absolute shape first, so a name that is absolute too wraps `location.ErrAbsolutePathSourceID`. A load reports its text, so `errors.Is` cannot match it there. The verdict follows the Unicode tables of the Go toolchain that builds yammm, so a character a later Unicode assigns is refused until that toolchain moves. The ASCII space stays legal in a key |

A relative import (`"./x"`, `"../x"`) resolves against the importing source's
key, as text: `"../dep"` from `a/b/main.yammm` is `a/dep.yammm`. The root bounds
an import: one whose key is absolute once cleaned
and in NFC, such as `"/dep"`, or climbs above the root, such as `"../dep"` from
`main.yammm`, is `E_PATH_ESCAPE` whatever the sources hold, while a source key
may climb above it. An import path is first held to the rule SPEC's File
Extension and Conventions states on every host, so a drive spelling such as
`"C:/dep"` holds a colon and is `E_IMPORT_RESOLVE` on its text. `gogen.Marshal` keys each source
it embeds through an import by the loader's own rule, so the re-load asks for
the key it wrote; the entry and a source nothing imports key from their
identities. One key rule serves both: it returns a key cleaned and in NFC, or
refuses it; a source key keeps a leading `..`, and an import that reaches such a
key is refused. The loader and `gogen.Marshal` both read
a key through it. A key it returns is a fixed point: the rule returns it unchanged. `Schema.ModuleRoot()` reports the synthetic root — it is the
root the load resolved imports against — so a schema loaded this way is a
supported input to `gogen.Marshal`, whose embedded keys are relative to it.

**Adopting a synthetic root changes every `SourceID` and `TypeID` the library
hands out**, and a later change to the root value changes them again. A `.ys`
snapshot written before the switch still loads: a type row holds the schema's
name and the type's name, and no path.

### Error Handling Pattern

All load functions return `(Schema, error)`:

- A zero `Schema` and an error: failure. The error is a `*diag.ResultError` holding the load's failures, such as syntax errors and type resolution failures, or, for an option the load refuses, an error naming it.
- A `Schema` that is not zero and a nil error: success. The load's warnings went to `WithWarnings`.

```go
s, err := schema.Load(ctx, "schema.yammm")
if err != nil {
    if errors.Is(err, diag.E_IMPORT_CYCLE) {
        // one failure's code, read through the error
    }
    return fmt.Errorf("load schema: %w", err)
}
// Use s
```

### Diagnostic Completeness

One load pass reports every *independent* error in the schema and its import
closure — each exactly once:

- **Import failures accumulate.** Every unresolvable or failed import is
  reported at its own declaration, save two: a load that takes no imports
  draws one `E_IMPORT_NOT_ALLOWED` at the first import the parser keeps, and a
  module root on disk that cannot be opened draws one Fatal for the whole
  load, at the first import that opens the root or, when the load refuses the
  root before any import, with no position. One broken import does not hide its
  siblings, and the source's own types and data types are still judged: a
  check of one is withheld only when it reads a reference through the failed
  import, whether the declaration's own, one in a member or a data type it
  reads, or one in a type's `extends` chain. A source whose schema name a
  schema of the load already holds draws `E_DUPLICATE_SCHEMA` and is not
  judged further. A shared
  broken import in a diamond-shaped graph is compiled once — its own
  diagnostics appear once, and each import declaration that binds it adds one
  `E_UPSTREAM_FAIL` at that declaration.
- **References through a failed import are deferred, not re-blamed.** A failed
  import reports at its declaration, save the two above: a load that takes no
  imports reports once, at the first import, and a module root that cannot be
  opened is reported once. A later import of one source, with an alias or
  without one, draws `E_DUPLICATE_IMPORT` when the failure keeps the source's
  identity, as a compile failure or a cycle does. Beside it, a source that failed
  to compile draws that import's own `E_UPSTREAM_FAIL`, and a cycle draws no
  second report. A file the load cannot find or read keeps no identity, so two
  imports of one missing file each draw `E_IMPORT_RESOLVE`, and two of one
  unreadable file each draw its Fatal `E_LOAD_IO_FAILURE`, unless the later
  declares an alias already bound, which the next rule judges. Every reference
  through the alias of a failed import is skipped silently, and so is one through
  the alias a path the import-path rule refuses would derive, when that path names
  a file and no declaration holds the alias. A qualifier that names no declared import at all remains a
  genuine `E_UNKNOWN_TYPE`.
- **An alias binds once (keep-first).** The first declaration of an alias
  wins at every layer; a later declaration of the same alias is reported
  with `E_DUPLICATE_IMPORT` and stays inert — not loaded, not resolved,
  not wired. References through the alias resolve against the kept first
  binding.
- **A name binds once (keep-first).** A schema's types and data types share
  one namespace, and the first declaration of a name is the one that stands.
  Each later declaration draws `E_DUPLICATE_TYPE`, with the
  first declaration as its related span, and is not completed: until the
  duplicate is gone its body draws no issue but the parser's. A reference that wants a
  declaration refused because a declaration of the other kind holds the name
  resolves to nothing and is skipped silently.
- **A member of unknown type withholds only the merge verdicts it decides.**
  A property or an edge property has an unknown type when the type reads a
  name that did not resolve. That cause is already reported, once. A type
  whose argument the parser refused keeps its kind and is judged by the
  arguments it kept. A pair of definitions that holds such a
  member, or a relation whose target did not resolve, draws
  `E_PROPERTY_CONFLICT` or `E_RELATION_COLLISION` only when every resolution
  leaves the two apart, as another kind or multiplicity does. Two known
  definitions beside one of unknown type are judged as for any member, and an
  own declaration of unknown type over two inherited definitions of another
  kind is one conflict. The answer is the same in any order of the `extends`
  clause.
- **The all-or-nothing contract is unchanged.** Any error still yields a
  zero `Schema`; completeness changes what the error carries, not the
  contract.

`LoadString` rejects import
declarations with a single `E_IMPORT_NOT_ALLOWED`, each import counted, one
whose alias is refused included. The
rejection does not end the analysis: the rejected aliases are deferred as a
failed import's is, and the source's other diagnostics are reported
alongside it by the rule for a failed import above. Rejected imports are never probed or
resolved.

#### Issue limit

As a load runs its error stores at most 100 failures. A Fatal that ends a load from outside its collection, as the entry's I/O failure, a cancellation or a refused input does, joins them past that number; a Fatal raised during collection, such as a header that does not parse, an import's failed read, a module root an import cannot open or an internal fault, is stored as any failure is. The limit bounds *collection*: once it is reached, every further
failure is counted in the error's `Result.DroppedCount()` and flagged by its
`Result.LimitReached()`. A Warning, Info or Hint takes no slot and is never
dropped: `WithWarnings` receives each one. **The cap retains the most severe
failures seen, not the first ones seen.** When the store is full and an arriving
Fatal finds a stored Error, the Error is evicted and the Fatal takes its slot;
an arriving failure that is no more severe than the least severe stored one is
itself the drop. Arrival order breaks ties within a single
severity — among equally severe failures the earliest-arrived are retained — but
never decides survival across severities. The *display* order of surviving issues is always deterministic.
Dropped failures still count in the error's `SeverityCounts()` and
`CodeCounts()`, and `errors.Is` matches a dropped failure's code (the counts
reflect every failure *seen*, not only those stored), so truncation never
hides a failure and the all-or-nothing contract holds regardless of the limit.
Under `snapshot.WithRevalidation` the revalidator's failures take the
`snapshot.WithIssueLimit` limit with the read's own, and its warnings take none. When the cap was hit,
the JSON output format carries `limitReached` and `droppedCount`. A
truncated result merged with `Collector.Merge` or `MergeFunc` keeps both, and
`MergeRetag` counts as dropped only the issues of the codes its retag keeps. A cap is a collector's
setting, so a `Result` reports none. The CLI's text output appends a
dropped-issues note to a result it renders as diagnostics; `snapshot info
--dir`'s table names an entry's first error or warning alone, and its JSON
carries each entry's `limitReached` and `droppedCount` in the entry's
`diagnostics` member.

### One Object Per Source

A load holds one `Schema` per `SourceID`, so every import of one source binds one object, and a diamond holds one compile of the import it shares. A load holds one schema per name: two sources that declare one name are `E_DUPLICATE_SCHEMA`, reported at the second declaration, with `E_UPSTREAM_FAIL` on an import that reaches it. The second is judged before it is completed, so it draws the report whatever else it draws. A schema whose load reported an error takes no name. An import that closes a cycle is `E_IMPORT_CYCLE`, on the declaration that closes it; a later declaration of the same source draws `E_DUPLICATE_IMPORT` instead.

Each `Load` call compiles its own schemas and shares nothing with another, so `==` on two `Schema` or `Type` handles from two loads of one source is false. Compare `TypeID`s, or `schema.StructuralHash`, across loads.

## Constraint Values

The `schema` package exports no constraint constructor, so a caller holds a constraint a loaded schema gives, a property's or a datatype's, or the zero value of a kind.

`schema.CheckConstraint(c) error` returns why `c` cannot judge a value, or `nil` when it can. Every constraint a loaded schema holds passes. It refuses a nil constraint, the zero value of a kind that needs an argument — an `EnumConstraint` (fewer than two values), a `PatternConstraint` (no pattern), a `VectorConstraint` (a dimension outside 1 to 65536), a `ListConstraint` (no element constraint) and an `AliasConstraint` (a name no `.yammm` source writes) — and a constraint of a Go type the `schema` package does not construct, such as a pointer to one, each at any `List` depth. `neo4j.CoerceParams` calls it before it reads a value.

### Annotations

Annotations declared in `.yammm` are carried on the loaded schema:

- `Property.Annotations()` / `Annotation(name) (Annotation, bool)` — a property's `@name` annotations.
- `Type.Annotations()` / `AllAnnotations()` — a type's `@@` members (own, and own-plus-inherited).
- `Annotation` exposes `IsZero()`, `Name()`, `Args() []AnnotationArg`, `Documentation()`, `Span()`; `AnnotationArg` exposes `Text()`, `Kind() AnnotationArgKind`, `Span()`.

Annotation structure and eligibility are validated at load; see [SPEC.md](SPEC.md#annotations) for the blessed set and the diagnostics they produce.

**Merged views and property identity.** A property inherited from several direct supertypes, none of which descends from another, carries the union of their merged views' annotations, so the entry in `Type.AllProperties()` may be a *synthesized* copy rather than the `Property` its declaring type holds in `Properties()`. `Property.Origin() Property` returns the declared property — itself when nothing was merged — and is the correct key for any map built from declared properties and read back over a merged view. Everything `Origin()` discards is annotation state: name, documentation, constraint, datatype reference, optionality, primary-key status, span, and declaring scope are preserved on the copy.

## Instance Validation

The `instance` package validates Go data against compiled schemas. Each instance is represented as an `instance.RawInstance` struct:

```go
type RawInstance struct {
    Properties map[string]any         // raw property values keyed by name
    Provenance instance.Provenance   // optional source location metadata for error reporting
}
```

`Properties` is a `map[string]any` of native Go values. The checkers accept them directly — `time.Time` for a `Timestamp` or `Date` (one outside years 0 to 9999 is refused, as is one at a `Timestamp` whose UTC offset is 24 hours or more), any Go integer width for an `Integer` — so marshaling a struct through JSON is one convenient way to build the map, not a requirement. `instance.BuilderFor` is another.

### Validator Creation

```go
validator := instance.NewValidator(schema, opts...)
```

### Validator Options

| Option | Description |
| ------ | ----------- |
| `WithIssueLimit` | Cap the issues one instance stores, and count the rest as dropped (default: 100, and 0 is unlimited). `Validate` and `ValidateOne` refuse a negative limit. [Validation](#validation) states what the batch error keeps of that count |

### Validation

```go
// Validate a batch of instances for a given type
valid, err := validator.Validate(ctx, "Person", rawInstances)
if err != nil {
    // valid holds one slot per input, a zero entry for each refusal, when
    // the batch ran, and is nil when it did not
    return fmt.Errorf("validate: %w", err)
}
// Each entry is a validated instance

// Validate a single instance
one, err := validator.ValidateOne(ctx, "Person", rawInstance)
```

A batch call returns one entry per input instance when the batch ran — a record for a success, a zero entry for a failure — beside an error that holds every refusal, and a nil slice when it did not: a nil batch, an unknown type, an abstract or part type (one batch-wide issue, whatever the batch holds), or a cancellation, before the first row or on one. A diagnostic that belongs to a row carries exactly one `instance_index` detail, the index into the slice the caller passed; a batch-wide diagnostic carries none and is anchored on the batch's source at its root. A cancelled batch draws exactly one `E_CONTEXT_CANCELLED`, stamped with the row it stopped on; a cancellation before the first row is batch-wide, anchored on the batch's source at its root with no `instance_index`. The batch error's `Result` carries the truncation facts (`LimitReached`, `DroppedCount`) of each row that finished under a live context, so such a row is never reported as complete when it was capped. A row the cancellation stopped keeps its `E_INTERNAL` issues alone, with their counts exact, and the truncation facts of its other issues are lost.

**Paths name the input document.** A diagnostic's path, and a composed child's provenance path, address the token in the document the caller supplied: the input key as written (`$.age` for the property `age`, `$.Age` for an unknown key `Age`, `$.lines[0].qty` for a child under the input key `lines`), or the parent object for something absent. The details name the declared property or relation an issue is about (`property`, `relation`), and an unknown key's `field` detail holds the key as written. A child's provenance is the parent's, extended by that path; a parent without provenance yields children without.

**Composed nesting is bounded.** A root is depth 0 and its composed children depth 1; a child deeper than `instance.MaxComposedDepth` (32) draws `E_COMPOSITION_DEPTH_EXCEEDED`. The `.ys` reader refuses a document nested past the same number with `E_SNAPSHOT_DEPTH_EXCEEDED`, so a snapshot can carry every nesting the validator accepts.

**A refused instance's key.** `validator.PrimaryKeyOf(typeName, raw) (schema.TypeID, immutable.Key, bool)` returns the type and primary key `raw` would carry as a valid root instance, whether or not the validator accepts the rest of it: each key property is read, checked and coerced as `Validate` reads it, so the key equals the one `Validate` stores for an instance it accepts. It reports false when `typeName` names no type that can hold a root, or a key component is absent or refused by its constraint. The CLI's data commands read it to judge a document as a whole: an association whose target the document states but the validator refused is not reported as a missing target, and a key a refused instance shares with another is a duplicate.

> **Note:** Passing an unknown type name to `Validate` or `ValidateOne` returns an error holding `E_INSTANCE_TYPE_NOT_FOUND`, not a panic or unexpected state — for `Validate`, whatever the batch, a nil or empty one included.

Type names passed to the validator (`Validate`, `ValidateOne` and `PrimaryKeyOf`) are entry-schema-relative: bare names for entry-schema types, alias-qualified names (`common.Region`) for directly imported ones. Relation *targets*, by contrast, are resolved internally by the absolute identity completion records (`Relation.TargetID`), never by re-reading the declared target name against the entry schema — so associations and compositions declared on imported types, or inherited from cross-schema parents, validate against the true target type even when the entry schema does not know the declaring schema's aliases or shadows the target's bare name with a type of its own.

### Expected Instance Shape

Instance data is a top-level object keyed by type names whose values are arrays of instances:

```json
{
  "Person": [
    { "id": "550e8400-e29b-41d4-a716-446655440000", "name": "Alice", "age": 30 }
  ],
  "Car": [
    {
      "id": "660e8400-e29b-41d4-a716-446655440001",
      "vin": "ABC123",
      "owner": { "_target_id": "550e8400-e29b-41d4-a716-446655440000" }
    }
  ]
}
```

### Input Format

`RawInstance.Properties` is `map[string]any` of native Go values; marshaling a struct through JSON is one way to build it, not a requirement. Every input key — a property, a relation field, an edge property, a `_target_` foreign-key field — names its member exactly: a property by its declared name, a relation by its field name (its declared name in lower case), an edge property by its name, a foreign-key field by its `_target_` name. A key in any other case names no member. It draws `E_UNKNOWN_FIELD`, or `E_UNKNOWN_EDGE_FIELD` in an edge object, and the member it was meant for stays absent, which draws the absent member's own issue, such as `E_MISSING_REQUIRED`, `E_MISSING_FK_TARGET`, `E_PARTIAL_COMPOSITE_FK` or `E_UNRESOLVED_REQUIRED_COMPOSITION`. A `_target_`-prefixed key that is not one of the target's foreign-key fields is an unknown edge field.

### Schema-Aware Raw Instance Builder

`instance.BuilderFor(schema, typeName)` returns a `*SchemaBuilder` that constructs `RawInstance` values while enforcing schema shape at build time — unknown properties, unknown relations, edge shapes it cannot build (a composition, an edge property the association does not declare, an empty target key, a target key of the wrong arity), and a second target on a `(one)` association all surface from `Build()`:

```go
b, err := instance.BuilderFor(s, "Person")
if err != nil {
    return instance.RawInstance{}, err
}
raw, err := b.
    Property("id", "p1").
    Property("name", "Alice").
    EdgeTo("works_at", "c1").                     // "one" association, single PK
    EdgeTo("knows", "p2").                        // "many" association
    EdgeTo("part_of", "publisher-1", "book-99").  // composite PK (variadic)
    EdgeWith("member_of",                         // an edge with properties
        map[string]any{"since": "2024-01-01T00:00:00Z"}, "g1").
    Build()
```

The builder covers properties and association edges. `EdgeWith` writes an
edge's properties beside its target key; each key must name an edge property
the association declares, by its declared spelling, and the validator judges
the values and reports a required edge property left out, as it does for raw
data. `EdgeTo` is `EdgeWith` with no properties.

The builder does not construct composed children. `EdgeTo` on a composition is refused with `E_EDGE_SHAPE_MISMATCH`. A type with a **required** composition therefore builds clean here and fails `ValidateOne` with `E_UNRESOLVED_REQUIRED_COMPOSITION`; construct those instances from raw data.

#### Methods

| Method | Purpose |
| ------ | ------- |
| `BuilderFor(s, typeName)` | Construct a builder bound to a schema type. Refuses an unknown name or an abstract type with the error `ValidateOne` returns for it, and panics on a zero schema. |
| `Property(name, value)` | Set a property value. An unknown name is an issue of Build's error. |
| `EdgeTo(name, targetKey...)` | Add an edge target on an association, with no edge properties. Variadic key supports composite PKs. |
| `EdgeWith(name, props, targetKey...)` | Add an edge target on an association with the edge's properties. An undeclared edge property is an issue of Build's error; the builder copies `props`. |
| `Build()` | Produce the `RawInstance`. Its property map and each edge object are copies. Returns a `*diag.ResultError` holding one issue for each fault of every call when there is one. |

Each message leads with the file and line of the call that made the fault and the bound type: `/src/load.go:42: Person: unknown field "nme"`. An edge of a `(many)` association stands at the index of its call among that association's calls.

| Fault | Code |
| ----- | ---- |
| A name the type does not declare, or declares as the other kind (`"works_at" is a relation, not a property`) | `E_UNKNOWN_FIELD` |
| An undeclared edge property, a `_target_` key among them | `E_UNKNOWN_EDGE_FIELD` |
| An empty target key | `E_MISSING_FK_TARGET` |
| A target key with too few components | `E_PARTIAL_COMPOSITE_FK` |
| An edge on a composition | `E_EDGE_SHAPE_MISMATCH` |
| A target key with too many components | `E_EDGE_SHAPE_MISMATCH` |
| A second or later target on a `(one)` association, at each such call | `E_EDGE_SHAPE_MISMATCH` |

`SchemaBuilder` is NOT concurrent-safe; construct one per goroutine. The bound `schema.Schema` remains safe to share across many concurrent builders.

The shape portion of `ValidateOne` — property, relation and edge-property names, and association cardinality — is guaranteed to pass on the output of a successful `Build`. Compositions are not covered: the builder cannot produce one. Every check outside that shape portion still runs at `ValidateOne` time, value-level validation and a target key a `(many)` relation names twice among them. Whether an association's target exists is the graph's question, never the validator's: `graph.Check` reports a missing target under a required association, and `Snapshot.Unresolved` holds the record of one under any association.

## Graph Construction

The `graph` package builds an in-memory graph from validated instances.

### Graph Operations

```go
g := graph.New(schema)

// Add validated instances
if err := g.Add(ctx, validInstance); err != nil {
    // The record was refused; see "What Add checks" below
}

// Check required associations and each grown root's invariants
err := g.Check(ctx)

// Get a point-in-time snapshot
snap := g.Snapshot()
for _, typeID := range snap.Types() {
    for inst := range snap.InstancesOf(typeID) {
        // Process instances
    }
}
```

**Type resolution.** No lookup in this package takes a rendered type name: a lookup takes the identity, and a name is its rendering for output. `Add` judges an instance by the schema object that validated it: the instance holds its `schema.Type` (`ValidInstance.Type()`), and `Add` compares that handle with the one `Schema.TypeByID` returns for its identity. A mismatch panics, as each programmer error the package doc's Error Handling section lists does: the type is outside the graph's import closure, or another load validated the instance. One text loaded twice is two loads, so an instance crossed between them panics whether or not the texts differ. A load holds one handle per type however many import paths reach it, so a validator over any member of a closure serves a graph over any schema of that load whose own closure holds the type. Past that check, a root's type is any type of the closure that can hold a root — concrete, not a part, and keyed — one the schema reaches only through an intermediate import included. The graph holds it by identity, so it stays apart from an entry type of its name. `snapshot.Unmarshal` and `snapshot.Verify` apply the same root rule to every type a snapshot *denotes* — `Snapshot.Types`, whether or not the type holds instances. A composed child reaches the whole import closure too: its type comes from a relation the schema already resolved, so a schema where an imported type composes a part type from a further import loads, validates and builds.

**What `Add` checks.** `Add` checks the instance's load and its root type, then assembles the tree to install and commits it under the graph's lock. It checks no structure below the root type: the validator of the same load already judged the property names, the names, property names, multiplicities and target keys of a root's edges, and every slot and child of its composition tree at any depth. A refused record installs nothing: no instance, no child and no edge, and the call's error holds its issue. A key a held instance states is such a refusal, and the one that changes the graph: `Add` returns `E_DUPLICATE_PK` and appends a `Duplicate` record of the refused instance (`Snapshot.Duplicates`). Each issue about an instance stands at that instance's provenance, and a duplicate's related location ("first declared here") is the held instance's.

`Add` panics on a nil receiver or context, a zero instance, and an instance whose type handle fails the check above: another load's, or one outside the graph's import closure. It raises `E_GRAPH_MISSING_PK` and `E_GRAPH_INVALID_COMPOSITION` (a keyless or a keyed part read out of `ValidInstance.Composed` and added as a root), `E_DUPLICATE_PK`, and `E_CONTEXT_CANCELLED`. `E_GRAPH_UNKNOWN_RELATION`, `E_UNKNOWN_FIELD`, `E_UNKNOWN_EDGE_FIELD`, `E_DUPLICATE_COMPOSED_PK` and `E_DUPLICATE_EDGE` have no route through `Add`: the validator or the schema load refuses those shapes first. The `.ys` reader raises `E_GRAPH_UNKNOWN_RELATION` and `E_DUPLICATE_COMPOSED_PK`, and refuses the other shapes as `E_SNAPSHOT_MALFORMED`. A validator defect reaches the graph, because `Add` does not judge the record again; `snapshot.WithRevalidation` runs a validator over a document's roots when it loads. See the package doc's Error Handling section for the full per-method list.

### Batch Assembly

A pipeline validates each record with an `instance.Validator` and adds what the validator returns to a `Graph`: validate → add → check → snapshot. Both are safe for concurrent use, so one validator and one graph serve every goroutine, each call taking its own context:

```go
v := instance.NewValidator(s)
g := graph.New(s)

for i, rec := range records {
    valid, err := v.ValidateOne(ctx, "TypeName", buildRawInstance(rec))
    if err != nil {
        return fmt.Errorf("record %d: validate: %w", i, err)
    }
    if err := g.Add(ctx, valid); err != nil {
        return fmt.Errorf("record %d: add: %w", i, err)
    }
}

if err := g.Check(ctx); err != nil {
    return fmt.Errorf("batch: %w", err)
}
snap := g.Snapshot()
// snapshot.Marshal(ctx, snap) gives the bytes snapshot.WriteFile writes.
```

**Error shapes.** Each call returns its own error, a `*diag.ResultError` holding that call's failures. A `fmt.Errorf` tag names the caller's record, and `errors.AsType` and `errors.Is` read the failure through it (see [Logging a Failure](#logging-a-failure)). `Add` and `AddOrMerge` panic on a zero instance, which a validation with no error never returns.

**What `Check` and the snapshot report.** `Check` reports each required association left unresolved, each failure a root `AddOrMerge` grew draws when a validator judges it whole (below), and a cancelled context, and nothing else. It accumulates nothing, which is what makes it idempotent. The graph keeps no diagnostics and a `Snapshot` holds none: each refusal is in the error of the `Add` or `AddOrMerge` that drew it, so a caller that needs a record of every refusal keeps those errors. A clean `Check` means the completeness check passed and every grown root whose type carries an invariant passed its validator, not that every record was added. `Duplicates` and `Unresolved` are the persistent structural records.

**Merging a duplicate key.** `g.AddOrMerge(ctx, valid)` adds `valid` as `Add` does, and returns `(merged bool, err error)`, `merged` false whenever `err` is not nil, so a caller counts its merges without racing other workers. When the graph already holds a root of `valid`'s type at its primary key, it merges instead of refusing: `valid`'s association records install on the held root, and `valid`'s properties and provenance are dropped, so the held root's stand. A merge records no `Duplicate` and raises no error. A target the held root already names under that association adds nothing. A merge that would give a `(one)` association a second target is refused whole, before anything installs, with an `E_GRAPH_CARDINALITY` for each such association. A `valid` carrying composed children is refused as `Add` refuses a duplicate: `E_DUPLICATE_PK`, and a `Duplicate` record of it. **The commit rule.** `AddOrMerge`, as `Add` does, decides every refusal before it installs anything, the duplicate and cardinality refusals under the graph's lock, so a refused call installs no instance, child or edge. A duplicate-key refusal appends its `Duplicate` record, and a merge refused for cardinality records nothing. The merge is decided and installed under the graph's lock, so N workers adding listings of one key to one graph keep every listing's edges. It is for a source that lists one record under several parents, each listing naming its own association targets; the graph package doc's "Merge on a Duplicate Key" section states every rule. A merge adds no instance. `AddOrMerge` panics as `Add` does, and its panics and its cancellation message name `graph.AddOrMerge`. **A grown root's invariants.** A validator judges each listing alone, so merges can grow a root past an invariant no listing breaks: two listings of one vendor each pass `VENDORS -> Len <= 1`, and the root holds two. `Check` judges each root a merge grew whose type declares an invariant: it rebuilds the root's held form as `snapshot.WithRevalidation` does, so the graph and the document it writes draw one verdict, and returns each failure, such as `E_INVARIANT_FAIL`, with a message that names the root (`merged root Vendor[["v1"]]: …`). An issue about the root's own property or invariant carries the root's `type` and `pk`. One about a composed child carries the child's `type`, and one about an edge or a missing required composition carries neither. `snapshot.WithRevalidation` states them the same way, under `revalidation of`. A lower bound needs no such check, since the validator refuses a listing under it. The `Values` attestation does not wait for `Check`: a caller that never calls it writes a grown root under `Values` true.

**Resuming from a prior snapshot.** Consumers that persist a batch and continue it on a later run seed a graph from the loaded snapshot with `graph.NewFromSnapshot` (see [Seeding from a Snapshot](#seeding-from-a-snapshot)) and add only the outstanding records:

```go
snap, err := snapshot.Unmarshal(ctx, data, s) // prior batch's .ys
if err != nil { /* handle */ }

g := graph.NewFromSnapshot(snap)
for _, valid := range outstanding { // e.g. resume-by-set-difference, validated as above
    if err := g.Add(ctx, valid); err != nil { /* handle */ }
}
err = g.Check(ctx)
```

New adds interact with the seeded state as if it had been assembled in the same batch: they resolve previously-unresolved edges imported from the seed, forward references resolve against seeded instances, a `(type, primary key)` collision with a seeded instance is rejected as `E_DUPLICATE_PK` by `Add`, and merged or refused by `AddOrMerge`, and `Check`'s completeness check covers the union — a required association imported from the seed and still unresolved draws `E_UNRESOLVED_REQUIRED` in its error. `Check` judges the invariants only of a root a merge in this graph grew: a seeded root stands on the seed's claim, including one an earlier graph's merge grew, until a merge in this graph grows it, and `snapshot.WithRevalidation` is what judges a loaded document's roots.

**Test fixtures.** `snapshot/snapshottest` is the shared round-trip vocabulary for snapshot tests: `BuildSnapshot(tb, s, instances...)` constructs a snapshot from instances an `instance.Validator` validated over `s` itself, `AssertRoundTrip(tb, snap, opts...)` pins Marshal→Unmarshal structural equivalence against the snapshot's own schema, `AssertDeterministic(tb, snap, opts...)` pins byte-stable marshaling, and `DiffSnapshots(tb, want, got)` is the underlying go-cmp comparison — recursive over composition trees (duplicates included, with each record's conflict), provenance-presence-aware, and exact on every numeric property's dynamic type: every constructor stores a number a finite `float64` holds at a Float as a `float64` ([Values](#values)), so an `int64`/`float64` mismatch is a real defect, not a wire artifact.

### Seeding from a Snapshot

A new mutable `Graph` can be seeded from an existing `Snapshot`, enabling incremental graph building on top of persisted or previously-constructed state:

```go
// Create a graph pre-populated with an existing snapshot's data
g := graph.NewFromSnapshot(existingSnap)

// New instances can be added on top of the imported data
err := g.Add(ctx, newInstance)

// Edges referencing imported instances resolve automatically
snap := g.Snapshot()
```

`NewFromSnapshot` binds the graph to the snapshot's own schema and imports its instances, edges, unresolved records and duplicates as they stand: every constructor of a `Snapshot` holds it to the graph package doc's "Structural facts" under that schema, so the import refuses nothing and rewrites nothing. It panics on a zero `Snapshot`. Subsequent `Add` calls may resolve previously-unresolved edges if they supply the missing targets, and take instances a validator of the snapshot's schema load built.

To resume a batch on a seeded graph, see [Batch Assembly](#batch-assembly).

### Snapshot Methods

The `Snapshot` type provides read access to graph state, and no method of it changes it:

| Method | Description |
| ------ | ----------- |
| `Schema()` | The schema used for validation |
| `Types()` | The type identities the snapshot denotes (`[]schema.TypeID`, sorted by schema name, then type name) |
| `InstancesOf(typeID)` | Iterator over the instances of a type (sorted by primary key) |
| `Instances()` | Iterator over all **root** instances in deterministic order. Composed children are not yielded — walk `Instance.ComposedRelations` and `Instance.Composed` for the subtree |
| `InstanceByKey(typeID, key)` | O(1) lookup by type identity and primary key. The key is a `FormatKey` string, tried as spelled, then with each Timestamp, Date or UUID component canonicalized under the type's key constraints. One instant at two offsets is two addresses |
| `Edges()` | Iterator over all resolved edges (sorted) |
| `EdgesFrom(inst)` | Iterator over the outgoing edges of a specific instance |
| `Duplicates()` | Iterator over the duplicate primary key records (sorted), read through `Instance()` and `Conflict()` |
| `Unresolved()` | Iterator over the unresolved edge records (sorted), read through `Source()`, `Relation()`, `TargetType()`, `TargetKey()`, `Required()`, `Reason()`, `Property(name)` and `Properties()` |
| `Attestation()` | The validity claim the snapshot carries: `Values` (every root and composed child validator-built, at least one instance; a root `AddOrMerge` grew counts whether or not `Check` judged it) and `Associations` (no `Required` unresolved record). A loaded snapshot carries the header's claim verbatim |

### Thread Safety

- `Graph` is safe for concurrent `Add` and `AddOrMerge` calls
- `Snapshot` values have no method that changes them and are safe for concurrent reads. A record is a handle, so no caller holds its address
- Every collection a `Snapshot` method returns is deterministically sorted, save the ties the graph package doc's Ordering Guarantees name. `Instance.Composed` keeps the order the children were added in

### Ordering Guarantees

- `Schema.Types()` and `Schema.DataTypes()`: Declaration order. v0.21.1 yielded name order, so a consumer that writes generated output from either sorts it first.
- `Snapshot.Types()`: By schema name, then type name. v0.21.1 sorted by the `TypeID`'s `String`, which holds the source path, so its order moved when one schema text was loaded from another directory.
- `Snapshot.InstancesOf()`: Lexicographic by primary key
- `Snapshot.Edges()`: Lexicographic tuple (sourceType, sourceKey, relation, targetType, targetKey); no two edges tie, since a graph holds one edge per source, association and target
- `Snapshot.Duplicates()`: Lexicographic by (type, primary key), then the rejected instance's properties, and finally its provenance
- `Snapshot.Unresolved()`: Lexicographic by (sourceType, sourceKey, relation, targetType, targetKey); no two records tie, since a graph holds one record per source, association and target

Every arm that names a type compares the declaring schema's name, then the type name, so no `Snapshot` order and no byte `snapshot.Marshal` writes depends on where the schema files were loaded from.

Types are identified by `schema.TypeID`, never by name. A name is a rendering of an identity by `schema.TagForm`: bare for a local type, alias-qualified for a directly imported one, and `schema#Name` for a type the schema reaches only through an intermediate import, where `schema` is the declaring schema's name. Within one load each rendering denotes one type, since a load refuses two schemas of one name; `Schema.ResolveTypeName` resolves the first two forms alone. Use `schema.TagForm(snap.Schema(), id)` where a name is wanted for output.

### Key Formatting and Parsing

A primary key is carried as a canonical JSON array string — the form `immutable.Key.String` produces and `Snapshot.InstanceByKey` takes. The graph tries an address it receives as spelled, then with each Timestamp, Date or UUID component canonicalized under the type's key constraints, so `FormatKey` over a string its constraint accepts addresses the key that string canonicalizes to. One instant at two offsets is two addresses.

| Function | Description |
| -------- | ----------- |
| `FormatKey(values...)` | Render key components as a canonical JSON array string |
| `ParseKey(s)` | Decode a `FormatKey` string into `[]any` components |

```go
key := graph.FormatKey("us", int64(12345)) // `["us",12345]`
inst, ok := snap.InstanceByKey(typeID, key)

values, err := graph.ParseKey(key)         // []any{"us", int64(12345)}
```

`ParseKey` returns `string`, `int64`, `float64`, `bool` and `nil` components, and reads a number by the rule in [Values](#values): an integer literal is `int64`, and a literal carrying `.`, `e` or `E` is `float64`, whole or not. An integer literal no `int64` holds, and a literal no finite `float64` holds, is an error naming the component's index: an integer literal past the `int64` range is one, which `FormatKey` writes for an unsigned integer above `math.MaxInt64`, a `json.Number` that spells one and a whole `float64` or `float32` of magnitude 2^63 to below 1e21, and a literal such as `1e999`. So is a component that is itself an array or object: `FormatKey`'s domain is scalars.

The round trip holds in both directions over those types, a string that is not valid UTF-8 aside (`FormatKey` writes each invalid byte as U+FFFD), with three documented carve-outs — `FormatKey` over a `float64(5)` component renders `[5]` and `ParseKey` reads it back as `int64(5)`; over a `float64` negative zero it renders `[-0]`, read back as `int64(0)` and rendered `[0]`; and over a whole `float64` of magnitude 2^63 to below 1e21 it renders an integer literal past `int64`, which `ParseKey` refuses. No stored key holds the invalid string or any of these numbers: a primary key is a String, UUID, Date or Timestamp. The `.ys` reader refuses a key literal that does not read back as written, such as `5.0` or `-0`.

A composed child has no address of its own. A part instance is identified
through its parent composition, so this package mints no address for one; an
exporter that must give each part node a separate identity derives it, and
`neo4j` is the only one that does — see its `_composed_key` property in
[Neo4j Write Path and Diff](#neo4j-write-path-and-diff).

## Import Closure & Type Lookup

Two `Schema` accessors expose the import closure — the schema plus every transitively imported schema — without callers hand-rolling the walk:

```go
// The schema itself, followed by every transitively imported schema:
// a breadth-first walk over each schema's imports in declaration order,
// deduplicated by SourceID (a diamond import appears once, at its
// first-reached position). Deterministic.
for sc := range s.Closure() {
    fmt.Println(sc.Name())
}

// Resolve an absolute type identity (schema.TypeID) anywhere in the closure —
// the identities completion records on relations (Relation.TargetID) and
// types (Type.ID). No local names or import aliases are involved.
if target, ok := s.TypeByID(rel.TargetID()); ok {
    fmt.Println(target.Name())
}
```

`TypeByID` returns `ok == false` for a zero or unknown `TypeID`. Both accessors compute the closure lazily on first use and cache it; like all `Schema` accessors they are safe for concurrent use. The generators (`schema/gogen`, `schema/markdown`) drive their emission walks off `Closure()`, and the instance layer resolves relation targets through `TypeByID`.

## Schema Identity

The `schema` package provides a content-based hashing function for structural compatibility checks:

```go
hash := schema.StructuralHash(s) // returns "sha256:<hex>"
```

`StructuralHash` computes a deterministic hash over the rules that decide what instance data is valid, across the schema's whole import closure (`Schema.Closure()`). For every member schema — the entry schema and each schema it imports, directly or transitively — the input covers **the member's schema name**, its types (properties with constraints and modifiers, the primary key with its properties in key order, associations with targets — each target carrying the name of the closure member that owns it — multiplicities and edge properties, compositions, each supertype by its type name, **invariant expressions**, and the **`abstract` and `part` markers**) and its data types. Two schemas that hash the same agree on every one of those rules everywhere in their closures. The converse does not hold: a hash can also move on a change to an imported schema this schema never references, because closure membership is part of the identity.

Each member is framed under its schema name — renaming any member's `schema "X"` declaration changes the hash even when every declaration is identical — the entry schema first and the remaining members ordered by name, so the order imports are declared in does not enter the digest. An invariant's *name* is not hashed at all; it is the failure message. Invariant expressions hash order-independently per type — the blobs are sorted by their serialized bytes, so a duplicate expression is not folded away — while the operands inside one expression hash in declared order, because operand order is semantic. A primary key hashes its properties in key order, as `Type.PrimaryKeys` yields them: an instance reads a composite key as a list, so the order decides which data is valid.

**Excluded, deliberately:** annotations, which drive downstream store DDL and the write path's update and never reject data; source paths — a member frame carries the declared schema name, never its source, so `embedded://` and disk loads of one schema text agree; and documentation, source spans, and every derived index or cache.

**Also outside the digest:**

- **The entry schema's name surface** — its direct import set and its import aliases. One member set under two import graphs or two aliases hashes the same, though a type name one of them resolves, such as `lb.T`, can miss under the other. A snapshot names a type by its declaring schema's name and its own, so `snapshot` resolves it through the member set alone.
- **Which member owns a supertype, and which data type a property names.** A supertype hashes by its type name, and the subtype hashes the members it inherits. A property hashes its resolved constraint and never a data type's name. The member that declares a supertype or a data type hashes it in its own frame. So `K extends a.Base` and `K extends b.Base` hash the same when `a` and `b` declare `Base` alike, and a property typed `a.Code`, one typed `b.Code` and one typed `String[3, 3]` hash the same when each `Code` is `String[3, 3]`. Instance validity agrees in each case.

So a test that compares a generated package's `SchemaHash` constant with `StructuralHash` cannot see stale generated code after any change the digest leaves out: the code embeds the schema sources and their documentation comments. After a change to the name surface, a supertype's owner or a property's data type, a field's Go type or a graph field can differ too. Regenerate the code whenever a schema source changes.

The hash is used by the `snapshot` package to verify that a persisted snapshot is compatible with the schema provided at load time. `StructuralHashVersion` (currently `4`) identifies the hashing algorithm version; v0.15.0 raised it from `1` when invariants and the `abstract` / `part` markers joined the input, v0.17.0 raised it to `3` when the input widened from the entry schema's own declarations to its whole import closure, and version 4 raised it again when a relation target became the pair (owning schema name, type name). A hash can also move within a version: under version 4 a composite key is now hashed in key order, a negative number in an invariant as a signed literal, and a bound at its domain's edge, such as the `0` of `String[0, 10]`, as no bound, so a snapshot v0.21 wrote for a schema with a composite key declared out of name order, with such a number or with such a bound draws `E_SNAPSHOT_INCOMPATIBLE_SCHEMA`.

## Snapshot Persistence

The `snapshot` package serializes and deserializes `graph.Snapshot` values to and from the yammm snapshot persistence format (`.ys`).

### File Format

The `.ys` format is JSON-based and preserves structural fidelity: instances with properties, primary keys, edges, compositions, provenance, duplicates, and unresolved edge records all survive a `Marshal`/`Unmarshal` round-trip, with two qualifications. Provenance survives as source name and path only: a loaded instance's `Provenance().Span()` is zero. The wire carries a number's value, not its width, for a value a validator admits. `Unmarshal` reads each number by the rule in [Values](#values) at the kind its position declares: at a `Float` or a `Vector` element a number literal is its nearest `float64`, an integer past `int64` included, and elsewhere an integer literal an `int64` holds is an `int64`, a float literal a `float64` and an integer literal past `int64` the `json.Number` its text spells. A literal no finite `float64` holds (`1e400`) is the `json.Number` at any position. `Marshal` writes each `json.Number` back unchanged. A snapshot holds what a validator stored or the reader read, and the wire carries each as itself, so `Marshal` refuses no value a snapshot holds. It returns nil bytes with Error `E_SNAPSHOT_MALFORMED` for a provenance source name or path that is not valid UTF-8. Fatal `E_INTERNAL` marks only a broken invariant of the snapshot itself.

The format includes:

- A **version** field for format evolution (current value: `4`, the only readable version; see [Wire Format Versions](#wire-format-versions))
- A **schema structural hash** for compatibility verification (see [Schema Identity](#schema-identity))
- An **integrity hash** (SHA-256 over the whole document, header included) for corruption detection
- A **features array**, which this version writes empty and refuses any entry of

### Functions

```go
// Serialize a snapshot to .ys bytes (deterministic by default)
data, err := snapshot.Marshal(ctx, snap, marshalOpts...)

// Deserialize .ys bytes back to a snapshot (verifies schema compatibility)
snap, err := snapshot.Unmarshal(ctx, data, schema, loadOpts...)

// Validate a .ys file without materializing a snapshot
// Peak memory scales with document size: the instances section is decoded first
err := snapshot.Verify(ctx, data, schema, loadOpts...)

// Read the header and a summary of the body without full deserialization
// Cost and peak memory scale with file size: the instance sections are decoded
info, err := snapshot.Stat(ctx, data)

// Read the header and the types table only, from any io.Reader — skips the
// instance body and the integrity check. Reads at most snapshot.MaxHeaderSize
// (16 MiB) bytes from the reader.
header, err := snapshot.ReadHeader(ctx, r)

// Write .ys bytes atomically to disk — tmp+fsync+rename. Consumers
// needing crash-safe persistence should use this instead of os.WriteFile.
if err := snapshot.WriteFile(path, data); err != nil { /* ... */ }
```

A document a call refuses returns a `*diag.ResultError` holding its failures. `Stat` returns its `Info` beside that error when the document decodes and only its body breaks a structural check, and every other call returns no value beside it. The package has one `Option` type: `Marshal` takes the [Marshal Options](#marshal-options), `Unmarshal` and `Verify` the [Load Options](#load-options), and `UpdateMetadata` `WithIntegrityCheck` alone. A call refuses any other option with an error, with no diagnostic code, that names the option and the call.

`Unmarshal`, `Verify`, `Stat` and `UpdateMetadata` refuse with `E_SNAPSHOT_MALFORMED` a document holding a string of invalid UTF-8 or a surrogate escape that is half of no pair (`\ud800`), raw or escaped, at any position: `encoding/json` would silently read either as U+FFFD. `ReadHeader` and `ScanDir` read up to the end of the `types` table and hold what they read to the same rule. The four whole-document surfaces hold a document to this rule, and to its outer shape and member names, before they read its header, so such a document draws `E_SNAPSHOT_MALFORMED` whatever version it states. `ReadHeader` and `ScanDir` judge the version first.

`Unmarshal` refuses a document that breaks a fact of the graph package doc's "Structural facts", whatever the options say; `Verify` runs the same checks, and `Stat`, which reads no schema, runs those that need none. It does not re-validate instance data by default. The header's attestation is the writer's claim, not a proof — anyone can recompute the integrity hash, so any process can write a document whose instances never earned it, and a `.ys` can hold values outside their constraints and invariant violations. Pass `WithRevalidation` to run each root the reader walks and the structural checks left whole — no check refused its type, its tree, its edges, its unresolved records, or its required and `(one)` associations, no record whose types-table row the reader refused could be its, and no other root the reader walks stands at its address, the reader walking no root of an instances entry that repeats a types-table row or names none; an edge that names no root does not stop it, unless it stands beside another record under a `(one)` association, and the validator judges no edge's target key, which the root at that address, the refusal of a unit there or the edge's reference issue judges, nor the target key of a `target_missing` record whose target a refused unit stands at or states, the unit's refusal standing for it; a listing that repeats a target no sound root holds alone is left out of the run, the target's own issue standing for the repeat — with its composed children, edges and `target_missing` records, back through the real validator. `Unmarshal` always performs structural validation of the `.ys` format itself and verifies schema compatibility using `schema.StructuralHash`.

`ReadHeader` intentionally skips integrity verification — the returned `Header.IntegrityHash` is the stored value, not a verification result. Use `Verify` when the document's hash must be confirmed. It consults no schema; dispatch callers use the `Header.SchemaHashMatches(s)` helper (see [SchemaHashMatches — dispatch-site cross-check](#schemahashmatches--dispatch-site-cross-check) below) to compare the stored schema hash against a loaded `schema.Schema`.

### Marshal Options

`Marshal` alone takes these.

| Option | Description |
| ------ | ----------- |
| `WithIndent` | Indentation string of JSON white space (`""` for compact, `"\t"` for tabs) |
| `WithCreatedAt` | Set `created_at`, written as `t.Format(time.RFC3339Nano)` in the time's own offset (omitted by default for determinism; a zero time writes none). A time with no RFC 3339 form, such as a year past 9999, is refused |
| `WithMetadata` | User-provided key-value annotations, each key and value valid UTF-8 |

### Load Options

`Unmarshal` and `Verify` take these, and `UpdateMetadata` takes `WithIntegrityCheck`.

| Option | Description |
| ------ | ----------- |
| `WithIssueLimit` | Maximum failures the error of `Unmarshal` and `Verify` stores (default 100, the cap `schema.Load` holds; 0 for unlimited). The limit never ends the walk, so a completed walk's `DroppedCount` is exact. A warning takes no cap |
| `WithIntegrityCheck` | Whether the integrity hash is verified (default `true`); `false` skips it for debugging hand-edited files, and `UpdateMetadata` then seals under a new hash any body whose shape and text it accepts |
| `WithRevalidation` | Run each root the reader walks and the structural checks left whole (no check refused its type, its tree, its edges, its unresolved records, or its required and `(one)` associations, no record whose types-table row the reader refused could be its, and no other root the reader walks stands at its address; an edge that names no root does not stop it, unless it stands beside another record under a `(one)` association; no edge draws an issue for its target key, which the root at that address, the refusal of a unit there or the edge's reference issue judges, nor does a `target_missing` record whose target a refused unit stands at or states; a listing that repeats a target no sound root holds alone is left out of the run, the target's own issue standing for the repeat) — composed children, edges, `target_missing` records and invariants included — back through `instance.Validator`, reporting its findings about the data at the given severity (a cancellation or an `E_INTERNAL` keeps its own); `Error` refuses the load, below failure severity each finding goes to `WithWarnings`. An unresolved record no check refused, under an association the schema declares required, draws `W_SNAPSHOT_UNRESOLVED_REQUIRED` |
| `WithWarnings(fn)` | Receive each Warning, Info and Hint the read draws, which only `WithRevalidation` below failure severity produces: a row's findings when its run ends, on the calling goroutine and before the call returns. None is in the error, and none is capped |

### Snapshot Info

`Stat` returns an `Info`, which embeds the `Header` that `ReadHeader` returns:

```go
type Header struct {
    Version             int
    SchemaName          string
    SchemaHash          string
    SchemaHashAlgorithm int
    IntegrityHash       string            // as stored, not a verification result
    CreatedAt           time.Time         // zero when the header states none
    Metadata            map[string]string // user-provided annotations, nil if absent

    // Types holds one entry per types-table row.
    Types []TypeRef

    // The header's validity claim, nil for a document that states none, as Marshal writes one of a snapshot that holds none.
    Attestation *graph.Attestation
}

type Info struct {
    Header

    // InstanceCounts holds one entry per type an instances group names whose
    // row resolves, the number of its root instances. No count holds a composed child.
    InstanceCounts  map[TypeRef]int
    TotalInstances  int
    TotalEdges      int
    DuplicateCount  int
    UnresolvedCount int

    IntegrityStatus IntegrityStatus // IntegrityOK or IntegrityMismatch
}
```

`IntegrityStatus` is a `uint8` kind whose zero value names no status; `String` returns `"ok"` or `"mismatch"`, and `IntegrityStatus(n)` for any other value, the zero among them. A header that holds no hash is a mismatch. Neither struct carries a file size: a size is not knowable from the reader `ReadHeader` takes, and `ScanEntry.FileSize` carries the size on disk for a scanned file.

`snapshot.TypeRef{Schema, Name string}` is the schema-less display surface: `Stat` and `ReadHeader` run without an import closure to resolve against, so each type is reported as the identity the document states, its declaring schema's name and its own, and two same-named types in different schemas stay distinct — both in `Types` and as `InstanceCounts` keys. `TypeRef` is comparable, and its `String()` and `MarshalText()` render `schema#name`. The `#` keeps that display form visibly distinct from `schema.TypeID.String()`'s `path:name`, which names a source path. The types table and the instance groups sort by schema name, then type name; the diagnostics section keeps `Snapshot.Duplicates` and `Snapshot.Unresolved` order, which compares types the same way.

`TypeRef` renders and does not parse. It carries no `UnmarshalText`, so `Info` and `Header` serialize one way, and nothing reads them back. `yammm snapshot info --json` does not write these structs: it owns its wire shape and emits snake_case keys, carrying each `TypeRef` through as the same `schema#name` string. This is a decision, not a gap — the surfaces are a report projection, the in-process way to scan many documents is `ScanDir`, which hands back `Header` values directly, and `schema#name` is injective over the values yammm produces, whose schema and type names hold no `#`, but not over an arbitrary `TypeRef`. Adding `UnmarshalText` is additive and stays available if a consumer needs it.

### Header Reads

For dispatch-style workloads that classify many `.ys` files by header metadata alone — lifecycle state, schema-hash comparison, `CreatedAt` inspection — `ReadHeader` reads the `Header` from any `io.Reader`.

`ReadHeader` reads at most `snapshot.MaxHeaderSize = 16 * 1024 * 1024` bytes (16 MiB — headroom for consumers that carry large work-set arrays in header metadata). Larger headers are rejected with an Error-severity `E_SNAPSHOT_MALFORMED` issue whose message begins `header exceeded MaxHeaderSize` — distinguished from generic JSON-parse failures so operators can diagnose the cause. A header cut short (`io.EOF` or `io.ErrUnexpectedEOF` from the reader, or an error wrapping either) surfaces as `E_SNAPSHOT_MALFORMED`, and another reader error that stops the header's decode as a Fatal `E_SNAPSHOT_IO` carrying the first such error as a detail, rather than as a bare error return. A reader error after the types table decodes is not read. Context cancellation is checked once at function entry; individual `Read` calls on the passed reader are not cancellable mid-read. `ReadHeader` stops at the `types` table, so it checks neither the document's outer shape nor its member names beyond refusing a top level that is no JSON object, a first section other than the header and a missing types section; `Unmarshal` and `Verify` hold a whole document to both.

#### SchemaHashMatches — dispatch-site cross-check

`ReadHeader` consults no schema, so it does not verify that the stored schema hash matches the caller's loaded schema. `Header.SchemaHashMatches(s schema.Schema) bool` performs that comparison at the dispatch site:

```go
header, err := snapshot.ReadHeader(ctx, r)
if err != nil {
    return err
}
if !header.SchemaHashMatches(s) {
    // stale-schema path: the .ys was produced under a different
    // schema version.
    return errStaleSchema
}
```

`SchemaHashMatches` returns `false` without panicking when the receiver is nil, the schema is zero, the header's `SchemaHash` is empty, the header's `SchemaHashAlgorithm` does not match `schema.StructuralHashVersion`, or `schema.StructuralHash(s)` returns an empty string. Dispatch callers treat `false` as "unknown or incompatible schema, do not proceed" rather than silently continuing.

### Atomic Writing

`snapshot.WriteFile` persists bytes to a path using the `tmp+fsync+rename` protocol — the crash-safe write primitive a consumer uses to turn `Marshal` output into a durable `.ys` file:

```go
func WriteFile(path string, data []byte) error

const TmpSuffix = ".tmp"
```

The payload is first written to a staging file of its own beside the file it replaces, `fsync`'d, closed, and then renamed into place. The staging name is the replaced file's stem, a random token, its extension and `snapshot.TmpSuffix` — `snap.12345.ys.tmp` for `snap.ys`, and through a symbolic link the replaced file is the one the link names — so concurrent writers of one path never share a staging file. The rename is the atomic commit point: either the new file takes over (rename succeeded) or the previous file is left untouched (any earlier step failed). With concurrent writers, each rename commits one writer's bytes whole and the last one wins. On any intermediate failure, `WriteFile` removes its own staging file and returns an error wrapped with the failing step (`create temp`, `write temp`, `sync temp`, `close temp`, or `rename temp to final`). It never removes a staging file it did not create.

**Which file is written.** `WriteFile` evaluates a `..` in `path` on its text first, as the schema loader evaluates it: `path` is cleaned, so a `..` cancels the element before it rather than following a symbolic link, and `dir/link/../snap.ys` writes `dir/snap.ys`; a relative `path` that climbs out of the working directory is made absolute from it as `filepath.Abs` spells it, the directory the loader climbs from. The cleaning keeps a `path` that ends in a separator or a `.` element naming a directory, as a Unix kernel reads it, so no file is written there. When its last element is a file, sits under one, or does not exist in an existing directory, `WriteFile` refuses it before staging, on every host, with an error matching `syscall.ENOTDIR` and tagged `resolve target`, so `snap.ys/` writes no file. At or under a cycle of links it is refused as a cycle is, below; under a directory that does not exist, or when its stat fails otherwise, it is refused with the host's own error, and an existing directory is refused with an error matching `syscall.EISDIR` at `create temp`; spelled without the separator, it is refused at `rename temp to final`, with the error the host gives a file renamed over a directory. A symbolic link at `path` is then followed, as a chain the kernel follows, and survives: the file it names is written, and a dangling link creates that file. The same rule judges each link target in directory form, at the file the kernel reaches through it. A link's target is read as the kernel reads it — on Unix a `..` in the target takes the parent of the directory reached on disk, on Windows it is evaluated on the text — and the staging file is made beside the file the rename replaces. A path the kernel refuses to follow — a cycle of links at `path` or in a directory of it, or a chain longer than the host's bound, which is shorter on darwin than on Linux — is refused before anything is staged, with an error wrapping `syscall.ELOOP`, tagged `resolve target`. On darwin and Linux each link is looked up in the directory the one before it reached, as the kernel looks it up, so a target that fits the host's path limit is written though the target joined to its link's directory does not fit it, and one whose directory is missing or is a file is refused with the kernel's `syscall.ENOENT` or `syscall.ENOTDIR`, whatever its length; on other hosts each lookup spells the whole path.

`WriteFile` does not validate that `data` is a valid `.ys` document — it is a general-purpose atomic-write primitive, and callers are responsible for the payload (typically the output of `Marshal`).

**Durability semantics.** File mode is `0o666` subject to umask, matching `os.Create`; callers needing stricter permissions should `chmod` after `WriteFile` returns. The file is `fsync`'d before rename but the parent directory is NOT `fsync`'d, so on some filesystems the rename may not be durable across a crash — consumers with stronger durability requirements should fork the helper and add parent-directory fsync.

**Crash recovery.** If the process crashes between `fsync` and `rename`, the complete staging file remains beside the file written, under a name that ends in that file's extension and `snapshot.TmpSuffix` (`.ys.tmp` for a `.ys` target). The `TmpSuffix` constant is exported so downstream primitives and consumer cleanup tools key off a single source of truth rather than hard-coding `.tmp`; the directory-iterator primitive (`ScanDir`, see [Directory Iteration](#directory-iteration) below) skips entries with the suffix automatically.

### Directory Iteration

For dispatch-style workloads that enumerate the `.ys` files of a directory — retention sweeps, link-engine discovery, operator "what's in this dir" inspection — `snapshot.ScanDir` exposes a lazy iterator over one `ScanEntry` per file, with the header parsed on-demand via `ReadHeader`:

```go
type ScanEntry struct {
    Name     string               // basename, e.g., "CA.ys"
    Path     string               // the path opened: filepath.Join(dir, Name), absolute when dir climbs
    Header   *snapshot.Header // nil whenever Err is not
    Err      error            // nil when the header parsed, else a *diag.ResultError
    FileSize int64            // zero if the file could not be opened or stat'd, else its size on disk
    ModTime  time.Time        // modification time, or the zero Time if unknown
}

// Lazy iterator — headers are parsed on demand; callers can break early
// without paying the parse cost for remaining files.
func ScanDir(ctx context.Context, dir string) iter.Seq2[ScanEntry, error]
```

Typical call pattern:

```go
for entry, err := range snapshot.ScanDir(ctx, dir) {
    if err != nil {
        return fmt.Errorf("scan: %w", err)
    }
    if entry.Err != nil {
        log.Warn("skipping", "name", entry.Name, "err", entry.Err)
        continue
    }
    use(entry.Header)
}
```

Every reader reads `created_at` as RFC 3339's `date-time` (section 5.6): a date, `T`, a time with any fraction of a second, and `Z` or an offset in hours and minutes, with `t` and `z` also read in lower case. A value that is not one, the empty string included, is refused with `E_SNAPSHOT_MALFORMED`, and so are two values that are: a leap second, which a `time.Time` cannot hold, and the zero instant (`0001-01-01T00:00:00Z`), which `Header.CreatedAt` reads as none. An absent or `null` member reads as the zero time, and an offset of `+00:00` or `-00:00` reads as UTC, as `Z` does. `Marshal` writes the time `WithCreatedAt` gives as `t.Format(time.RFC3339Nano)`, so a reader returns an equal time, in the same offset. `UpdateMetadata` keeps the `created_at` bytes as written. A `.ys` written by an earlier version carries a `schema_source` member; every reader accepts it at the same wire version and ignores it, and no writer writes it.

`FileSize` and `ModTime` are populated whenever the file was opened, **including when its header then failed to parse** — a corrupt file still occupies disk and still has a modification time, and a caller accounting for either needs it before it branches on `Header`. Neither is a field of `Header`: each is filesystem metadata about the container rather than a property of the document, and `ReadHeader` cannot answer either. Both come from a stat of the **opened handle**, so for a symlinked `.ys` they describe the target rather than the link. A stat failure leaves both zero and raises no diagnostic. Neither case needs a compensating `os.Stat` per entry.

**Error surface, in two categories:**

- The iterator's second yielded value (the `error`) is non-nil ONLY for operation-level failures that end iteration: a dir-open error (`ENOENT`, `EACCES`, ...) is yielded as a single `(ScanEntry{}, err)` pair, an `*fs.PathError` with `Op` `"open"` that names `dir` once, as passed, and holds the host's cause, as `os.ReadDir`'s does; a `dir` whose element is a file, or sits under one, holds an error matching `syscall.ENOTDIR` on every host, Windows included; a context cancelled at entry, or cancellation observed between files, is yielded as `(ScanEntry{}, ctx.Err())`. The zero-value `ScanEntry` signals "no file was reached." Cancellation observed between files takes precedence over any concurrent per-file failure.
- Per-file failures (corrupt header, per-file `os.Open` / `Read` failure) live on `ScanEntry.Err`, a `*diag.ResultError`; the iterator's error is `nil` for those and iteration continues. A failed `os.Open` surfaces as a Fatal `E_SNAPSHOT_IO`, synthesized by the scan. Everything after the handle exists comes from `ReadHeader`: a corrupt or truncated header is an Error-severity `E_SNAPSHOT_MALFORMED`, and a reader error that stops the header's decode, and that is not and does not wrap `io.EOF` or `io.ErrUnexpectedEOF`, is a Fatal `E_SNAPSHOT_IO` carrying the reader's error as a detail.

**Filtering:**

- Only regular files and symlinks are included, and a symlink only when its target is a regular file or cannot be stat'd (a broken link among them), whatever an entry is named: a directory, FIFO, socket, or device ending in `.ys` is skipped rather than opened. Of those, only basenames ending in `.ys` are scanned.
- Files whose basename ends with `snapshot.TmpSuffix` are skipped — the atomic-write staging files that `WriteFile` may leave behind on crash. Both primitives key off the shared exported constant; the single source of truth keeps them from drifting.
- Symlinks are followed: one is included when its target is a regular file or cannot be stat'd, and skipped otherwise. A broken symlink is included and yields a per-file Fatal `E_SNAPSHOT_IO` entry with the underlying `os.Open` error surfaced as a detail.
- Entries are yielded in the order returned by `os.ReadDir`, which sorts by filename. `dir` is read at the path `WriteFile` writes and the loader reads: cleaned, so a `..` cancels the element before it rather than following a symbolic link, and made absolute from the working directory when it climbs out of it. Each entry's `Path` names a file of the directory listed, so a `dir` that climbs yields absolute paths, and a `Path` handed to `os.Open` or `WriteFile` from the working directory the scan ran in reaches the file listed. A `dir` that climbs and whose absolute path is longer than the host allows fails, as `WriteFile` does at that path; v0.21.1 listed it. An empty `dir` names no directory: it fails as a missing one does, and never lists the working directory.

**CLI integration.** `yammm snapshot info --dir <path>` collects the iteration to produce a tabular per-file summary (text) or a `[]{name, path, file_size, mod_time, header, diagnostics}` JSON array (`diagnostics` is the entry's failure, or else the warning the CLI adds for a header whose hash algorithm it does not read, on the diagnostic stream's wire) (`mod_time` is RFC 3339 in UTC, empty when the file could not be stat'd). The command passes `<path>` to `ScanDir` as typed, so a `<path>` that climbs out of the working directory yields absolute entry paths, and a directory that does not open is named once, as typed, quoted when it is not valid UTF-8, in a Fatal `E_SNAPSHOT_IO`. The flag is mutually exclusive with the positional file argument; single-file mode continues to work unchanged.

### Metadata Updates

For workflows that change header metadata on an existing `.ys` without re-serializing the body — pipeline phase transitions, operator-maintained flags, `force-complete` audit trails — `snapshot.UpdateMetadata` writes a new header and keeps every other byte of the document:

```go
func UpdateMetadata(
    ctx context.Context,
    data []byte,
    newMeta map[string]string,
    opts ...snapshot.Option, // WithIntegrityCheck alone
) ([]byte, error)
```

**What it updates.** `UpdateMetadata` updates every document `Unmarshal` accepts under its default options, whatever whitespace stands around its sections, and a header of any size: it holds the whole document, so `MaxHeaderSize` does not bind it. It splices the new header between the bytes before the header value and the bytes after it, at the offsets the header decode ends at. The header holds the members `Marshal` writes, in `Marshal`'s order: the input's version, schema name, schema hash and hash algorithm, the new integrity hash, the input's features, its `created_at` bytes as written, the new metadata, and the input's attestation. A `null` `created_at` and an absent attestation are not written, and a header member the format does not declare, such as an earlier writer's `schema_source`, is dropped. The header is compact, or, when a line feed directly follows the opening brace, indented by the whitespace between that line feed and the header's name: the indent `Marshal` wrote.

**What it checks.** `UpdateMetadata` seals the document under a new integrity hash, so it verifies the stored one first, and refuses a document whose hash does not match or whose header holds none (`E_SNAPSHOT_INTEGRITY_MISMATCH`, as `Verify` reports it). `WithIntegrityCheck(false)` skips that check and seals any body whose shape and text it accepts: a document whose top level is not its four sections in order, that holds a string that is not valid UTF-8 or an unpaired surrogate escape, or that repeats or miscases a member name is refused with `E_SNAPSHOT_MALFORMED`. It decodes no instance. A body that a verified hash seals is the body its writer sealed, so a body `Unmarshal` refuses for its instances is updated, and the update is refused as the input was. Use `Verify` when the body must be judged too.

**Speedup.** On a 14.7 MB `.ys` input `UpdateMetadata` takes a fraction of the CPU time of the equivalent `Unmarshal + Marshal` round trip. **The enforced lower bound is 3×**: `TestUpdateMetadataRatioFloor` in the `snapshot` package takes the fastest of five process-CPU-time samples of each path, the paths taking turns, and fails below that ratio. It runs on Unix hosts only, and not under `-short` or the race detector. This document states the floor rather than an absolute timing, because the measured ratio varies with hardware.

**`created_at` and `metadata`.** `UpdateMetadata` keeps the existing `created_at` bytes. To change it, re-marshal with `WithCreatedAt`. `metadata` itself is replaced entirely — there is no merge. Callers retrieve the current metadata via `ReadHeader`, or via `Stat` for a header past `MaxHeaderSize`, copy it, apply their changes, and pass the result.

**Failure modes.** A refused document returns nil and a `*diag.ResultError` with stable codes, each fault of the document under the code a reader reports for it:

- `E_SNAPSHOT_MALFORMED` — the document or the new metadata is malformed: a top-level value that is not a JSON object; the four top-level keys absent, repeated, out of order, `null`, joined by a fifth key or followed by bytes other than whitespace; a top-level value that is not valid JSON, or a document that ends before its top-level object closes; a header or a `types` table that does not decode, a header that states a null or absent `features`, or a `created_at` that is not an RFC 3339 time or that states a leap second or the zero instant; a `types` table stating one identity on two rows; any object of the document that repeats a member name, or spells a member the format declares in another case; a string holding invalid UTF-8 or a surrogate escape that is half of no pair; or a `newMeta` key or value that is not valid UTF-8, judged after the document. `ReadHeader` stops once the `types` table decodes and holds to these rules what it read: that the document is a JSON object whose first section is the header and that holds a `types` section, the header and the table, the value of each section before `types`, and each string up to the end of the table. It checks neither the rest of the outer shape nor the member names.
- `E_SNAPSHOT_UNSUPPORTED_VERSION` — the header states a version no read path accepts (v1, v2 and v3 included; v4 is the only readable version). The document is refused rather than relabelled — `UpdateMetadata` is a header rewrite, never a migration.
- `E_SNAPSHOT_UNSUPPORTED_FEATURE` — the header's `features` array holds an entry this version does not recognize. One issue per unrecognized entry.
- `E_SNAPSHOT_UNSUPPORTED_HASH_ALGORITHM` — the header's `schema_hash_algorithm` is not `schema.StructuralHashVersion`. `ReadHeader` and `ScanDir` accept such a header and draw nothing: `Header.SchemaHashAlgorithm` states the algorithm, and the CLI reports it as a Warning. A header that fails another way returns no `Header`, so beside that failure the CLI reports no such Warning.
- `E_SNAPSHOT_INTEGRITY_MISMATCH` — the stored integrity hash does not match the document, or the header holds an empty, `null` or absent hash.
- `E_CONTEXT_CANCELLED` — ctx was cancelled at entry; the error matches `context.Canceled` or `context.DeadlineExceeded` too.

**Wire-format contracts.** The function depends on the field-order contract stated in the comment block after `snapshot/wire.go`'s imports (top-level keys are `{yammm_snapshot, types, instances, diagnostics}` in that order), pinned by `TestWireFormat_TopLevelKeyOrder` in `snapshot/wire_test.go`, and on the header-splice contract: the header is the first top-level value, and every byte outside it is kept.

**CLI integration.** `yammm snapshot update-metadata --set key=value [--unset key] <file>` wraps the primitive for operator tooling. `--set` and `--unset` are both repeatable; at least one is required. It reads the current metadata from the header of the file it read, with no size cap, and then calls `UpdateMetadata`, so a header of any size is updated and a document whose integrity hash does not verify is refused rather than sealed under a fresh hash. A refusal surfaces as `ExitValidation` (1) and leaves the file as it was; a `--set` key or value or an `--unset` key that is not valid UTF-8 is a usage error (`ExitUsage`, 2), refused before the file is read. The write is atomic (tmp+fsync+rename) and keeps the file's permission bits: the CLI evaluates a `..` in the path on its text, as it does for every path it reads or writes, then follows the path's symlinks, stages every write it makes on a sibling of the file they resolve to, sets the mode before the rename rather than after it, and creates a file that did not exist at `0600` on Unix (Windows honours only a mode's write bit). A FIFO, a device or a descriptor path such as `/dev/fd/3` is refused at `ExitRuntime` before the file is read: the command writes back what it read, and a write through a stream would continue the stream instead of replacing the file, leaving the new document after or over the old. Anything else — a read-only file, a directory, a looping link, a directory that cannot hold the staging file — is refused naming the path. It does not call `snapshot.WriteFile`, whose documented mode policy — `0o666` subject to umask, with callers told to chmod afterwards — is a library contract for consumers rather than the CLI's.

### Wire Format Versions

The `.ys` wire format uses an integer version field in the header for forward evolution, and this package reads one version. yammm v0.12.0 introduced v3 — the `types` section is a table of identity rows, `instances` is a list of `{type, items}` groups keyed by table row, and every other type reference is a nullable row index that never defaults — and retired every earlier version. v2 named types where it needed to denote them, which its name forms could not do for a transitively imported type or for two same-named types in different schemas.

v4 keys each table row as `{schema, name}` — the declaring schema's **name**, not its source path. A name travels between machines and a path does not: under v3, one schema text loaded from two directories produced documents carrying an identical `schema_hash` (`StructuralHash` excludes source paths by design) and mutually unreadable type tables, so a snapshot written on a build machine failed to load on a runner with one `E_SNAPSHOT_UNKNOWN_TYPE` per row and nothing to do but regenerate it. Schema names are unique across an import closure — a load refuses a second schema with an existing name (`E_DUPLICATE_SCHEMA`) — which is what makes them sufficient to denote a type. `snapshot.TypeRef` carries the same pair and renders it as `schema#name`.

This package reads only the version it writes, value `4`: the lowest readable version is **derived from** the written one rather than written as a second literal, so widening the accept range is a deliberate change rather than a bump that forgets its other half; documents outside the range surface Error-severity `E_SNAPSHOT_UNSUPPORTED_VERSION` with the observed version and the supported version named in the message, once the surface has read the header. A whole-document surface first holds the document to its outer shape, its member names and the text rule, and refuses a break of any with `E_SNAPSHOT_MALFORMED`. **v1, v2 and v3 documents are no longer read** — v4 is the only readable version, and a v3 document is refused rather than migrated. An older reader rejects a v4 document the same way, so an operator running an older binary sees a structured diagnostic rather than a misread types section.

See the [Versioning Policy](#versioning-policy) for the full pre-1.0 / post-1.0 wire-format policy.

## Diagnostics

The `diag` package implements YAMMM's five-level severity model. See [Severity Levels](SPEC.md#severity-levels) and [Diagnostic Codes](SPEC.md#diagnostic-codes) in the language specification for the semantic definitions.

### Result Methods

A failure is a `*diag.ResultError`, and its `Result` holds the failures it carries. A `Result` comes from a `Collector` (`Collector.Result`), and the zero `Result` holds no issue. A producer collects issues into a `Collector` and returns `Collector.Err()`: nil when the collector has counted no failure, dropped ones included, and otherwise a `*diag.ResultError` whose `Result` holds the failures alone, as `go/scanner.ErrorList.Err` builds an error from its list. `Collector.RouteWarnings(fn)` sends every issue below failure severity to `fn` in place of storing it, which is how a call delivers its `WithWarnings` callback. The issue iterators return `iter.Seq[Issue]`; collect a `[]Issue` with `slices.Collect(result.Errors())` when you need one.

```go
re, ok := errors.AsType[*diag.ResultError](err)
result := re.Result

// Status checks
result.HasFatal()       // Has fatal issues
result.HasWarnings()    // Has warning issues; false for a failure's Result, which holds failures alone
result.HasCode(code)    // A retained issue with the given code, at any severity. For gating that must stay truthful under truncation use errors.Is, CodeCounts or SeverityCounts
result.LimitReached()   // Issue collection limit was reached

// Issue access (returns iter.Seq[Issue]; use slices.Collect for a []Issue)
result.Issues()                          // The retained issues; incomplete when DroppedCount() > 0
result.Errors()                          // Fatal and error issues
result.BySeverity(diag.Warning)          // Issues at a specific severity

// Metadata
result.Len()              // Retained issue count; the total seen is Len() + DroppedCount()
result.DroppedCount()     // Issues dropped after limit
result.SeverityCounts()   // Counts by severity level, over every issue seen
result.CodeCounts(diag.Error) // Seen-based per-code counts at one severity — a copy; truthful under truncation where HasCode is not
result.TruncationNote()   // Canonical dropped-issues line; "" when nothing was dropped

// Conversion
result.String()           // "OK" when there is no issue at all; otherwise a summary line (errors, warnings, info, hints, the limit note) and one line per retained issue at every severity
```

`ResultError.Error` returns its `Result.String()`. `errors.Is(err, code)` reports whether the failure saw `code`, stored or dropped.

### Values and Details in an Issue

A message repeats a data value, or a name the data writes, through `diag.QuoteValue` or `diag.CutValue`. A property value, a key and a number literal are each held to this one rule. `QuoteValue` quotes the text as `strconv.Quote` does. `CutValue` leaves text the message shows unquoted, such as a key's JSON or a type identity. Text longer than 32 bytes is cut to its longest prefix of whole characters within 32 bytes, and its length in bytes follows: `"ZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZ"… (4096 bytes)`. A name the data writes, such as an unknown member name, is cut by the same rule. A name the schema declares, and a type identity the schema resolves, are shown whole. `CutValue` renders text that is not valid UTF-8 as `QuoteValue` does, whatever its length.

An issue holds each detail key once: setting it again replaces the value in its place. A detail value that is not valid UTF-8 is held as `strconv.Quote` spells it. A `diag.DetailKey` constant is named for its wire value: `DetailKeyInstanceIndex` is `instance_index`.

### Rendering Diagnostics

```go
renderer := diag.NewRenderer(
    diag.WithSourceProvider(provider),   // source text for excerpts
    diag.WithExcerpts(true),             // show source excerpts
    diag.WithModuleRoot("/project"),     // text locations relative to this root
    diag.WithColors(true),              // ANSI color output
    diag.WithDistinguishFatal(true),    // distinguish fatal from error
)
output := renderer.FormatResult(result)

// Structured output — the only JSON renderer
raw := renderer.FormatResultJSON(result)
```

`FormatResult` and `FormatResultJSON` are the whole rendering surface. The per-issue renderers (`FormatIssue`, `FormatIssues`, `FormatIssueJSON`) were removed in v0.12.0.

`FormatResultJSON` writes each issue's span as `{"source", "start", "end"}`, and each position as `{"line", "column", "offset"}`: `offset` is `location.Position.Offset`, the 0-based byte offset, written whenever the position is valid, 0 included, and left out when it is not. v0.21.1 wrote the member as `"byte"`. A `related` entry holds a `message` and, each when it has one, a `span`, a `sourceName` and a `path`, as an issue does; the text renderer writes it as a note with its location beneath. The text renderer writes a control character other than a tab, a C1 control, a bidirectional control and a byte that is not valid UTF-8 as a visible glyph or U+FFFD (the `diag` package doc). The JSON output keeps every text's own bytes, but `encoding/json` writes a byte that is not valid UTF-8 as U+FFFD.

All renderer options are optional. The zero-config `diag.NewRenderer()` produces plain-text output without excerpts or colors.

### Logging a Failure

A failure carries no tag of its own: a caller names its operation with a `fmt.Errorf` `%w` tag, and `errors.AsType` and `errors.Is` read the failure through any number of tags and through `errors.Join`.

```go
s, err := schema.Load(ctx, path)
if err != nil {
    if re, ok := errors.AsType[*diag.ResultError](err); ok {
        logger.Error("pipeline startup failed", slog.Any("diagnostic", re))
    }
    return fmt.Errorf("startup: %w", err)
}
```

Log the `*diag.ResultError` itself, not the tagged error: `slog` reads a `LogValuer` on the value it is given, and writes a tagged error as its text.

**Slog shape.** `(*ResultError).LogValue()` returns a group with these attributes. A release that changes the shape names the change in its release note, and a nil receiver returns an empty group.

- `code` (string) — the first failure's stable code. Omitted when no failure carries a non-zero code.
- `counts` (group) — `{errors: int, warnings: int}`. `errors` sums Fatal + Error, every failure seen. `warnings` is 0 for an error a `Collector` builds, which holds failures alone. Always emitted.
- `limit_reached` (bool) and `dropped` (int) — emitted together when the failure was truncated at its issue limit, so a consumer reading `issues` knows it is not reading all of them. Omitted otherwise.
- `issues` (slice of objects) — one entry per retained issue, each carrying `severity`, `message`, and optional `code`, `source_name`, `path`, `location:{source,line,column}`, `hint`, `details:{...}`. Always emitted as a slice. Log aggregators iterate the slice directly — there are no positional `issue_0`, `issue_1`… attributes.

`Issue.LogValue()` emits the same per-issue shape and is independently useful when a consumer wants to log a single issue, such as one a `WithWarnings` callback receives: `logger.Warn("problem", slog.Any("issue", issue))`.

## Neo4j DDL and Mapping

The `schema/cypher` package maps a schema to a Neo4j 5 graph: the label each type is written under, and the constraint and index DDL that holds the graph to the schema. It is a generator — schema in, Cypher text out — and imports no Neo4j driver package. The `neo4j` package's write path and diff take the same `cypher.Config`, so a graph written under one mapping is diffed under it too.

### Configuration

`cypher.Config` is the storage mapping. Its zero value is the default mapping, and it is a value: every method reads it and writes only to values it allocates.

```go
c := cypher.Config{Edition: cypher.Community, LabelPrefix: "app_"}
```

| Field | Description |
| ----- | ----------- |
| `LabelPrefix` | Prefix for every label: empty, or the start of a Neo4j identifier |
| `LabelSeparator` | Separator between the schema name and the type name inside one label; `""` means `__` |
| `Edition` | Neo4j edition (`Enterprise`, the zero value, or `Community`); controls constraint kinds |
| `NodeKeys` | Emit one `NODE KEY` in place of `UNIQUE` and `NOT NULL` for the primary key of a type that is not a part (Enterprise) |
| `TypeConstraints` | Which properties, node and edge alike, get a `PROPERTY_TYPE` constraint, ``REQUIRE n.`p` IS :: T`` or ``REQUIRE r.`p` IS :: T``: `AllProperties` (the zero value), `RequiredProperties` or `NoProperties` |

`Constraints`, `Indexes`, `neo4j.Diff`, `neo4j.NodeQueries` and `neo4j.EdgeQueries` refuse an `Edition` or a `TypeConstraints` that is none of its constants, as an option value outside its domain is refused.

The supported floor is Neo4j 5.26, the oldest server the integration matrix runs (the Makefile's `NEO4J_TEST_IMAGES`). Every statement a `schema/cypher` `Config` emits runs on it in the edition the `Config` names; a Community server refuses the existence, type and NODE KEY constraints an Enterprise `Config` emits, and `Community` emits none of them. The `neo4j` package's writes, introspection queries and diff hold to the same floor.

### Edition Gating

Enterprise edition supports all constraint types (UNIQUE, NOT NULL, NODE KEY, PROPERTY_TYPE, and the relationship NOT NULL and PROPERTY_TYPE). Community edition supports UNIQUE constraints only. The NOT NULL and PROPERTY_TYPE kinds, node and relationship alike, are omitted there — they have no Community equivalent to fall back to — and `W_NEO4J_EDITION_CONSTRAINT_OMITTED` (Warning) reports the omission once per call with a count per kind, so the guarantees the schema declares and the database will not hold are named to the caller rather than silently absent from the script (v0.14.0). Each warning `Constraints` reports goes to the `cypher.WithWarnings` callback it takes, and none is ever in its error.

NODE KEY is the exception: it *encodes* UNIQUE + NOT NULL rather than expressing a guarantee of its own, so under Community it degrades to its UNIQUE half instead of being dropped, and `W_NEO4J_NODE_KEY_UNSUPPORTED` (Warning) reports the substitution. Community output is therefore identical whether or not `NodeKeys` is set. Dropping it whole would take the primary key's NOT NULL with it — that NOT NULL is skipped whenever a NODE KEY is meant to cover it — leaving the primary key wholly unenforced, which is what this behavior fixes (v0.9.1).


### Labels

```go
// The label a schema type's nodes are written under
label := c.Label(t)

// The label rule's breaks across the import closure, nil when there is none
err := c.CheckLabels(s)
```

`Label` composes `LabelPrefix`, the name of the schema that declares `t`, `LabelSeparator` and the type name, each as written: `book_catalog__Publisher`. An imported type keeps the label its own schema gives it. Nothing is rewritten: a label that breaks the rule is refused, never repaired. `CheckLabels` judges the label settings and the name of each schema of the import closure that declares a non-abstract type, one `E_NEO4J_INVALID_IDENTIFIER` per break as each part below counts it, returned as one `*diag.ResultError`. `Constraints` and `Indexes` each call it and, on its error, return that error alone; `neo4j.Diff` returns its failures beside its issues for the remote rows, in one error, with no plan; `neo4j.NodeQueries` and `neo4j.EdgeQueries` return an error wrapping it. The rule has three parts:

- `LabelPrefix` is empty or starts an identifier, and `LabelSeparator` is ASCII letters, digits and underscores. A setting that breaks this is one issue for the call, and nothing else is then judged.
- The schema name and the type name are each an ASCII letter or underscore, then ASCII letters, digits and underscores. A load holds both to the stricter DSL rule, and a schema comes only from a load, so `CheckLabels` does not judge this part again.
- The separator neither occurs in the schema name nor runs into it from its end, so a label decodes to one (schema, type) pair: `strings.Index(S+sep, sep) == len(S)`. Schema `"a"` with type `B__C` writes `a__B__C`, so schema `"a__B"` is refused under `__`, and so is `"geo_"`, since `geo_` + `__` first holds `__` inside the name. A schema name that breaks this is one issue for the schema, whatever its type count; a schema with no non-abstract type composes no label and is not judged.

A label that keeps the rule can spell a Cypher keyword: schema `"O"`, separator `R` and type `DER` give `ORDER`. Every name the generated Cypher writes is quoted ([Quoted Names and DROP Statements](#quoted-names-and-drop-statements)), so such a label is written as any other is. A load holds one schema per name and one type per name in a schema, so two types whose labels keep the rule never share one, and no collision check is needed. Each issue names what it refuses: the setting, or the schema (detail `schema_name`), with the reason as the `detail` detail. A zero `Schema` is a programmer error: `CheckLabels`, `Constraints`, `Indexes`, `Ownership` and `neo4j.Diff` panic on one.

### Constraints

```go
constraints, err := c.Constraints(s, cypher.WithWarnings(onWarning))
```

The `Constraint` struct contains the constraint `Name`, `Kind` (the node kinds `ConstraintUnique`, `ConstraintNotNull`, `ConstraintType` and `ConstraintNodeKey`, the relationship kinds `ConstraintRelationshipNotNull` and `ConstraintRelationshipType`; the zero `ConstraintKind` names no kind), `LabelOrType`, `Properties`, `TypeExpr`, and the complete `Statement`. A kind's `String` is its `SHOW CONSTRAINTS` type under `CYPHER 5`; `CYPHER 25` spells `ConstraintUnique`'s `NODE_PROPERTY_UNIQUENESS`, and `neo4j.Diff` reads both. Every constraint carries a name, `{label}_{props}_{kind}`, or `{type}_{prop}_rel_not_null` and `{type}_{prop}_rel_type` for a relationship kind, and two constraints whose readable names would collide each receive a short deterministic digest suffix. The node constraints come first, then the relationship constraints in the order each relationship type is first reached, a NOT NULL before its type constraint.

Generation is **all-or-nothing**: any validation error returns `(nil, err)`, `err` a `*diag.ResultError` holding every failure, so one unemittable property withholds every constraint of the schema rather than emitting a partial script that looks complete. Beside a label that breaks the label rule (above), the one shape a *valid* schema can hit is a list whose element resolves to a collection, a List or a Vector, the list and its element each written directly or through an alias. Those are legal yammm but Neo4j has no nested collection property type, so `Constraints` reports `E_NEO4J_UNSUPPORTED_TYPE` for one, required or optional, whatever `TypeConstraints` and `Edition` are, `NoProperties` and `Community` included: those shape what is emitted, never whether a nested collection is refused. A label setting can decide it: a schema whose labels break the rule is refused with `CheckLabels`' issues alone, so its nested collection is not reported. `Indexes` does not make that check. The write path does: `neo4j.NodeQueries` and `neo4j.CoerceParams` refuse a value of such a property with an error wrapping `neo4j.ErrUnsupportedListElem`, an empty list included, and read an absent one as nil, which `NodeQueries` writes as null. Model the inner collection as a `part type` reached by a composition if the model must be written to Neo4j. A property of an abstract type that no concrete type and no part type extends draws no report: no label carries it. A bare `Vector` is fine — it maps to `LIST<FLOAT NOT NULL>`.


### Relationship Constraints

The schema `Constraints`, `Ownership` and `neo4j.Diff` receive describes the whole database: its import closure is the set of schemas that write it. A label is namespaced by schema name, so a type's guarantees are its own. A relationship type is not: the write path writes a relation's edges under its name as written, so every relation of the closure's non-abstract types that one name declares writes that type and shares its constraints. A caller whose database several schemas write passes one schema that imports each of them. A schema whose closure holds one writer of a shared relationship type derives that type's constraints from that writer alone, and a diff of it owns, and can plan to drop, a constraint another writer relies on.

For each relationship type `T` and each edge property `p` its relations declare, `Constraints` emits:

- ``CREATE CONSTRAINT `T_p_rel_not_null` IF NOT EXISTS FOR ()-[r:`T`]-() REQUIRE r.`p` IS NOT NULL``, when every relation that writes `T` declares `p` required. When one declaration requires `p` and another relation omits it or holds it optional, that relation's edges can be written without it, so the NOT NULL is omitted and `W_NEO4J_EDGE_PROPERTY_NOT_NULL_OMITTED` (Warning) names the first such relation and the type that declares it, at its declaration of `p` or at the relation where it has none; its related span is the first declaration that requires `p`.
- ``CREATE CONSTRAINT `T_p_rel_type` IF NOT EXISTS FOR ()-[r:`T`]-() REQUIRE r.`p` IS :: <type>``, for each edge property `TypeConstraints` selects; `RequiredProperties` reads "required" as the line above does.

`<type>` is the Neo4j type `p`'s declarations map to. When they map to two or more, it is their union, as `STRING | INTEGER`: the server holds one relationship type's edges with different types under one property, and the constraint admits the edges of every relation that writes `T`. An Enum and a String are both `STRING`. A union's members follow the order `SHOW CONSTRAINTS` reports them in, and `neo4j.Diff` compares them as a set, so a union another tool created in another order matches. A composition writes its relationship type with no edge property: a type only compositions write is owned and derives nothing, and a composition that shares an association's name keeps every NOT NULL off the type.

### Indexes

Indexes are derived from a schema's `@index`, `@@index`, `@vector`, `@fulltext`, and `@@fulltext` annotations:

```go
// CREATE INDEX / CREATE VECTOR INDEX / CREATE FULLTEXT INDEX statements
indexes, err := c.Indexes(s)
```

The `Index` struct contains `Name`, `Kind` (`IndexRange`, `IndexVector`, or `IndexFulltext`; the zero `IndexKind` names no kind), `Label`, `Properties` (declared order, significant for composites), `VectorDimensions`, `VectorSimilarity`, and the complete `Statement`. A property-level `@index` yields a single-property range index; a type-level `@@index(a, b)` yields a composite range index; a property-level `@vector(cosine|euclidean)` yields a vector index whose dimension comes from the property's `Vector[N]` constraint; a property-level `@fulltext` and a type-level `@@fulltext(a, b)` yield fulltext indexes rendered with the ``CREATE FULLTEXT INDEX ... FOR (n:`Label`) ON EACH [n.`a`, n.`b`]`` list form.

Index names are always emitted (`{label}_{props}_idx` for range, `{label}_{prop}_vector_idx` for vector, `{label}_{props}_fulltext_idx` for fulltext). The readable name is not injective — it joins on underscores, which property names may themselves contain — so two indexes whose names would collide each receive a short deterministic digest suffix. Only names that would actually clash are suffixed. A load refuses an index annotation with no eligible target (`E_UNKNOWN_ANNOTATION_TARGET`, `E_INVALID_ANNOTATION_TARGET`), so no schema it returns draws the generator's own codes for the two cases, `E_NEO4J_UNKNOWN_PROPERTY` and `E_NEO4J_INVALID_INDEX_TARGET`. Indexes are emitted for every edition (range, vector, and fulltext indexes are core query features on both Community and Enterprise); abstract types are skipped, part types are not. A `@vector` names a `Vector` of 1 to 4,096 dimensions: the load refuses a larger one (`E_INVALID_ANNOTATION_TARGET`), and `Indexes` refuses one outside that range with `E_NEO4J_INVALID_INDEX_TARGET`, since Neo4j refuses the statement.

Apply every constraint statement before every index statement. A range index over a primary key's properties in their order is the index a UNIQUE or NODE KEY constraint creates. Applied after the constraint, its `CREATE INDEX ... IF NOT EXISTS` creates nothing and the constraint's backing index serves it, as `neo4j.Diff` reports; applied first, the index makes the server refuse the constraint with `IndexAlreadyExists`.

A declared fulltext index carries no analyzer or `eventually_consistent` configuration — no `OPTIONS` clause is emitted, so the server default applies — and the diff therefore does not compare analyzer configuration: a remote fulltext index with a custom analyzer but matching (label, properties) reads as a Match. That is a documented known limit of the v1 fulltext surface, not an accident.


### Quoted Names and DROP Statements

| Function | Description |
| -------- | ----------- |
| `QuoteIdentifier(name) string` | Backtick-quote a name, an inner backtick doubled and a backslash written as the escape that spells one, so Neo4j reads it as the name itself; a name is UTF-8 text, and Neo4j stores a byte that is not UTF-8 as U+FFFD |
| `DropConstraintStatement(name) string` | Render ``DROP CONSTRAINT `<name>` IF EXISTS`` |
| `DropIndexStatement(name) string` | Render ``DROP INDEX `<name>` IF EXISTS`` |
| `Constraint.DropStatement() string` | The same, from a generated constraint's `Name` |
| `Index.DropStatement() string` | The same, from a generated index's `Name` |

Every name a generated statement writes goes through `QuoteIdentifier`: a constraint's or index's name, a label, a relationship type and a property key in the DDL, and a label, a key property and a relationship type in `neo4j`'s write queries. A key's row field is quoted too, as in ``row.`from_id` ``; a fixed row field such as `row.props` and a parameter are written bare. No name is refused for being a Cypher keyword: a property named `match`, a type named `MATCH` and a label that spells `ORDER` are each valid yammm, and each is written as any other name is. Cypher written by hand beside the generated statements quotes a name through `QuoteIdentifier` to match.

The DROP builders take a name the database already holds — from introspection or a diff result — which a person or another tool can have created, and quote it the same way, so no name can alter the statement's shape or name another object. No builder fails: an empty name is quoted too, though every constraint and index `Constraints` and `Indexes` return carries a name, `ParseConstraints` and `ParseIndexes` refuse a record with none, and `neo4j.Diff` refuses a row with none.

The caller owns the verb. Index and constraint names share one namespace, so an object blocking a desired constraint may be an index: a drift's `Blockers` lists constraints and indexes apart, so each names its verb. These functions build statements; they never execute one.

## Neo4j Write Path and Diff

The `neo4j` package writes a graph to Neo4j 5 and plans a database's constraints and indexes against a schema: parameterized write queries with their coerced parameters, the introspection queries and their parsers, and the constraint and index drift diff. Every call that maps a type to a label takes a `cypher.Config`. It does not import connection, session, or transaction packages — consumers supply their own driver.

### Write Queries

`NodeQueries` and `EdgeQueries` operate on a complete `graph.Snapshot` for high-throughput batch writes. Each call derives every type's Neo4j label, primary keys with their constraints, and `@writeOnce` properties from the snapshot's own schema under the `cypher.Config`'s label settings, so a merge key and the property it names are coerced under one schema. The derivation covers the whole import closure (`Schema.Closure()`): every member schema's non-abstract types, imported and transitively imported ones included, labelled under the declaring schema's name. Each call pays for the derivation in proportion to the closure's types and their declared and inherited properties, beside its rows' own cost. A type is keyed by `schema.TypeID`, so two closure types sharing one bare name each get their own label. Both calls first judge the closure's labels with `cypher.Config.CheckLabels` and, on its error, return an error wrapping it, so no two types write one label (Labels, above). A zero `Snapshot` is refused with `ErrZeroSnapshot`.

```go
nodeQueries, err := neo4j.NodeQueries(ctx, c, snap, neo4j.WithNodeChunkSize(1000))
edgeQueries, err := neo4j.EdgeQueries(ctx, c, snap, neo4j.WithEdgeChunkSize(1000))
```

Both return query values (`[]NodeQuery`, `[]EdgeQuery`) with `Statement` and `Params` fields, ready for driver execution. `EdgeQuery` also carries `RelationType`, the Neo4j relationship type.

An error matching `neo4j.ErrUnrepresentable`, naming the type and the property or the primary key, or the relation and the edge property, refuses these values: one its constraint's coercion refuses, a nested collection's (matching `ErrUnsupportedListElem` too), a map at a property the schema declares, which Neo4j stores as no property value, a list or a map a document nests more than 256 levels deep, a `json.Number` that is an integer literal past `int64` at any position but a `Float` or a `Vector` element, or that no finite `float64` holds. An integer literal a finite `float64` holds passes them at a `Float` position and rounds to its nearest `float64`. No snapshot these writers accept holds a property the schema does not declare: the validator keeps one out of what `Graph.Add` takes, and the `.ys` reader refuses one. Of the values the mark refuses, a validated snapshot holds two, which the validator accepts: a nested collection's, and an instant at a UTC offset past 18 hours. Any other is held only by a snapshot whose values no validator refused at Error. `CoerceParams` marks its refusals of a value so too. A root whose key components are refused draws one refusal for each, joined with `errors.Join`, and each names its type or its edge endpoint. No other error carries the class: a caller's own, such as a constraint `schema.CheckConstraint` refuses, a zero snapshot, a closure whose labels break the label rule, and a cancelled context.

`NodeQueries` returns a phased, ordered slice; each query carries a `Kind` (`NodeMerge`, `CompositionReplace`, `CompositionCreate`). Every node merge precedes every composition replace, which precedes every composition create (parent-first by depth) — executing the slice in order is correct, and the ordering is a documented guarantee (v0.15.0).

Composed children are written under ownership semantics: a parent write replaces its composed subtree. The replace phase deletes every part reachable from each written root through the schema's composition closure — whether or not the snapshot carries children — and the create phase rebuilds the tree fresh (`SET c = …`, never `+=`). Part nodes carry their identity in the `_composed_key` property, which this package mints: a flat JSON array of the owning root's **label**, the root's key values, then one segment per composition hop — `["shop__Order",["o1"],["SECTIONS",["s1"]],["NOTES",0]]`, with a `(one)` hop as the relation name alone, `["INVOICE"]`. It is rooted at the owning root rather than the immediate parent, and carries no source path. For a keyless `(many)` part the segment is positional and not a stable identity across writes, which replace semantics make safe. Part DDL from `cypher.Config.Constraints` pairs with this: `UNIQUE` + `NOT NULL` on `_composed_key`, and no `UNIQUE`/`NODE KEY` on a part's declared primary key.

`BuildBatchRelationshipMergeQuery` returns the UNWIND-batched relationship MERGE template those edge queries use internally. It is exported for a consumer resolving edges the write path cannot see — one whose edges cross datasets, for instance — that wants the template without the surrounding param-and-chunk plumbing. It is a pure function: no execution, no driver dependency, no side effects. Each label, key and the relationship type is quoted through `cypher.QuoteIdentifier`, so a label names one label: `"A:B"` matches a node labelled `A:B`, never one carrying `A` and `B`. Each key's row field is quoted as well, so no key name can change the statement, and a key name Neo4j can hold as a property key matches the property of that name.

```go
stmt := neo4j.BuildBatchRelationshipMergeQuery(
    "app__Author", []string{"author_id"},
    "WROTE",
    "app__Book", []string{"book_id"},
    true, // append SET r += row.rel_props
)
```

The `$rows` parameter carries each endpoint's key properties under two exported prefixes, which are the row shape's contract:

| Constant | Value | Meaning |
| -------- | ----- | ------- |
| `RelFromRowPrefix` | `from_` | Prefix for the source endpoint's key properties in a row |
| `RelToRowPrefix` | `to_` | Prefix for the target endpoint's key properties in a row |

```go
rows := []map[string]any{{
    neo4j.RelFromRowPrefix + "author_id": "a-1",
    neo4j.RelToRowPrefix + "book_id":     "b-1",
    "rel_props": map[string]any{"year": int64(1954)},
}}
```

Assemble rows through the constants rather than through literals. A prefix the consumer spells itself is a prefix nothing keeps in step, and a disagreement is silent: the MATCH binds null, merges nothing, and reports no error. The template always ends with `RETURN count(*) AS matched_rows`; see [Relationship match counting](#relationship-match-counting) for what that column does and does not tell you.


### Write Options

The `neo4j` package has one `Option` type. Each call takes the options its row names, and refuses any other with an error, with no diagnostic code, that names the option and the call: `NodeQueries` refuses `WithEdgeChunkSize`, and `EdgeQueries` refuses `WithNodeChunkSize`. A chunk size below 1 is refused the same way.

| Option | Taken by | Description |
| ------ | -------- | ----------- |
| `WithNodeChunkSize` | `NodeQueries` | `UNWIND` batch size for node queries (default: 5000) |
| `WithEdgeChunkSize` | `EdgeQueries` | `UNWIND` batch size for edge queries (default: 5000) |
| `WithWarnings(fn)` | `Diff` | Receive the constraint generation's warnings, which `cypher.WithWarnings` states; none is in `Diff`'s error |

A type's write-once properties come from its `@writeOnce` annotations, own and inherited, which the write path reads from the snapshot's schema on every call. The derived set per type drives the `ON CREATE` / `ON MATCH` split, selected per type in a batch. Node merges only — relationship merges have no `ON CREATE` / `ON MATCH` split.


### Relationship match counting

Every generated relationship statement ends with `RETURN count(*) AS matched_rows`, reflecting that call's (or chunk's) MERGE match count only — 0 when the MERGE is a structural no-op (silent-failure condition). Consumers issuing multiple chunks sum `matched_rows` across results to detect silent no-ops. Node statements stay `RETURN`-free: constraint violations on nodes surface as driver errors.


### Property Coercion

The write surface (`NodeQueries` / `EdgeQueries`) sends each property value as the driver-native type its Neo4j TYPE constraint requires. It reads a value in the form the validator stores (see [Values](#values)): a `float64` at a `Float`, an `int64` at an `Integer`, and text at a `Timestamp`, a `Date` or a `UUID`. The write surface first refuses a value that holds one at a list whose element is a collection, by the property's type, with an error wrapping `ErrUnsupportedListElem`. It refuses a list or a map nested more than 256 levels deep; it hands a JSON number literal on as the number the validator reads at its constraint (an `int64` for an integer literal, a `float64` at a `Float` and for a float literal), refusing one no such number holds; and then it coerces the value. `CoerceParams` applies the same rule to the parameters of **direct Cypher** (parameterized `MERGE` / `SET` built by hand, bypassing the write path). It first reads each value at a declared key as the validator reads a property value, so a parameter reaches the driver as the write path sends that value from a validated instance:

```go
// ParamTypes maps a Cypher parameter name to the schema constraint its value
// must satisfy. The value is the full Constraint, not just its
// Kind, so List properties can be element-coerced (the element type a bare
// Kind would discard).
type ParamTypes map[string]schema.Constraint

// CoerceParams returns a map with each value read at the constraint
// declared for its key in types, as the validator reads a property value, and
// returned as the write path sends the value the validator stores. The map is
// a new one for a non-empty params, and an empty params is returned as it is. A value the
// validator refuses is an error: a Date takes a "YYYY-MM-DD" string or a
// time.Time, never a driver type. params is one flat map and no value is walked: a map or a
// list of maps under a declared key is judged as the validator judges that
// value, so a map is refused. A value that holds none is returned as nil, declared or not, and
// any other value under an undeclared key passes as given. A non-nil
// constraint in types that schema.CheckConstraint refuses is an error before
// any value is coerced, and of several the error names the first key in sorted
// order. Returns the first error, naming the offending key. Every refusal of a
// value matches ErrUnrepresentable.
func CoerceParams(params map[string]any, types ParamTypes) (map[string]any, error)

// ParamTypesForType derives a ParamTypes from a schema type's properties, own
// and inherited: each key is a property name.
func ParamTypesForType(t schema.Type) ParamTypes

```

**What the rule sends.** A value in the stored form reaches the driver as follows. A `Float` goes as its `float64`, an `Integer` as its `int64`, a `Boolean` as its `bool`, and a `String`, an `Enum` and a `Pattern` as the `string`. A `UUID` goes as its canonical text, lower case with hyphens. A `Timestamp` goes as a `time.Time`, parsed from its RFC 3339 text; one at a UTC offset past 18 hours is refused (Zone handling, below). A `Date` goes as a `dbtype.Date` at midnight UTC on the day the text shows. A `List<T>` goes as the concrete typed slice (a `List<Float>` as a `[]float64`, a `List<Date>` as a `[]dbtype.Date`, and so on). A `Vector` goes as a `[]float64`. A value at a `List` whose element is a `List` or a `Vector` is refused whole (Values, Nested collections).

**What `CoerceParams` takes.** At a declared key `CoerceParams` reads a value as the validator reads one at a property of that constraint. So it takes every Go integer and float width, a named type over a string, a bool or a number, a `json.Number` that is a number literal, a `time.Time` at a `Timestamp` or a `Date`, a `uuid.UUID` at a `UUID`, and a list, which is a slice or an `immutable.Slice`, at a `List` or a `Vector`. It refuses two values the validator takes: a value at a `List` whose element is a collection, by the property's type, and an instant at a UTC offset past 18 hours (Zone handling, below). It reads one flat map and walks no value: a `map[string]any` or a `[]map[string]any` at a declared key is judged as the validator judges it there, so a map is refused, and so is a list of maps, save an empty one at a `List`, which is an empty list. To coerce the fields of a nested map or of a row, call `CoerceParams` on that map. It refuses what the validator refuses, such as a value of another kind, a float at an `Integer`, a value outside a bound, a string that is no member of an `Enum` or that a `Pattern` does not match, a list of the wrong length, or a pointer, nil or not. It refuses a `dbtype.Date`, the driver's own date, as the validator does, at a `Date`, a `String` and a `Timestamp` and in a list, so a `Date` parameter is passed as the validator takes one: a `"2006-01-02"` string or a `time.Time`. A non-empty `[]dbtype.Date` that `CoerceParams` returned is no input to a second call. A `time.Time` goes through the text the validator stores it as. At a `Timestamp` that text is RFC 3339 with fractional seconds, so the instant reaches the server at the offset the text carries. RFC 3339 text holds an offset in whole minutes, so a `time.Time` whose offset holds seconds, as a zone's local mean time does, moves by those seconds.

**Zone handling, for `Timestamp`.** The driver sends an instant either as an offset or as a time-zone identifier the server must resolve. The server reads an instant under a zone identifier and under that zone's offset as two values that are not equal, and a `MERGE` on each makes two nodes. So the coercion sends every instant as its offset, under the driver's `Offset` zone name, and none as an identifier. A UTC instant goes as offset zero, which the server shows as `Z`: the form Cypher's `datetime()` gives RFC 3339 text that ends in `Z` or in `+00:00`. The coercion reads the instant from its stored text, in UTC, so the host's zone and its tz database decide nothing, and one text gives one coerced value on every host. The offset in the text is the instant's offset, and RFC 3339 text holds no zone abbreviation. The name of a `time.Time`'s location, such as `Europe/Berlin` or `Local`, does not reach the server, since the coercion re-expresses every instant in the driver's `Offset` location. Both paths so send one instant in one form, and re-expression never moves an instant. The server holds an offset of 18 hours at most, either side of UTC, and refuses a wider one with an error that names no property. The validator takes a wider one, any offset under 24 hours, so the coercion refuses an instant at an offset past 18 hours on both paths, with an error that matches `ErrUnrepresentable` and names the offset.

The rule is **strict** at every kind, scalar and list element alike: a value that is not in the stored form of its kind returns an error rather than reaching the driver wrong-typed. On the write path only a snapshot whose values no validator refused at Error holds such a value: one `snapshot.Unmarshal` read without revalidating at Error. There the rule judges a value's form and never its bounds, members or pattern, nor a `Vector`'s dimension. A `Timestamp`, a `Date` and a `UUID` are forms, so their text is parsed. `CoerceParams` judges all of them, as the validator does. A map is refused under every kind, whatever its key and element types: Neo4j stores no map as a property value. A value that holds none, nil, a nil slice, a nil map or a nil `immutable` container, is returned as nil wherever the coercion reads it — a param and, on the write path, a node or relation property — and the driver writes it as null. A nil element of a list is refused. A non-nil constraint `schema.CheckConstraint` refuses is an error whatever the value, a nil value included; a nil constraint declares nothing. Under a key `types` does not declare, or declares nil, `CoerceParams` returns a value as given, a pointer included, save a value that holds none, which it returns as nil. Every refusal of a value matches `ErrUnrepresentable`. A caller's own error carries no class: a constraint `schema.CheckConstraint` refuses. An unhandled kind also returns an error (a new `schema.ConstraintKind` is caught at build time by an exhaustiveness lint).

The string form the library stores for a `Timestamp`, `Date` or `UUID` is the validator's, under [Values](#values).

**When to call:** at any direct-Cypher parameter boundary that writes schema-typed properties — scalar or `List<…>` — e.g. an enrichment `MERGE` or relationship-maintenance query built outside the write path. Writes that go through `NodeQueries` / `EdgeQueries` need no extra coercion — those coerce their own merge keys and endpoint keys as well as their properties. Because `ParamTypes` carries the full constraint, `ParamTypesForType` is the easiest way to build one; it derives the element types lists need. When a hand-built merge key does not sit where the properties sit, coerce it explicitly — a `Date` primary key reaching the driver as a string matches no node whose property is a `DATE`, and every re-run inserts a duplicate, or fails where a uniqueness constraint holds the key.


### Introspection Queries

The package holds each query as Cypher text, which a consumer executes against its own driver, and parses the records the driver returns:

| Name | Description |
| ---- | ----------- |
| `ShowConstraints` | The constant projecting `name, type, entityType, labelsOrTypes, properties, propertyType, createStatement` for every constraint |
| `ShowIndexes` | The constant projecting `name, type, entityType, labelsOrTypes, properties, options, state, owningConstraint` for every index |
| `ParseConstraints(records)` | Parse driver output into `[]RemoteConstraint` |
| `ParseIndexes(records)` | Parse driver output into `[]RemoteIndex` (including the options map) |

The introspection types are:

- `RemoteConstraint` — constraint metadata (name, type, entity type, labels/types, properties, property type, and the `CreateStatement` Cypher that recreates it). `Type` is verbatim what the server reported, and a uniqueness spelling **follows the Cypher language the query runs under**, not the edition: `CYPHER 5`, the one language of Neo4j 5.x, reports `UNIQUENESS` and `RELATIONSHIP_UNIQUENESS`, and `CYPHER 25`, the default of a new database on 2026.05, `NODE_PROPERTY_UNIQUENESS` and `RELATIONSHIP_PROPERTY_UNIQUENESS`. `ShowConstraints` names no language, so the database's default decides. `NODE_PROPERTY_EXISTENCE`, `NODE_PROPERTY_TYPE`, `NODE_KEY`, `RELATIONSHIP_PROPERTY_EXISTENCE` and `RELATIONSHIP_PROPERTY_TYPE` are the same under both. `Diff` folds the two node spellings internally; a consumer switching on the field itself must accept both spellings of each uniqueness kind, or it silently stops recognising every UNIQUE constraint when the database's default language changes.
- `RemoteIndex` — index metadata (name, type, entity type, labels/types, properties, options, state, owning constraint); `VectorDimensions()` and `VectorSimilarity()` read a vector index's configuration from the options map for drift detection, and `IsOnline()` reports whether the index is in a state that serves queries (an unreported state counts as online)

`ShowIndexes` returns **constraint-backing indexes** and **LOOKUP indexes** as well as standalone ones. A LOOKUP index can hold any name, and that name blocks a create of either kind; `RemoteIndex.Declarable` refuses it, so it only blocks names. `RemoteIndex.OwningConstraint` identifies a backing index. The diff needs them because a backing index holds its constraint's name against every `CREATE INDEX` and already serves the definition it covers, which are both conditions under which the server silently no-ops a declared index. A consumer filtering rows itself must test that field rather than assume the query excluded them.


### Constraint Diffing

```go
// One plan over both sides: what s declares under c against the database's rows
plan, err := neo4j.Diff(c, s, actualConstraints, actualIndexes, neo4j.WithWarnings(onWarning))
diff := plan.Constraints
```

`Diff` derives the desired constraints, the desired indexes and what the schema owns from `c` and `s`, so the three agree by construction; `s` describes the whole database ([Relationship Constraints](#relationship-constraints)). A zero `Schema` is a programmer error, and `Diff` panics on one. It returns a `Plan` that holds a `ConstraintDiff` and an `IndexDiff`, or a zero `Plan` beside an error: a plain error naming an option `Diff` does not take, or an `Edition` or `TypeConstraints` that is none of its constants, or else a `*diag.ResultError`. That error holds one `E_NEO4J_INVALID_REMOTE_OBJECT` for each break in the remote rows that `Diff` cannot plan from: each row with no name, each name that two or more rows of one kind share, each row whose entity type is not `NODE` or `RELATIONSHIP` in any case, and each property type constraint that reports no property type. A plan pairs, blocks and drops a row by its name, and one server read holds none of these; a constraint and the index backing it share their name. Beside them the error holds the constraint generation's failures; when there are none, the indexes are generated and their failures join, sorted with the rest as every `diag.Result` is, so a constraint failure returns before the index generation runs. The constraint generation's warnings go to `WithWarnings`. A plan is returned only when there is no failure. Index and constraint names share one Neo4j namespace, and a constraint's drop also removes its backing index. A drop that one side needs can therefore remove an object that the other side matched, so one fixed point settles both sides. A schema that declares no indexes has an index half with no `Match`, `Drift`, `Create` or `Unverified`, and each owned index that `RemoteIndex.Declarable` accepts and no drift names is a `Drop`. Rows of both kinds still block creates on either side. Pass every row `ShowIndexes` returns as `actualIndexes`: index rows block constraint creates, so a plan computed without them is wrong on the constraint side too.

`Constraints` has **four** sets: `Match` (identical), `Drift` (a desired constraint a `CREATE` alone cannot realise), `Create` (missing from the database, and blocked by nothing), and `Drop` (in the database but not in the schema, and named by no drift on either side). Every constraint row is compared whole: `ParseConstraints` and `Diff` refuse a TYPE record that reports no `propertyType`.

Each `ConstraintDrift` carries `Blockers`: every database object its `Desired` needs dropped before its create takes effect, at least one. `Blockers` holds `Constraints []RemoteConstraint` and `Indexes []RemoteIndex`, each row as the database reported it, and names each drop target once: a constraint and its backing index appear once. Its `Reason` has one clause per blocker, the realisation's first where the drift pairs one. A NODE KEY that a UNIQUE constraint over its key blocks adds a clause on the data the NODE KEY requires. The producers are:

- a TYPE constraint that pairs with the declaration and enforces other types, a union's members compared as a set, or a constraint that holds the declaration's name under another definition;
- a constraint or an index, on any label, that holds the declaration's name, when the declaration drifts or nothing realises it. A LOOKUP index is one: it can hold any name;
- for a UNIQUE or NODE KEY declaration, a plain RANGE index over its label and properties in its order, under any name;
- for a UNIQUE or NODE KEY declaration, a constraint of the other of those two kinds over its label and properties in its order, which the server refuses to create beside it;
- the constraint that realises the declaration, when a drift on either side needs it dropped. The declaration then leaves `Match` for `Drift` and is created again under its own name.

A blocker can be unowned or of a kind this configuration cannot declare. An object a drift on either side names is never also a `Drop`.

Both halves also carry `Excluded int`: the number of remote objects the plan leaves alone. Such an object is no `Match` or index `Unverified` `Actual`, no `Drop`, and no object whose drop target a drift names or a `Drop` removes. It is on a label or relationship type the schema does not own, or of a kind this configuration cannot declare on its entity type. On the constraint side that is a kind the DSL cannot express, such as a relationship UNIQUE or KEY, a node kind on a relationship row or a relationship kind on a node row, and under the `Community` edition every kind but UNIQUE. On the index side it is every row `RemoteIndex.Declarable` refuses, as the next section lists. So every remote row is in one place only: an `Actual`, a `Drop`, a row whose drop target a drift names or a `Drop` removes, or a row `Excluded` counts. A constraint's backing index shares its constraint's drop target. The count is not drift. In a database shared with other applications a non-zero count is the normal state. It is there so that "0 to drop" does not read as "the database is accounted for". Ownership comes from the schema, so an object that a type deleted or renamed since the last apply left behind is on a label nothing current writes, and one a relation left behind is on a relationship type nothing current writes unless another relation still writes that type: then the type is owned, and a relationship NOT NULL or TYPE constraint no relation declares there is a `Drop` under `Enterprise`, unless a drift names it as a blocker. An object on a label or type nothing current writes pairs with no declaration, and it is a blocker only where it holds a declared name. A caller reporting "in sync" should say how many objects were left out of that claim.

Desired objects pair with remote ones in phases, strongest evidence first: name **and** identity together, then (constraints only) the definition with its properties in the declared order, then identity alone, then name alone. Identity outranks a bare name match deliberately — a remote object whose name matches but whose definition does not is weaker evidence than one that realises the declaration exactly, so claiming by name first would let the misnamed object consume the declaration and leave the exact one reported as an orphan to drop. A constraint's identity sorts its properties, so two remote constraints that differ only in property order share one identity; the declared-order phase gives the declaration the one it would create. `Diff` sorts its own copies of the remote rows by name before pairing, and within a phase the first remaining candidate in that order wins. It refuses two rows of one kind under one name, so the plan does not depend on the order the rows came in. Indexes pair identically, without the declared-order phase: an index's identity keeps its property order already.

Ownership is decided before any of this, by set membership against `cypher.Config.Ownership` in the namespace a row's entity type names — never by a rule applied to a remote object's label string. A schema named `app` does not claim an object labelled `app__legacy__Foo`, written by another tool or by a release before the label rule refused the schema name `app__legacy`, because that label is not in `app`'s set, not because a prefix or segment test excluded it.


### Index Diffing

```go
plan, err := neo4j.Diff(c, s, actualConstraints, actualIndexes)
diff := plan.Indexes

// The ownership the plan was scoped by, for a caller reporting on its rows
owned := c.Ownership(s)
name, ok := owned.Lookup(ri.EntityType, ri.LabelsOrTypes) // ri a neo4j.RemoteIndex
```

`cypher.Config.Ownership` holds the label of every non-abstract type in the import closure and every relationship type those types write, and judges none. `Lookup` reads the labels for an entity type of `NODE` and the relationship types for `RELATIONSHIP`, case-insensitively, and owns nothing under any other value or on a nil `*Ownership`; it returns the first owned name. So a label and a relationship type of one spelling are never mixed. Where `CheckLabels` refuses the schema, the generators and `Diff` emit nothing, and the set still names every label. `Diff` scopes by it rather than by a schema name because ownership cannot be recovered from a label string: a remote label can be composed under another prefix or separator, or written by another tool, so any rule that tries to read a schema back out of a label is satisfied by a label that does not belong to the schema.

`Indexes` has **five** sets: `Match`, `Drift`, `Create`, `Drop`, and `Unverified`. Each `IndexDrift` carries `Blockers`, as a `ConstraintDrift` does: every database object its `Desired` needs dropped before its create takes effect, at least one, each drop target once. The producers are:

- a vector index that pairs with the declaration and differs in dimension or similarity, an index that holds the declaration's name under another definition, or a paired index in a state that serves no queries and will not recover (`FAILED`);
- an index of any kind, on any label, that holds the declaration's name, a constraint's backing index and a LOOKUP index included;
- a plain index over the same label, kind and properties in the same order, under another name;
- a constraint with no backing index that holds the declaration's name, in `Blockers.Constraints`;
- the index that realises the declaration, when a drift on either side needs it dropped. A `FAILED` backing index that serves the declaration is its first blocker. An online or `POPULATING` one is no blocker: when the plan drops its constraint, the declaration is a `Create` unless another blocker makes it a `Drift`.

An index with a non-empty `OwningConstraint` is a constraint's backing index, which only that constraint's drop removes. A drift names a constraint and its backing index once. Two drifts can name one drop target, so the apply drops each target once. Composite property order is significant, a deliberate divergence from the constraint side: a same-set/different-order remote index is a distinct index — create, and drop if `RemoteIndex.Declarable` accepts it, when its name differs too, and drift when it holds the desired index's name (a `CREATE INDEX ... IF NOT EXISTS` under a name an index already holds is a silent no-op). A schema-owned remote index that `RemoteIndex.Declarable` accepts, that no declaration takes and that no drift names is a drop.

A constraint's backing index can serve the definition of a declared index that pairing left without a row of its own. While the plan keeps that constraint, the backing index is the declaration's `Actual` in `Match` where it serves queries and in `Unverified` where it is `POPULATING`, and the first blocker of the declaration's `Drift` where it is `FAILED`. The server accepts the declared index's create beside such a backing index as a no-op. When the plan drops the constraint of an online or `POPULATING` backing index, as a blocker or as a `Drop`, the declared index is a `Create` unless another blocker makes it a `Drift`. A `FAILED` backing index is dropped by dropping its constraint. Where a declaration realises that constraint, the constraint is a `Drift` too, and the apply creates both again.

Fulltext rows participate in that classification exactly as range and vector rows do — **with one exclusion**: a multi-label fulltext index (`FOR (n:A|B)`) is a shape no per-type annotation can declare, so it is never matched, never dropped, and never treated as serving a single-label declaration's definition (the server creates the declaration beside it); it is counted in `Excluded` unless its **name** blocks a `CREATE`, which it does for every declaration of that name that drifts or that nothing else realises.

The declarability rule behind the plan's index half is exported in two forms, for a consumer that classifies remote rows itself:

| Function | Description |
| -------- | ----------- |
| `DeclarableIndexType(remoteType)` | Whether a remote index type string names a kind the DSL can declare (RANGE, VECTOR, FULLTEXT, case-insensitively) |
| `RemoteIndex.Declarable()` | The whole rule: a declarable kind, at most one label, no owning constraint, and entity type NODE |

`Diff` applies the method. The kind-only function is the half a consumer wants when it enforces its own ownership and entity-type rules — adopting the full rule instead is a behavior change, not a subset, because the label-count guard and the ownership guard answer different questions. The constraint-side counterpart is unexported and takes the `cypher.Config`, because edition gating is part of its answer; the two are not parallel by design.

`Unverified` holds indexes that exist on both sides but whose definition could **not** be compared — the database reported no vector setting the index declares (the reason names which setting was unread), as for a VECTOR index created without `vector.dimensions`, which every supported server accepts and reports with no dimension, or the index is still `POPULATING`. A setting the database did disclose and that disagrees outranks a second setting being unreadable, so a demonstrably wrong dimension is reported as drift rather than downgraded to unverified. They are neither confirmed in sync nor confirmed drifted. A drift gate must therefore treat a non-empty `Unverified` as an incomplete check, not a pass:

```go
diff := plan.Indexes
inSync := len(diff.Drift) == 0 && len(diff.Create) == 0 && len(diff.Drop) == 0 &&
    len(diff.Unverified) == 0 // omitting this reports an unchecked index as verified
```

Two remote indexes sharing one semantic identity (an operator-created index alongside the schema's own) are told apart by name — the schema's own index carries the name `cypher.Config.Indexes` emits — so the redundant one is reported rather than absorbed, and which is which does not depend on the order the server returned rows in. The constraint side gives the same guarantee.


### Applying a Diff

A `Plan` converges in one apply, in this order:

1. Drop every object that a constraint drift or an index drift names among its `Blockers`, once for each drop target. Drop each of `Blockers.Constraints` with `cypher.DropConstraintStatement` and each of `Blockers.Indexes` with `cypher.DropIndexStatement`. An index with a non-empty `OwningConstraint` is removed by dropping that constraint. Drop each `Drop` the caller applies in this step too.
2. Create every constraint in `Constraints.Create` and every constraint drift's `Desired`.
3. Create every index in `Indexes.Create` and every index drift's `Desired`. An index created before a constraint whose backing index serves its definition makes the server refuse that constraint.

A `Drop` is optional, but one that is applied runs in step 1: a declared index that a dropped constraint's backing index served is a `Create`, and its create is a no-op while that constraint stands. A constraint's create succeeds only when the data meets it, and a refused create after step 1 leaves the label or relationship type without the dropped object's guarantee, so check each create's precondition against the data before step 1:

| Kind | Precondition |
| ---- | ------------ |
| UNIQUE | No two nodes on the label hold one tuple of the properties |
| NOT NULL | Every node on the label holds the property |
| TYPE | Every value of the property on the label is of the declared type |
| NODE KEY | The UNIQUE and the NOT NULL preconditions, for every key property |
| relationship NOT NULL | Every relationship of the type holds the property |
| relationship TYPE | Every value of the property on the type's relationships is of the declared type |


## Go Source Generation

The `schema/gogen` package generates Go source from a schema: one struct per type, named Enum/DataType types, a generated `Date` type, `EDGE_` association structs, a `Graph` aggregate, and the embedded schema source. Like `schema/cypher` and unlike `neo4j` above, gogen has no instance-data path — it is schema-in, bytes-out. Generated output is stdlib-only (it imports at most `time` and `encoding/json`).

### Generation

```go
func Marshal(s schema.Schema, opts ...Option) ([]byte, error)
```

```go
data, err := gogen.Marshal(s, gogen.WithPackageName("model"))
```

`Marshal` takes a schema a load returned, including one loaded under `schema.WithSyntheticRoot`: `Schema.ModuleRoot()` reports the synthetic root, so the emitted keys are relative to it exactly as a disk load's keys are relative to its module root (see [Imports](#imports) for how each key is derived).

### Options

| Option | Description |
| ------ | ----------- |
| `WithPackageName` | Override the generated package name (default: derived from the schema name; a derived keyword, predeclared identifier such as `nil`, `string` or `len`, `main` or `init` takes a `_` suffix). The name must be a Go identifier that is not a keyword and not `_`; `Marshal` refuses any other, the empty name included, with `ErrInvalidPackageName`, and `CheckPackageName` applies the same rule before a schema is loaded |
| `WithInitialisms` | Extra acronyms (e.g. `"JWT"`, `"OIDC"`) upper-cased wholesale in exported Go identifiers; merged with the default golint set, matched case-insensitively. An acronym is one or more letters, since a word of a name holds nothing else; `Marshal` refuses any other, the empty one included, with `ErrInvalidInitialism` |

`WithInitialisms` is how a downstream generator injects its own domain vocabulary, so domain acronyms live at the call site and never in yammm. gogen's default set is golint's `commonInitialisms` list less `utf8`, which holds a digit and so could never match (`id`→`ID`, `url`→`URL`, `json`→`JSON`, …).

### Type Mapping

| Constraint kind | Go type | Named type emitted? |
| --------------- | ------- | ------------------- |
| `String` / `UUID` / `Pattern` | `string` | — |
| `Integer` | `int64` | — |
| `Float` | `float64` | — |
| `Boolean` | `bool` | — |
| `Timestamp` | `time.Time` | — |
| `Date` | `Date` | **yes** — `type Date struct{ time.Time }`, with a JSON codec in `"2006-01-02"` |
| `Vector` | `[]float64` | — |
| `List<T>` | `[]<elem>` | element via the same mapper |
| `Enum` (inline) | `string` underlying | **yes** — `type <Type><Field> string` + value consts, at any List depth (`List<Enum[…]>` → `[]<Type><Field>`); on an edge property the owner is the `EDGE_` struct (`EDGE_Person_works_at_CompanyRole`); the inline enum element of a List DataType is `<DataType>Element` (`type Tags = List<Enum[…]>` → `type TagsElement string` + consts, `type Tags []TagsElement`) |
| DataType (`type X = …`) | the underlying's Go type | **yes** — `type X <underlying>` (an Enum DataType also emits value consts); a DataType over `Date` or `Timestamp` is `type X struct{ time.Time }`, one over `Date` with the `Date` codec |

The library stores a `Date` as `"2006-01-02"`, and the validator reads that text; a bare `time.Time` cannot decode a `Date`. The generated `Date` type embeds `time.Time`, so every `time.Time` method but `MarshalJSON` and `UnmarshalJSON` is promoted (an existing `.Format(…)` caller compiles unchanged), a value is built as `Date{Time: t}`, and its own `MarshalJSON`/`UnmarshalJSON` exchange the stored text. `MarshalJSON` refuses a year outside 0 to 9999, which `UnmarshalJSON` could not read back. The validator reads a generated `Date` or temporal DataType only through JSON or as its `.Time`: the value itself draws `E_TYPE_MISMATCH`, whose message says to pass `.Time`. A `Timestamp` stays `time.Time`, whose own codec exchanges RFC 3339 with nanoseconds, the stored text. It decodes and encodes every text the validator stores as written: the validator stores only text `time.Time` writes.

A named DataType is rendered faithfully in every position — scalar field, list element at any depth (`List<FipsCode>` → `[]FipsCode`, `List<List<FipsCode>>` → `[][]FipsCode`), the element of a List DataType (`type Codes = List<FipsCode>` → `type Codes []FipsCode`), edge property, and `_target_` primary-key field — never degraded to its primitive. The generated `Date` type is rendered in the same positions: `List<Date>` → `[]Date`, a `Date` primary key → `Date` in its `_target_` field. A List of a temporal DataType names that DataType, as any List of a DataType does: with `type Day = Date`, `List<Day>` → `[]Day`.

### Field and Relation Rules

- **Optional scalar** → pointer + `,omitempty` (`*string`, `*int64`, `*time.Time`, `*Date`); driven by `Property.IsOptional`.
- **Optional `List`/`Vector`** → the slice stays nilable (no extra pointer) + `,omitzero`: a nil slice is left out and a present empty list is written as `[]`, because the library keeps an empty list apart from an absent one and `,omitempty` would drop it. `encoding/json` reads `,omitzero` from Go 1.24; a consumer built below it writes a nil slice as `null`, which instance validation reads as an absent optional.
- **Association** → the owner-qualified edge struct: `*EDGE_<Owner>_<field>_<Target>` (single) or `[]*EDGE_…` (many), never the target type directly.
- **Composition** → `[]*<Child>` for **every** multiplicity, `(one)` included: an instance document holds an array for a `(one)` composition too, and a composition cycle rendered as a value type would be an illegal recursive Go type. A cycle loads only when one of its links is optional; one whose every link is required is `E_COMPOSITION_CYCLE` at load.
- **A relation field** takes a property's rule by its Go kind. A required relation carries no option, so an unset one is written `null`, which instance validation reads as the relation left out: a required composition is then refused at validation (`E_UNRESOLVED_REQUIRED_COMPOSITION`), and a required association at `graph.Check` (`E_UNRESOLVED_REQUIRED`). An optional composition and an optional `(many)` association, each a slice, carry `,omitzero`, so a present empty list is written `[]`; an optional `(one)` association, a pointer, carries `,omitempty`.
- **JSON tags** preserve the yammm property or relation field name verbatim; Go field names are the mapped CamelCase identifiers. Two fields of one struct whose identifiers meet each take `Field_` and their wire key (`Field_foo_1` and `Field_foo1` for `foo_1` and `foo1`), an `EDGE_` struct's `_target_` key field included.
- **Inheritance is flattened** — each struct carries its own and inherited properties and relations as direct fields (own-first ordering); no Go embedding.

### Structural Output

- **Struct per type** (including abstract and part types). A type's doc comment carries through as its struct's Go doc comment, and a property's, an edge property's included, as its field's; a data type's, a relation's and the schema's own are not written. The text is the loaded schema's, whose continuation lines lost the indentation they all share, byte for byte, when the parser read the comment (see [Comments](SPEC.md#comments)), so layout that indents every continuation line alike makes no code block; lines whose indentation differs at its first byte, such as a tab on one and spaces on another, share none and keep theirs, which the Go doc-comment formatter reads as a code block, or as a list when the first starts with a list marker (`-`, `*`, `+`, `•`, or a number and `.` or `)`). `Marshal` formats its output with `go/format`, and the toolchain that builds its caller decides what that does to a doc comment: Go 1.26 rewrites every one as go/doc reads it, and Go 1.27 a type's alone, leaving a field's as written. A comment that holds a line Go would read as a build line, such as `+build ignore`, is left as written on both. A rewritten comment can differ from the schema's words: a code block gains a blank `//` line before it, and after it when text follows; a list is indented again and its markers written `-` or `<n>.`; a one-line paragraph that reads as a heading, such as `Overview` between two paragraphs, gains `# `; and in text, each pair of backquotes outside a run of three becomes an opening curly double quote and each pair of single quotes a closing one.
- **`EDGE_<Owner>_<edge>_<Target>` structs** for associations — that spelling is the struct's bare one, from its owner's and its target's names (see [Names](#names)) — carrying the target type's primary keys as `_target_<pk>` fields with the association's own properties beside them, the shape an instance document gives an edge. (An association whose target type has no primary key is rejected: the edge would have no `_target_` fields to identify a target node.)
- **`Graph` aggregate** — one slice field per concrete type the entry schema can name, named by the type's Go name, bare or exact (see [Names](#names)), so it moves when that name moves, tagged `,omitempty` and keyed by its `schema.AddressableTag`, the name an instance document keys a type's array by: the bare type name for the entry schema's own types, `alias.Name` for a directly imported one, so `encoding/json` decodes a document `yammm check` reads into it once the document holds no leading byte order mark and none of JSONC's comments and trailing commas, which `encoding/json` refuses. A type the entry schema reaches only through another import has no such name and takes no field; its struct is still emitted, as every type in the closure is.
- **`SerializedSources` / `SerializedEntry`** — the embedded-source surface, emitted identically by every generated package whatever its source count: `func SerializedSources() map[string][]byte` returns every source the schema's load held, by key, and `const SerializedEntry` names the entry key. They read an unexported package-level store, so the identifiers a consumer sees do not vary with how many files a schema spans. A `SchemaHash` const carries the structural hash. The embedded source is **guaranteed re-loadable through the recipe the file prints**: `Marshal` re-loads the store exactly as emitted, under a synthetic root, which reads no disk, and returns the bytes only when the `StructuralHash` matches, so a non-re-loadable model is a generation error, never a silent claim.

### Names

Every top-level declaration shares one Go package-block namespace. A schema names each type, data type, `EDGE_` struct, inline enum, List element enum and enum value constant, and the exported names gogen emits or once emitted (`Graph`, `SchemaHash`, `SerializedSources`, `SerializedEntry`, `SerializedModel`, `SerializedModelEntry` and `Date`) are reserved. The unexported declarations gogen adds (`serializedSources`, `marshalDate` and `unmarshalDate`) start in lower case, so no exported spelling meets them. Each entity has a bare spelling, built from the names as the schema writes them: a type's or data type's name as an exported identifier under the initialisms, `EDGE_<Owner>_<edge>_<Target>`, `<Owner><Field>` for an inline enum (its owner being a type or an `EDGE_` struct), `<DataType>Element`, and an enum's bare spelling followed by the value as an exported identifier (`"a-b"` gives `AB`). An entity takes its bare spelling when no other entity and no reserved name has that spelling. Otherwise every claimant takes its exact spelling — a word naming its family, `_`, and its identity's parts joined by `__`, each part with every rune other than a letter or digit written `_<hex>_`, save the enum part of a value constant, which the table states:

| Family | Exact spelling |
| ------ | -------------- |
| type | `Type_<schema>__<Name>` |
| data type | `DataType_<schema>__<Name>` |
| `EDGE_` struct | `Association_<schema>__<Owner>__<RELATION>` |
| inline enum on a type | `Enum_<schema>__<Owner>__<field>` |
| inline enum on an edge property | `AssociationEnum_<schema>__<Owner>__<RELATION>__<field>` |
| List element enum | `Element_<schema>__<DataType>` |
| enum value constant | `Const_<its enum's exact spelling>__<value>` |

Two schemas' `Region` are `Type_geo__Region` and `Type_common__Region`; `Url` and `URL`, which the initialisms map to one name, are `Type_geo__Url` and `Type_geo__URL`, and a data type `Uri` and a type `URI` are `DataType_geo__Uri` and `Type_geo__URI`; a type named `Graph` is `Type_geo__Graph`. A bare spelling either starts `EDGE_` or holds `_` only after a digit or an `X` and before a digit, and an exact spelling holds `_` directly after its word, so no bare spelling is an exact one; and an exact spelling reads back to one family and one identity. A name therefore depends on the set of claims, never on declaration or import order, and adding a declaration never hands a name to another entity: it can only move a claimant from its bare spelling to its exact one.

### Imports

gogen handles schemas with `import`s too: the full import closure is flattened into one self-contained package, named by the rule [Names](#names) states. Embedded source keys are the names the re-load registers each source under, never absolute generation-machine paths, so the output of a generator one Go toolchain builds is byte-reproducible across checkouts and CI runners. The entry keys by its path under the load's recorded module root (`Schema.ModuleRoot()` — for a plain `Load` the `WithModuleRoot` value when given, then the directory of the nearest ancestor holding a `yammm.mod` and failing that the entry file's own directory, the canonicalized `WithModuleRoot` root for `LoadSourcesWithEntry`, and the synthetic root under `WithSyntheticRoot`), compared as an identity, so a root spelled with a decomposed character keys as its sources do, and an entry outside the root keys with leading `..` segments. A file entry loaded with no root keys against its own directory, or, when the re-load cannot read every key and import under that directory, against the nearest ancestor under which it can, so that no import climbs above the re-load's root. A `LoadString` source has no root and keys by the base name it was loaded under, split at either separator and written in NFC; a name with no base, such as `.`, names no file and is refused. Every imported source keys by the text that imports it, resolved against its importer's key by the loader's own rule — so an import through a symlinked directory (`lib -> real`, `import "lib/dep"`) keys as `lib/dep.yammm`, not by where the link resolves. The module root is therefore an input to the generated bytes alongside the schema, the options, the yammm version and the Go toolchain that builds the generator: committing a `yammm.mod` above a schema moves the keys for an otherwise unchanged generation, and a generator that passes the root explicitly sees no change. `Marshal` refuses two layouts a load accepts, naming the paths, because no store re-loads them: one source imported by two paths under two keys, and two sources taking one key (a relative import through a symlink reads the link target's neighbour on load and the key's text on re-load). It also refuses a key the re-load's rule refuses, a source with no path relative to the root, such as one on another drive, because a key is never a generation-machine path, and a `LoadString` name with no base, which names no file. Before returning, it verifies the store re-loads hermetically through the recipe the generated file prints, under the synthetic root named there.

Re-load under a synthetic root:

```go
s, err := schema.LoadSourcesWithEntry(ctx,
    gen.SerializedSources(), gen.SerializedEntry,
    schema.WithSyntheticRoot("embedded://app"))
```

The synthetic root is the recipe: it keeps the re-loaded type identities free of any working directory, checkout or mount point (see [Synthetic source identities](#synthetic-source-identities)). Any root `WithSyntheticRoot` accepts serves; `Marshal` verifies the one the generated file prints, and the package's tests re-load under another the store of every fixture that has a golden.

**Removed in v0.13.0.** The shape-dependent `SerializedModel` and `SerializedModelEntry` declarations, and their `LoadString` / `LoadSourcesWithEntry`-with-`"."` recipes, are gone. Regenerate; every hand-written call site should already read the pair above, which v0.12.3 added.

### Validation

Generated source is run through `go/format` until a pass writes it back unchanged, at most eight passes, and then type-checked with `go/types` before return, so duplicate declarations, unused imports, and undefined references surface as generation errors rather than broken Go. The type-check uses a hermetic stub importer for `time` and `encoding/json`, declaring exactly what generated code calls, so `Marshal` needs no Go toolchain, GOROOT, or build cache at runtime.

### CLI

```text
yammm gen --to go <schema.yammm> [--package <name>] [--output <path>] [--initialisms JWT,OIDC] [--module-root <dir>]
```

The `gen` command loads the schema (resolving imports), generates Go, and writes it to stdout or the `--output` path. A `--package` value `WithPackageName` refuses, and an `--initialisms` acronym `WithInitialisms` refuses, is a usage error (exit 2), judged before the schema is loaded.

## Markdown Documentation Generation

The `schema/markdown` package generates a Markdown reference document — a Mermaid class diagram plus per-type sections — from a schema, giving every schema a canonical, regenerable documentation artifact. Like gogen it is schema-in, bytes-out — no instance-data path, plain `error` — and its one third-party module is `github.com/yuin/goldmark`, the CommonMark parser it reads a doc comment's raw HTML, the block a doc comment leaves open, the document's headings and its own output with.

### Generation

```go
func Marshal(s schema.Schema, opts ...Option) ([]byte, error)
```

```go
doc, err := markdown.Marshal(s)                                  // full document
doc, err := markdown.Marshal(s, markdown.WithClassDiagram(false)) // no class diagram
doc, err := markdown.Marshal(s, markdown.WithClassMembers(false)) // diagram without member lines
```

`Marshal` takes a schema a `schema.Load*` function returned.

### The Emitted Document

One document per invocation, covering the entry schema plus its whole import closure:

- **Title + schema doc** — `# Schema <Name>`, then the schema's doc-comment as its author wrote it, its raw HTML escaped to text.
- **Class diagram** — a `## Class Diagram` heading, then one Mermaid `classDiagram` fence over the entire closure. Classes carry each type's **own** members as `name KindLabel` pairs (named DataTypes show their name; constraint detail stays out of the diagram) — `WithClassMembers(false)` drops the member lines and keeps the classes, stereotypes and edges; an abstract type carries `<<Abstract>>` and a part type that is not abstract `<<Part>>`; edges are `Parent <|-- Child` for inheritance and DSL-labeled `Owner --> Target : NAME (mult)` / `Owner *-- Child : NAME (mult)` for each type's own associations and compositions — inherited structure is conveyed by the inheritance edges, not redrawn. A class id is the display sanitized to ASCII letters, digits and underscores, with every `direction` in it written `direc_tion` — Mermaid reads a line ending in `direction` before a line starting with a direction keyword as one direction statement — and two displays that sanitize to one id stay two classes, the later suffixed `_2`, `_3`, …. A class whose id differs from its display emits the form `class common_Region["common.Region"]`; Mermaid namespaces are deliberately not used (some Markdown renderers do not support them in class diagrams). **The labelled form needs Mermaid 10.1.0 or later**, the oldest release the `mermaid` test below runs; Mermaid 9 fails it with a lexical error. An imported type is always labelled, and an entry-schema type only when its id differs from its name, so an import-free schema in which no id differs renders on Mermaid 9. When the emitter has written a labelled class it says so in the document: one sentence under the `## Class Diagram` heading, before the fence — *This diagram uses Mermaid's labelled class form and needs Mermaid 10.1.0 or later.* A document with no labelled class carries no such sentence. The generator writes a diagram of any length and splits none. Mermaid's default `maxTextSize` is 50,000 characters, and Mermaid shows its size message in place of a longer diagram; `WithClassMembers(false)` shortens the text.
- **Type sections** — a `## Types` heading, then one `### <TypeName>` per type in declaration order: a badge line (`*Abstract type*` / `*Part type*` / `Extends: [Parent](#parent)`), the doc-comment, then a **flattened property table** (Property | Type | Modifiers | Description) over the full inheritance chain — the Type column renders each constraint's DSL form (`String[1, 100]`, `List<FipsCode>`), each string in it a literal the loader reads back as its value, with a character that does not print written as an escape, and inherited rows carry `from <Owner>` in Modifiers. Associations and compositions follow as DSL-notation bullets with linked targets, an inherited relation carrying the same provenance as a ` — from <Owner>` marker; a relation's doc-comment nests as an indented block under its bullet, and its edge properties as a sub-table. A bullet is `-` and three spaces, so what nests under it starts at column 4, a tab stop, and a doc comment there reads as it does at column 0, a tab in it included.
- **Invariants** — the failure message as a bullet, written as a quoted Go string literal and escaped for Markdown (an inherited invariant carrying the ` — from <Owner>` marker), the doc-comment beneath, then the declaration source in a `yammm` fence extracted via the invariant's span, laid out as written: each continuation line loses as much of the white space up to the declaration's column as it starts with, and keeps the rest, and a CR LF or a lone CR is a line end. The span starts at the `!`, so the doc comment, which renders separately, is not in the fence.
- **Data Types** — a Name | Definition | Description table for each schema that declares a data type.
- **Imported schemas** — one `## Schema <Name> (imported as <alias>)` section per import in closure order (transitive imports, which have no entry alias, head as plain `## Schema <Name>`), the schema's doc-comment beneath the heading when it has one, then its type sections and data types.

**A type is named the way the entry schema names it** — in its heading, every link to it, the `from <Owner>` markers and the diagram: the bare name for a type the entry declares, the entry's own tag `<alias>.<TypeName>` for one it imports directly (the tag `schema.AddressableTag` returns, which is how a data file names it), and `<TypeName> (<schemaName>)` for one it reaches only through another import, which has no tag. **Every heading GitHub anchors takes the anchor GitHub gives it**, within the limit this paragraph ends with: its slug — the text lowercased, every character but letters and other alphabetic characters, marks, decimal digits, connector punctuation, hyphens and the two join controls U+200C and U+200D removed, spaces made hyphens — suffixed `-1`, `-2`, … when an earlier heading took it. A Markdown heading inside a doc comment takes an anchor too, and no doc comment writes raw HTML (below), so the document's headings are its Markdown headings. When a doc comment written as a block holds what a Markdown heading needs (a `#` or a line of `=` or `-` alone), the generator reads the emitted document with a CommonMark parser and allocates over every heading it reads, in document order, the generator's own at their places among them. A doc comment leaves nothing open, so the read holds every heading the generator wrote, and one it does not hold is a generator bug that `Marshal` returns as an error. With no such doc comment the document is not read: its headings take the anchors the generator gives them as it writes them, and a heading lost to a doc comment draws no error. So each link lands on the heading it names: two headings that slug alike each keep a working link, and a type named `Types` links to its own heading rather than the `## Types` section. The limit: the document is read with goldmark, not with GitHub's cmark-gfm, so where they read a doc comment's text in two ways, a link can land on another heading.

**Doc-comment text is written as the Markdown its author wrote, save its raw HTML**: a link, table or heading inside it is the author's own and is not checked. A description cell holds the text as inline Markdown (below) and is checked only for a line break, which the fold never writes. The text is the schema's documentation, whose continuation lines lost the indentation they all share, byte for byte, when the parser read the comment (see [Comments](SPEC.md#comments)), so layout that indents every continuation line alike makes no indented code block; lines whose indentation differs at its first byte, such as a tab on one and spaces on another, share none and keep theirs. Its lines are joined by LF and none ends in a space or a tab, whichever line ends the schema file holds, so a backslash that ends a line is the one hard line break a doc comment writes outside a description cell. **A doc comment's raw HTML is text**: the `<` that starts each raw HTML span and each HTML block a CommonMark parser reads in it is written `\<`, so the HTML shows as its text on GitHub, save where GitHub reads the comment otherwise (below), no element, comment or attribute value the comment opens takes the generator's text after it, and no heading element, `select` element or raw-text element of the author's reaches the document. GitHub reads a `www.` link or a URL up to white space or a `<`, a backslash included, so where a `<` follows `www.` or `://` with no white space or other `<` between, the byte after the `<` is escaped instead: a backslash before punctuation, and a letter as its character reference, as in `<&#98;>`. An escaped tag's text reads as Markdown, which can hold raw HTML of its own, as the lines of an HTML block do, so the comment is read again after each round of escapes until the parser reads no raw HTML in it. Each round escapes every raw HTML start the parser reads. An escape that a code span or a code block of the last read then holds would show there, and is undone, since its `<` is code. An escape stays and shows where its line, unescaped, opens an HTML block that ends a paragraph: an escaped HTML block can join the paragraph before it, so a code span can hold such a line's escape. The escape finds raw HTML as goldmark reads the comment, and where GitHub's cmark-gfm reads it otherwise, the HTML can reach the document, as with a `www.` link or a URL that GitHub reads on through a backslash, a `*` or a backtick to a `<`, and a tag that starts an HTML block for one parser and not the other, as `source` and `search` do. A code span and an autolink are left as they are, and a `<` that starts no HTML, as in `<issue_id>`, is text already. A fenced code block a doc comment leaves open is closed at the end of that comment's block with the line a CommonMark parser reads as its end. The generator's own fences are sized past any backtick run in their body. **Every other text the schema supplies renders literally under GitHub-flavored Markdown**; outside a code span, the empty HTML comment that splits each colon (below) splits a `:shortcode:` too. A code cell — a property's name and Type, a data type's name and Definition — shows its text byte for byte: a code span with each pipe escaped, or, for text holding a backtick, a backslash before a pipe or a line break, a `<code>` element whose Markdown-significant characters are entities, each pipe written `\|` and each line break `<br>`. A description cell holds the doc comment's text on one line, and a table cell is inline Markdown: no block of the comment is a block there, so a heading, a list, a quote or a table shows as its characters, a fence of backticks reads as a code span, and Markdown between the tags of an HTML block is live. The text folds to one line of inline text, read as cmark-gfm, GitHub's parser, reads it. The `<` that starts raw HTML is escaped as in a block, and the text after it is read on as Markdown. A line break inside a code span or an autolink folds to a space, and the white space that starts the next line goes. So does one in an inline link's `(destination title)` tail, save one inside the destination or the title, whose value holds it: that one is written as the character reference `&#10;`. Any other line break folds to `<br>`, the white space that starts the next line dropped. A `<br>` is punctuation where the line break was white space, so a space stays beside it after a `*`, `_` or `~` no backslash escapes and before a line that starts with one or with `www.`. A `www.` link or a URL that GitHub's autolink extension reads where no link's text is open is written as it is, its brackets and a backslash that ends it included. In the fold, the `(` after a link's text whose tail does not form is written `\(`, so the cell reads no tail there either. An unescaped backslash that ends a line before a line of text is the hard break it writes and gives way to the `<br>`; one that ends a line before a blank line is doubled before the `<br>`, so it shows as one backslash. In the fold, the `<` of a declaration that nothing ends (`<!DOCTYPE html` with no `>` after it) is escaped too, so the `>` of a `<br>` does not end it. A pipe after an even run of backslashes gains one, so the row keeps its cells. The table then drops one backslash before a pipe, inside a code span too, so a code span that holds a pipe is written as a `<code>` element, whose text is written as a code cell's is, and shows every character. A schema name, an invariant message, the name or import tag the entry gives a type, and a type reference are escaped for Markdown. GitHub reads a `www.` host, a URL and an email address as a link even through a backslash escape or an entity code, so an empty HTML comment (`<!---->`), which a browser does not show, splits each colon, each `@` and each dot that directly follows `www`, in any case, in text escaped this way and in a `<code>` cell. GitHub reads a pair of dollars outside code as math, and a backslash does not stop it, so each dollar in text escaped this way is written inside a `<span>`. A `<code>` cell keeps its dollars: GitHub reads no math inside a `<code>` element. A Mermaid class label writes every character but an ASCII letter or digit, a dot, and an underscore between two ASCII letters or digits as an entity code (`#32;` for a space), which Mermaid decodes when it renders — Mermaid 11 reads a label as Markdown, and Mermaid's render rewrites the sequences it uses as entity placeholders. An edge label and a member line hold schema identifiers and the generator's words: each writes a double quote as `#quot;`, and the number sign, colon, semicolon, percent sign, `<`, `>` and `&` as `#35;`, `#58;`, `#59;`, `#37;`, `#60;`, `#62;` and `#38;`, so the multiplicity `one:many` labels an edge `one#58;many`.

### Validation

Output is deterministic: the same schema, the same `Marshal` options, the same yammm version and the same build — the Go release that builds the generator and the module versions the build selects — give the same bytes, across runs and checkouts, so generated documents can be committed and drift-checked by regenerate-and-diff. The document is a versioned surface, whose tiers the [Versioning Policy](#versioning-policy) states. Before returning, `Marshal` checks the structure it wrote. It reads the document with each doc comment replaced, a block by a one-word paragraph and a description cell by an empty cell, with a CommonMark parser (`github.com/yuin/goldmark`, with GitHub's extensions), so the verdict is about the generator's own text and no doc comment decides it: no block is left open at the end, the headings read are the ones it wrote and no other, each a top-level heading of its level that reads as the text it meant and holds an anchor that is its slug or a numbered form of it and that no other heading holds, the links read are exactly the internal links it wrote, each to such a heading, with no other link, autolink or image and no raw HTML but the tags it writes (`<code>`, `</code>`, `<br>`, `<!---->`, and `<span>` and `</span>` round a dollar), every table it wrote reads with its columns and rows, and the class diagram reads as a fenced code block each of whose lines is a form the emitter writes, a subset of Mermaid's class-diagram grammar and stricter than it, read with each entity code replaced as Mermaid's render replaces it — a failure is a generator bug returned as an error, never emitted output. No schema is refused for its names or its doc-comment text: the escapes above keep every schema-supplied text in a form the check accepts, and the check reads no doc comment. A test behind the `mermaid` build tag hands every golden's diagram to Mermaid 10.1.0, 11.17.2 and 12.0.0 and requires each to parse the classes, labels and relations the schema states. It reads what Mermaid's parser holds, not the SVG Mermaid renders, and no render is tested. A class label keeps its dots, so a label that starts `www.`, as that of a type imported under the alias `www` does, reads as a link under Mermaid's `htmlLabels: false`.

### CLI

```text
yammm gen --to md <schema.yammm> [--no-class-diagram] [--no-class-members] [--output <path>] [--module-root <dir>]
```

`--to` takes `md` spelled so: `markdown` and `MD` are usage errors. Per-target flag enforcement extends to the md target: `--no-class-diagram` and `--no-class-members` are rejected for other targets, and go-only flags are rejected for md.

## Formatting

Canonical formatting is what `yammm fmt` writes and what the language server returns for `textDocument/formatting`. Both run the module's internal formatter, so the rules below are the command's and the editor's; no package another module can import formats a schema.

The formatter returns no output in two cases.

- **The source fails to parse** — the parser's grammar does not match its tokens, or a string holds an escape the language does not have (malformed digits, or a surrogate code point), save in an invariant expression or an annotation argument, which format as written. A source that parses but that a load refuses formats successfully: inverted bounds, a relation name the language refuses, a character the source rules refuse inside a comment or a literal, or an escape whose value is not UTF-8.
- **The output would not preserve the source.** Whitespace, a trailing comma before `]` or `{`, and a leading byte order mark are the only things the formatter may change, and inside a block comment only the white space that is not the comment's documentation. After phase 5, when the output differs from the input with its line ends made LF, the two token sequences are compared with those set aside, every comment's text line by line, and every block comment's documentation as the parser reads it. On a mismatch the formatter refuses: the defect is the formatter's, never the input's. An input already formatted is returned unchanged and costs no comparison.

The CLI reports a parse failure as the positioned `E_SYNTAX` diagnostic, in the file it read, and exits with `ExitValidation`. A path no source identity names, such as one that is not valid UTF-8 once its `..` elements are taken on the text, or one that resolves past the host's path limit and whose links reach no descriptor path, is named by its quoted spelling (`strconv.Quote`). It maps a refusal to `ExitRuntime`, leaving the file unchanged. The LSP returns no edits for either, and logs a refusal as a warning.

Before phase 1, line endings normalize to LF: CRLF and a lone CR both become LF, so `yammm fmt -l` lists every CRLF file it formats. A leading UTF-8 byte order mark is no token, so the output never carries a leading one and `-l` lists a marked file the same way; a mark inside a comment or a literal is written back where it stands.

The formatter then applies a five-phase pipeline:

1. **Token-stream rewriting:** canonical spacing between tokens and indentation normalization, a type's head through `extends` on one line and the `[` of a property's, an edge property's or a datatype alias's enum on the line of its `Enum`, unless a comment stands between them, that enum's value lines inside its `[` and `]` and an `extends` clause's parent lines one level deeper than the line that opens them, as phase 3 writes them wrapped, and each file-scope declaration (an import, a datatype alias, a type), a datatype alias's or a type's doc comment first (an import takes none), and each member of a type body (a property, a relationship, an edge property, an invariant, a `@@` annotation) begins a line; a member's doc comment written at the end of the line before it stays there — **except inside invariant expressions**, whose regions keep the author's own spacing between tokens (a continuation line's leading indentation is still normalized)
2. **Blank line collapsing:** removes excess blank lines while preserving section breaks, and *inserts* one after the schema header and after the last import when the following line is not already blank
3. **Line wrapping:** lays out each enum — a property's, an edge property's or a datatype alias's — and each `extends` clause by its joined form, its values or parents on one line without a trailing comma: on one line when that line fits 100 display cells, where a tab counts as 4 and an East Asian wide or fullwidth rune as 2, and otherwise one value or parent a line. One rule decides for a list written on one line and one written over several, so the output is laid out the same again; a list written on one line that fits is left as written, a trailing comma included. A construct that holds a blank line or a comment on any of its lines but the last keeps its lines as written, re-indented, because a joined comment would stand in front of everything after it and a blank line is a section break. A trailing comment on its closing line ends the joined line. A wrapped property's modifiers and annotations follow the closing `]`. A long invariant written on one line wraps at its top-level logical operators; a multiline invariant is never collapsed or wrapped again
4. **Column alignment:** pads the member-name column, measured in display cells, so the column after it lines up — the type for a property, the multiplicity for a relationship (its target when it has none), the `=` for a datatype alias — and aligns trailing inline comments. It runs over contiguous runs of one member kind — properties, relationships, and file-scope datatype aliases. A line joins a run when the parse tree places a property, an edge property, a relationship or a datatype alias at its start, its name has text after it on that line (a relationship's line may end at its name), the line leaves no `[` open, and it holds no token of an invariant's expression; a kind change, a line that leaves a `[` open with the lines up to its `]`, and every other line (a blank or comment-only line, a type head or closing brace, an invariant or a line of its expression, a `@@` annotation) break the run. A type-block boundary breaks a run because its brace lines are not alignable, not because blocks are tracked
5. **Text finalization:** trims trailing whitespace from each line, removes trailing blank lines, and ensures the file ends with a newline

Phase 1 records what it knows of each line as it emits that line. The record holds five facts:

- the class of the line — blank, comment, or content
- the offset where a trailing comment starts, when the line has one
- the extent of every string and regex literal
- whether the line holds a token of an invariant's expression, which the parse tree gives
- the declaration that begins on the line — a property or an edge property, a relationship, a datatype alias, an invariant or a type head — with the offset of an invariant's message end, and the offset of an enum's `Enum` and of an `extends` clause's keyword on whichever line each stands, which the parse tree gives

A blank line inside a block comment is comment text, not a section break. Phases 2 and 3 read this record, which phase 1 builds from the token stream and the tree it already holds, at no second parse. Phase 4 reads records of the text it is given. Phase 3 builds lines from pieces of others and has no record for them, so whenever phase 3 changed the text, phase 4 reads records built by parsing phase 3's text, the same five facts by a second route; when it changed nothing, phase 4 reads phase 2's lines. Phases 2 to 4 derive none of the five facts from the text: they read the text to lay it out, and phase 2 finds the schema header and each import by the keyword and the string that follows it.

Three consequences follow. A comma inside a string literal is not a value separator. A bracket inside a comment does not open or close a construct. A comment line is never wrapped, aligned, or read as an enum value or a type name, and a line of an invariant's expression is never aligned or wrapped as a declaration, whatever its text looks like.

A block comment is its declaration's documentation, and the formatter keeps the documentation as [SPEC.md](SPEC.md)'s Comments section states it, byte for byte. It rewrites the white space the documentation leaves out and nothing else: the indentation that every continuation line holding text shares, written as tabs and then spaces, four columns to a tab, the same on each line; the spaces and tabs that end a line, which go; and the indentation of a closer on a line of its own. A comment whose continuation lines share no indentation keeps each line's own, and the indentation a line has past the others stays as written.

Output is deterministic and idempotent.

## Versioning Policy

This section states yammm's versioning commitments, so consumers and contributors have one reference for what a release bump may change. From the release after `v0.21.1`, a release states its moves in a GitHub release note written once at the tag. `docs/VERSIONING.md` at `v0.21.1` holds the notes of the releases from `v0.3.0` on, `v0.3.1` aside.

### Scope

yammm's versioning covers four surfaces that evolve on related but distinct cadences:

1. **Go API surface** — exported types, functions, methods, constants, variables, struct fields, options, and their documented behavior in every package of the `github.com/simon-lentz/yammm` module outside `internal/`, which Go keeps other modules from importing.
2. **`.ys` wire format** — the on-disk shape of snapshots produced by `snapshot.Marshal` and the metadata update (`snapshot.UpdateMetadata`) and consumed by every read path of the `snapshot` package (`snapshot.Unmarshal`, `snapshot.Verify`, `snapshot.Stat`, `snapshot.ReadHeader`, `snapshot.ScanDir` and the metadata update). The wire format carries its own `version` field in the header (currently `4`, first tagged by v0.19.0; `3` from v0.12.0 through v0.18.0).
3. **Generated Go output (`schema/gogen`)** — the shape of the Go source `gogen.Marshal` emits for a given schema and options. A committed surface since v0.6.0: a downstream consumer byte-pins committed generated packages against it. Its tier rules are in "Generated-output surface" below.
4. **Emitted Markdown (`schema/markdown`)** — the shape of the reference document `markdown.Marshal` emits for a given schema and options. A versioned surface from the release after `v0.21.1`: a downstream consumer commits a generated document and drift-checks it in CI. Its tier rules are in "Emitted-Markdown surface" below.

The surfaces share a semver tag but have independent version-bump triggers, documented below.

### Pre-1.0 policy (current)

yammm is currently pre-1.0. Under Go module semver conventions, `0.X.Y` releases are understood to be unstable — backward-incompatible changes are permitted at minor-version bumps — but yammm's own policy is narrower than that. The following rules apply:

#### Minor releases (`v0.X.0 → v0.X+1.0`)

- **Additive API changes** — new exported symbols, new option types, new methods on existing types, new struct fields added at the end of a struct (subject to the type's own versioning contract, if any). Such a change can still break a consumer that builds the struct positionally, compares a struct the new field makes non-comparable, or implements an interface that gains the method, and a new `String` or `MarshalJSON` method changes how the type prints or encodes.
- **Subtractive and breaking API changes** — removal of exported symbols, and breaking changes to an exported symbol's signature, name, or type (e.g. changing a method's return type, renaming an exported function, or collapsing two carrier types into one), provided (a) a grep across the known consumer set returns **either** zero external Go references **or** external references confined to a consumer that pins an older yammm release and whose migration is tracked as a downstream backlog item — in which case the semver pin carries the coordination, so tagging the breaking release cannot break that consumer's build and the migration lands on the consumer's own schedule; (b) the change is explicitly documented in the release notes; and (c) the release-notes entry enumerates every removed, renamed, or signature-changed symbol for downstream auditing.
- **Behavior tightenings** — changes where the only observable difference is that a previously-erroring call becomes a no-op for input that was already semantically equivalent to the stored state, or similar correctness-preserving narrowings (e.g., `Registry.Register` becoming idempotent for exact-`SourceID` + exact-`StructuralHash` re-registration in v0.3.0). The release note states the contract change.
- **Wire-format additions** — new optional header or instance fields added under the `omitempty` convention, provided the new field's absence in an older reader does not cause silent data loss. A v0.X reader consuming a v0.X+1-produced document skips the unknown field; a v0.X+1 reader consuming a v0.X-produced document reads missing fields as their zero value. A new `features` entry and a new top-level key are not additions: every older read path refuses the first with `E_SNAPSHOT_UNSUPPORTED_FEATURE`, and from v0.12.0 each that reads the whole document refuses the second with `E_SNAPSHOT_MALFORMED` (a v0.11.0 reader skips it).

#### Wire-format-incompatible changes

Any wire-format change whose absence in an older reader would cause **silent data loss** is required to:

1. **Increment the header's `version` field** (e.g., `1` → `2`).
2. **Rely on yammm's existing unknown-version-rejection semantics** — older readers refuse the new version rather than partial-parsing a document they do not fully understand, with Error-severity `E_SNAPSHOT_UNSUPPORTED_VERSION` when the document keeps the old shape.
3. **Document the bump and the asymmetric-reader semantics** in the release notes: which older versions accept the new file (if any — typically none), which newer versions accept the older file (none since v0.12.0: this package reads only the version it writes).

The canonical example is v0.3.0's `UnresolvedEdge.Properties` addition: the new wire field could not be `omitempty`-safe alone because a pre-v0.3.0 reader would silently drop edge properties on cross-batch unresolved edges. The v1 → v2 bump forced pre-v0.3.0 readers to reject cleanly; v0.3.0's readers accepted both v1 and v2 files (v1 files had no Properties to drop, so the read was lossless).

Wire-format version bumps are permitted at minor-version bumps during pre-1.0 (they are the yammm-native signal for "this format has diverged"); they are not deferred to major bumps under pre-1.0.

#### Patch releases (`v0.X.Y → v0.X.Y+1`)

- Bug fixes that preserve the public API and wire format.
- Documentation-only changes.
- Internal refactors, test improvements, and dependency updates.
- **Additive API changes** — new exported symbols whose addition leaves every existing signature and documented behavior unchanged. A new struct field added at the end of an existing struct also qualifies, provided the field keeps a comparable struct comparable and no consumer is licensed to construct the type positionally — the type is documented as constructed by this library and returned to the caller, or the measurement finds no positional composite literal of it in this module or in the known consumer set. The minor clause's broader form still governs a struct a consumer is expected to build.

Patch releases never introduce breaking changes: no removed or renamed exported symbols, no signature changes, no tightenings of documented behavior, and no wire-format changes. Anything in those categories requires at least a minor release.

### Generated-output surface (`schema/gogen`)

For an unchanged schema under an unchanged load name, unchanged `Marshal` options, an unchanged module root, an unchanged yammm version and an unchanged Go release, generated output is byte-identical (all walks and name assignments are deterministic).

The module root is an input because a file load's entry key in `SerializedEntry` and `SerializedSources` moves with it, and so does every key a chain of relative imports resolves from it. The entry keys by its path relative to the root. An imported source keys by the text that imports it: a relative path (`./deep/d`, `../common/c`) resolved against its importer's key, so it moves with that key, and a module-style path (`common/c`) resolved against the root, which does not move. A `LoadString` source, which has no root, keys by its base name in NFC. The root is the one the caller supplied, the directory of the nearest ancestor holding a `yammm.mod` marker, the synthetic root under `WithSyntheticRoot`, or the entry file's own directory, which for a file entry loaded with no root widens to the nearest ancestor under which the re-load reads every key and import ([Imports](#imports)) — so committing a marker above a schema changes those keys for an otherwise unchanged generation. A generator that passes the root explicitly sees no change. Across versions, changes to the output classify as:

#### Breaking (major post-1.0; pre-1.0 minor under the standard subtractive rules)

- Renaming or removing the package clause or any emitted exported identifier derived from an unchanged schema, such as struct names, field names, named DataType/enum types and their value constants, `EDGE_` struct names, `Graph` fields, or the `SerializedSources` / `SerializedEntry` / `SchemaHash` declarations.
- Changing the type-mapping table (e.g. `Integer` → anything other than `int64`), the pointer-optionality rules, the json-tag shape, or the flat `_target_` fields of `EDGE_` structs.
- Changing the `SerializedSources` / `SerializedEntry` re-load semantics (the documented recipe: `LoadSourcesWithEntry` under `WithSyntheticRoot`) or the meaning of `SchemaHash` (`schema.StructuralHash`).

#### Additive / behavioral (minor or patch, release-noted)

- New emitted declarations, whatever their reason. A new declaration reserves its name, so one that a schema entity already holds moves that entity's identifier, and the Breaking tier's first bullet governs that move.
- Identifier derivation for new inputs — existing identifiers for existing inputs must not change, so an addition to the default initialisms set, which renames identifiers that hold the word, is Breaking.
- Byte-level changes that rename no exported identifier and change no semantics (the names and bodies of the unexported helpers a generated file declares, comment text inside the generated file, formatting). Consumers that byte-pin via drift gates will see these and regenerate; the release notes must call them out.

#### Explicitly uncommitted

- Doc-comment prose inside generated files.
- Declaration order beyond "deterministic for a given yammm version".

The golden corpus under `schema/gogen/testdata/` is this contract's executable form: a golden may change only in a release whose notes account for the change under the tiers above.

### Emitted-Markdown surface (`schema/markdown`)

For an unchanged schema, unchanged `Marshal` options and an unchanged yammm version, built with the same two inputs below, the emitted document is byte-identical. No path, module root or source identity reaches the document. Two inputs of the build reach it besides the schema and the options: the Unicode tables of the Go release that builds the generator decide how a character a later Unicode version added is escaped and slugged, and the goldmark release the build selects — `go.mod` names its minimum, and a consumer's module graph can select a later one — reads doc comments for their raw HTML and the blocks they leave open, and the document for its headings' anchors. Across versions, changes to the output classify as:

#### Breaking (major post-1.0; pre-1.0 minor under the standard subtractive rules)

- Changing the text of a heading an unchanged schema produces, or the anchor that heading takes: the title, a schema heading, the fixed section headings, and a type's display name (its bare name, the entry schema's `alias.Name` tag, or `Name (schema)`). A link into the document targets an anchor, so an anchor that moves breaks the link.
- Removing a section, a table or a table column an unchanged schema produces, or changing a table's columns or their order.
- Changing the rule a Type or Definition cell renders a constraint by: the constraint's DSL form, byte for byte.

#### Additive / behavioral (minor or patch, release-noted)

- New sections, rows, bullets or diagram elements for a schema feature the document did not render before, and new options whose default leaves the output unchanged.
- Corrections: a byte change that makes the document state the schema as written where it stated something else — an escape added so text renders literally, a reference resolved to the type it names — and that moves no heading's text or anchor. A correction that moves one is Breaking under the first rule above. Consumers that byte-pin will see these and regenerate; the release notes must call them out.
- Byte-level changes that move no heading, anchor, column or cell rule (layout inside the diagram, whitespace between blocks). Release-noted on the same terms.

#### Explicitly uncommitted

- Doc-comment text, which the document carries as Markdown the author wrote, its raw HTML escaped to text. A link, heading or table inside it is the author's, and a heading inside it takes an anchor as any heading does.
- The sentences the generator writes (badge wording, the Mermaid renderer-floor sentence).
- Mermaid class ids, and the order of the diagram's lines beyond "deterministic for a given yammm version".

The golden corpus under `schema/markdown/testdata/` is this contract's executable form: a golden may change only in a release whose notes account for the change under the tiers above.

### Post-1.0 policy (future)

After the `v1.0.0` release, yammm commits to the stricter semver contract that consumers expect from a stable library:

#### Major releases (`vN.X.Y → vN+1.0.0`)

- Removes an exported symbol.
- Changes an exported symbol's signature (parameter types, return types, method set).
- Tightens an exported contract in any way that changes observable behavior (errors become silent, nil returns become non-nil, success paths change their side-effect shape).
- Bumps the `.ys` wire format version.
- Introduces a new required field, new required option, or any other change that forces consumers to update call sites.

#### Minor releases (`vN.X.Y → vN.X+1.0`)

- New exported symbols (types, functions, methods, constants, variables).
- New options that default to pre-existing behavior when omitted.
- New wire-format fields with `omitempty` semantics that do not trigger silent data loss on older readers.
- Documentation, test, and internal-refactor improvements that preserve the public API surface.

#### Patch releases follow pre-1.0 patch-release rules verbatim
