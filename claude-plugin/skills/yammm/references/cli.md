# CLI Reference

The `yammm` CLI provides schema validation, formatting, data checking, snapshot persistence, Go and Markdown generation, Neo4j DDL, and a diff against a live Neo4j database from the terminal.

---

## Command Reference

| Command | Description |
| ------- | ----------- |
| `yammm validate <schema>` | Validate a schema file |
| `yammm fmt [-l] [-w] <schema>...` | Format schema files; `-l` lists the files that differ, `-w` rewrites them |
| `yammm check <schema> <data>...` | Validate data files against a schema |
| `yammm gen --to go <schema>` | Generate Go source from a schema |
| `yammm gen --to md <schema>` | Generate Markdown docs with a Mermaid class diagram |
| `yammm gen --to cypher <schema>` | Generate one Neo4j script: every constraint, then every index |
| `yammm neo4j diff <schema>` | Diff schema constraints and indexes vs live database |
| `yammm snapshot save <schema> <data>` | Save graph snapshot to `.ys` file |
| `yammm snapshot info <snapshot>` | Display snapshot metadata |
| `yammm snapshot verify <schema> <snapshot>` | Verify snapshot against schema |
| `yammm snapshot update-metadata <snapshot>` | Rewrite metadata on an existing `.ys` file |

## Global Flags

| Flag | Default | Description |
| ---- | ------- | ----------- |
| `--json` | `false` | Write diagnostics as one JSON document on stderr, and `snapshot info`'s report as JSON on stdout |
| `--no-color` | `false` | Disable ANSI color in output |

`yammm --version` prints the version. The flag is the program's alone, so a
command given it exits 2, and it has no short form.

A command that succeeds prints nothing but its own output and its diagnostics:
`snapshot save`, `snapshot update-metadata` and `fmt -w` print nothing else.

### Reading files

A path that ends in a separator or a `.` element names a directory, as a Unix
kernel reads it, on every host: `yammm validate s.yammm/`, `gen --to cypher s.yammm/` and
`check s.yammm d.json/` refuse a regular file so named at exit 3, naming the path
and `not a directory`. v0.21.1's `validate s.yammm/` read the file.

### Writing files

Every command that writes a file you name — `--output`, `-o`, `snapshot save
--into`, `fmt -w`, `snapshot update-metadata` — writes it the same way. A `..` in the
path is evaluated on its text first, as for every path yammm reads, so
`link/../f` is the `f` beside `link` and the file `yammm check` reads for that
spelling, where on Unix the shell's `cat link/../f` reads the one beside the
directory `link` reaches. The path's symlinks are then followed, each link's own target
as the kernel follows it, so a link survives and the file it names is written; the same
rule judges each link target in directory form, at the file the kernel reaches. A
regular file, or one that does not exist yet, is replaced atomically: the
content is staged beside it and renamed over it, so an interrupted write leaves
the previous file. A path that ends in a separator or a `.` element names a
directory, so `-o snap.ys/` writes no file: when `snap.ys` is a file, sits under one, or does not
exist in an existing directory, it is refused at exit 3, naming `not a directory`. A new file is created at `0600` on Unix (Windows honours
only a mode's write bit); an existing one keeps its permission bits, and loses setuid, setgid and sticky. A FIFO, a device,
`/dev/stdin`, `/dev/stdout`, `/dev/stderr` or `/dev/fd/N` is written through, continuing its
stream, however the path reaches that directory: through a link to `/dev`, or
on Linux through any descriptor table under `/proc`, such as `/proc/self/fd/N`.
A descriptor of the process itself is written through that descriptor, at its
own offset, so behind `2> log` the payload lands between what the command wrote
to standard error before and after it, and behind `>> log` the bytes are
appended and the log keeps its history. The file is never truncated: behind
`3<> file` the payload overwrites the bytes at the descriptor's offset and the
rest stay, as a write to the descriptor does. A descriptor open only for reading
refuses the write at exit 3, so `-o /dev/stdin < file` leaves the file as it
was. Under `--json`, an `--output` that names standard error, by any of these
spellings, is a usage error, exit 2: standard error carries the document. A command that writes back the file it read
refuses such a stream at exit 3 before it reads, since a write through it
would continue the stream instead of replacing the file, leaving the new
document after or over the old: `fmt -w`, `snapshot
update-metadata`, and `snapshot save` when its output is its `--into` file or
reaches it, whether the descriptor is open for reading or, as `>>` opens it,
for writing alone. The refusal holds for a file that needs no change, where
`gofmt -w` reads first and rewrites only a file that changed, so `fmt -w
/dev/fd/N` on a formatted file exits 3 where v0.21.1 exited 0. `fmt -w` judges
every operand before it formats any, so a refused stream leaves every file as
it was. `--into` a stream with `-o` naming another file reads the stream
and writes that file. Any other path
under `/dev/`, such as a file under Linux's `/dev/shm`, is decided by the file
it reaches. Anything else is refused at exit 3, naming the path: a
read-only file, a directory, a looping link, or a file whose directory cannot
hold the staging file, which `gofmt -w` refuses too. A path the process cannot
stat, a refused rename and a write-through target that will not open exit 3 the
same way. `gen` writes to stdout when `-o` is omitted; `snapshot save`
needs `-o` or `--into`. A path flag given empty, such as `-o ""`, names no file
and is a usage error (exit 2).

---

## Schema Development Workflow

### validate

```bash
yammm validate schema.yammm
yammm validate --module-root . pipelines/x/schema.yammm   # module-style imports resolve against the root
```

Compiles a schema file and reports diagnostics. Exit code 0 on success, non-zero on errors.

### fmt

```bash
yammm fmt schema.yammm                 # print formatted output to stdout
yammm fmt -w schema.yammm              # write back to source file
yammm fmt -l schema.yammm a.yammm      # list the files whose formatting differs
yammm fmt -l -w schema.yammm a.yammm   # rewrite those files and list each one
```

Formats `.yammm` files in canonical form, as `gofmt` formats Go: indentation,
spacing, blank lines, line wrapping and column alignment. It reorders nothing, and a change of token order is
refused (below). Use `-w` / `--write` to modify files in place.

`-l` / `--list` prints the path of each file whose formatting differs, one per
line, in place of the formatted text, and exits 0, as `gofmt -l` does. A check
reads the list and the exit code: `out=$(yammm fmt -l schema.yammm) && test -z "$out"`.
`test -z "$(yammm fmt -l schema.yammm)"` alone passes a file that does not parse,
whose exit 1 the substitution drops. With `-w`, `-l` lists
each file it rewrites. v0.21.1's `--check` exited 1 when it listed a file; `-l`
replaces it. Where `gofmt -l` prints a path's bytes, `-l` writes a control
character, DEL or a bidi control in a path as the text renderer writes it in a
diagnostic, and a byte that is not valid UTF-8 as U+FFFD, so a file's name
cannot act on the terminal. An empty operand is a usage error before any path is read, and under
`-w` an operand that is a stream (see above) is refused before any path is read;
otherwise every path is read, so one run lists every file that differs, and a
file's diagnostics are written, in text output, before the next file is formatted; under
`--json` every file's diagnostics are in the one document written last. A file the parser's grammar does not match, or that holds an escape the
language does not have outside an invariant expression or an annotation
argument, is reported as the positioned `E_SYNTAX` diagnostic `validate`
reports, naming the file, and exits 1. A path no source identity names, such
as one that is not valid UTF-8 once its `..` elements are taken on the text, or
one that resolves past the host's path limit and whose links reach no
descriptor path, is named by its quoted spelling, at the same position. A file `fmt` cannot read
is reported and exits 3. No other diagnostic `validate` reports stops `fmt`.

When formatting would change a schema's tokens or comments, `fmt` refuses. The
defect is the formatter's, never the schema's: it writes nothing, leaves the
file unchanged, names the file on stderr and exits 3. A pre-commit hook running
`fmt --write` therefore blocks the commit rather than committing the rewrite.

`fmt` normalizes line endings before formatting, so `-l` lists a CRLF file
even when nothing else differs. That is what `-w` already does to
the same file. A file that starts with a UTF-8 byte order mark is reported the
same way, and `-w` removes the mark.

### Typical development loop

```bash
yammm validate schema.yammm      # compile-check
yammm fmt -l schema.yammm        # list it if it is not canonical
yammm fmt -w schema.yammm        # format
yammm check schema.yammm data.json  # validate data
```

---

## Data Validation

### check

```bash
yammm check schema.yammm data.json
yammm check schema.yammm people.json cars.json
```

Validates data against a schema and writes nothing. Several data files are one document, as `snapshot save` reads them. It checks every instance, primary-key uniqueness, and every required association's target. Reports instance and graph diagnostics, the validator's at most 100 for one instance, among them constraint violations, missing and unknown fields, invariant failures, duplicate primary keys and unresolved required associations. The verdict is about the document the data files form: a target the document holds but the validator refuses, or that holds a string `E_DATA_PARSE` refuses, is reported by that refusal and not as a missing target, and a key two instances state is a duplicate even where one of them is refused. Every command that reads data reads each data file as JSON or JSONC, whatever its name, so `/dev/stdin` serves on Linux and macOS, on a pipe or a redirected file. A data file whose path resolves past the host's path limit (PATH_MAX, 1024 bytes on darwin), through symbolic links, and whose links reach no descriptor path, is refused at exit 3 although the kernel reads it: it has no source identity, and the positions of a data file's diagnostics name the file by its identity. One whose links reach a descriptor path such as `/dev/stdin` is named by its typed last element. `fmt` and the snapshot commands, whose diagnostics are placed in the file after the read, name such a path by its quoted spelling. A file that is not well formed, is not one object, holds a type name whose value is not an array of objects, states one member name twice in one object, holds a string that is not valid UTF-8 or holds a `\u` escape that is half of no surrogate pair, or nests deeper than the decoder's 10,000-level limit draws `E_DATA_PARSE`. After any `E_DATA_PARSE` no target is reported missing (`E_UNRESOLVED_REQUIRED` with the reason `target_missing`), as `go build` checks no types after a syntax error: the fault stopped the read or refused an element, and that element may be the target's instance. The fault of one data file holds for every file of the document. A required association an instance leaves out or holds empty is still reported. A type tag refused with `E_INVALID_TYPE_TAG` names no declared type, so its element is no target, and a missing target is still reported. An instance that holds such a string is refused and not validated, so its other breaks are reported once its strings are the text the file states, and a key that holds one is no key. A JSON object is read as that document, so a `.ys` snapshot draws `E_INVALID_TYPE_TAG` for each of its top-level keys, here and at `snapshot save`.

---

## Data Pipeline Workflow

### snapshot save

```bash
yammm snapshot save -o output.ys schema.yammm data.json
yammm snapshot save -o output.ys schema.yammm data1.json data2.json
yammm snapshot save -o output.ys --into existing.ys schema.yammm new_data.json
yammm snapshot save -o output.ys -m env=prod -m version=2 schema.yammm data.json
```

Builds a graph snapshot from one or more data files and persists it as a `.ys` file. The data files are validated as one document, as `check` reads them, and under `--into` the merged file's instances hold their keys too. Every data file's path is refused if it is empty or not UTF-8 before the schema or any file is read. So a data usage error names nothing about the data, and a data file that cannot be read keeps the parse diagnostics the files before it drew.

| Flag | Description |
| ---- | ----------- |
| `-o, --output` | Output path for the `.ys` file; required unless `--into` is given, which defaults it to the merged file |
| `-m, --metadata` | Key=value metadata pairs (repeatable) |
| `--timestamp` | Stamp the current time, in UTC at second precision, as `created_at` (breaks determinism) |
| `--indent` | Produce indented output |
| `--into` | Existing `.ys` file to merge new data into. Its `created_at` and metadata are carried forward: `--timestamp` replaces the first, and `-m` overlays the second key by key |

Output is byte-for-byte deterministic unless a `created_at` is written, which happens only through `--timestamp` or `--into`. `W_SNAPSHOT_PATH_EXTENSION` is raised only after the file is written. It is placed in the file the output path reaches, its links followed, as a snapshot read's issues are placed (Diagnostics Go to stderr, below): its span names that file by its source identity, with positions of line 0 and column 0, so text output writes the name relative to the module root when the file lies under that root. A descriptor path such as `/dev/stdout` is named absolute and clean, from the directory that judged it, its link not followed; a path whose links reach one, at the chain's end or on the way, is named by its own last element in its directory's source identity; and a path no source identity names is named by its quoted spelling. The message quotes the output path as typed.

### snapshot verify

```bash
yammm snapshot verify schema.yammm output.ys
```

Validates a persisted snapshot against its schema. Checks integrity hash, schema compatibility, dangling references, and structural correctness.

| Flag | Description |
| ---- | ----------- |
| `--skip-integrity-check` | Skip integrity hash verification (hand-edited files) |
| `--revalidate` (v0.15+) | Run each root instance the reader walks, with its composed children, its edges and its `target_missing` records, back through the validator; findings are reported as warnings, and a run with warnings alone exits 0. The reader walks no root of an instances entry that repeats a types-table row or names none. A duplicate record's instance is not run, and a root is not run where a structural check refused its type, its tree, one of its edges, one of its unresolved records, or one of its required or `(one)` associations, where another root the reader walks stands at its address, or where it stands at the key of a record whose types-table row the reader refused; an edge that names no root does not stop a root, unless it stands beside another record under a `(one)` association; no edge draws a finding for its target key, which the root at that address, the refusal of a unit there or the edge's reference issue judges, nor does a `target_missing` record whose target a refused unit stands at or states; a listing that repeats a target no sound root holds alone is left out of the run, the target's own issue standing for the repeat |

### snapshot info

```bash
yammm snapshot info output.ys
```

Displays metadata about a `.ys` file: schema name, version, instance counts, integrity status, timestamps, custom metadata, and the header's attestation (the writer's validity claim, v0.15+).

`--header-only` reads the header and the types table alone. The single-file modes and each `--dir` JSON entry report the file's size as its stat states it, and 0 when the argument is not a regular file, such as a pipe; a `--dir` text row states no size. `--dir <path>` scans the `.ys` files of a directory that `snapshot.ScanDir`'s filtering admits, header-only. A `<path>` that climbs out of the working directory is scanned where the loader reads it, so each entry's path is absolute; a directory that does not open is named once, as typed, quoted when it is not valid UTF-8. For one file, the text and `--json` modes render one structure, so a field one reports the other reports too, and absent `metadata` reads `none` in text and `{}` in JSON; under `--dir` a JSON entry carries the name, path, size, modification time and the header, `null` where it did not parse, where a text row names the file and its status, then the schema, version and `created_at` of a file that read or the first error of one that did not. Under `--json`, each `--dir` entry carries what its read drew, its failures or the CLI's hash-algorithm warning, under `diagnostics` in the wire the diagnostic stream uses: `issues`, plus `limitReached` and `droppedCount` when the entry's issues were truncated. In text, a `warn` row names its first warning. A document that decodes and fails a structural check, such as an integrity mismatch, still has a summary: it prints beside the errors, in both modes, and the command exits 1.

### snapshot update-metadata

```bash
yammm snapshot update-metadata --set env=prod --set version=3 output.ys
yammm snapshot update-metadata --unset env output.ys
```

Rewrites metadata on an existing `.ys` file with `snapshot.UpdateMetadata`, which writes a new header and keeps every other byte. It reads the current metadata from the file's header with no size cap, so a header of any size is updated. A document whose integrity hash does not verify, or whose shape or header a reader refuses, is refused and the file is not written; the command exits non-zero. It does not check the body's instances, which `snapshot info` and `snapshot verify` do. `created_at` keeps its bytes as written.

| Flag | Description |
| ---- | ----------- |
| `-s, --set` | `key=value` metadata pair to set (repeatable) |
| `--unset` | Metadata key to remove (repeatable) |

### Typical pipeline

```bash
yammm snapshot save -o data.ys schema.yammm data.json
yammm snapshot verify schema.yammm data.ys
```

---

## Code Generation

```bash
yammm gen --to go schema.yammm
yammm gen --to go --package models --output models_gen.go schema.yammm
yammm gen --to go --initialisms JWT,OIDC --module-root . schema.yammm
yammm gen --to md schema.yammm
yammm gen --to md --no-class-diagram -o SCHEMA.md schema.yammm
```

`--to go` generates Go source via the `schema/gogen` package: one struct per type, named Enum/DataType types and their value constants, a generated `Date` type when a position emits a date, `EDGE_` association structs, a Graph aggregate, the `SchemaHash` constant, and the embedded schema source reachable through `SerializedSources()` / `SerializedEntry`. Output is stdlib-only (imports at most `time` and `encoding/json`), formatted and type-checked before being written; schemas with imports are flattened into one self-contained package.

`--to md` generates a Markdown reference document via the `schema/markdown` package: a Mermaid class diagram of the whole import closure plus per-type sections (flattened property tables with `from <Owner>` inherited-row markers, relation bullets with edge-property sub-tables, invariant source fences) and data-type tables. Same closure flattening; output is deterministic and structurally self-checked before being written.

| Flag | Description |
| ---- | ----------- |
| `--to` | Target: `go`, `cypher` or `md`, spelled so (required) |
| `--package` | go target: generated package name (default: derived from schema name). A value that is not a Go identifier, or is a keyword or `_`, an empty one included, is a usage error (exit 2), judged before the schema is loaded |
| `-o, --output` | Output file path (default: stdout) |
| `--initialisms` | go target: extra acronyms to upper-case in generated names, e.g. `JWT,OIDC`. An acronym is one or more letters; any other, an empty one included, is a usage error (exit 2), judged before the schema is loaded |
| `--module-root` | Root directory for module-style imports (default: the nearest ancestor holding a `yammm.mod` marker, else the schema's directory). Shared by every command that loads a schema: `validate`, `check`, `gen`, `snapshot save`, `snapshot verify`, `neo4j diff`. A root that is not a directory the loader can open exits 3 before the schema is parsed, whether or not the schema imports anything |
| `--no-class-diagram` | md target: omit the Mermaid class-diagram section |
| `--no-class-members` | md target: keep the diagram and omit the member lines inside each class |
| `--edition`, `--node-keys`, `--type-constraints`, `--separator`, `--prefix` | cypher target: see Neo4j Workflow below |

Per-target flags are enforced with a usage error: `--package`/`--initialisms` apply only to `--to go`, `--no-class-diagram` and `--no-class-members` only to `--to md`, and the five Neo4j flags only to `--to cypher`.

---

## Neo4j Workflow

`neo4j diff`, the one command that connects, takes the connection flags (also available via environment variables); `gen --to cypher` takes none:

| Flag | Env Var | Default | Description |
| ---- | ------- | ------- | ----------- |
| `--uri` | `$YAMMM_NEO4J_URI` | -- | Neo4j bolt URI |
| `--username` | `$YAMMM_NEO4J_USERNAME` | `neo4j` | Username |
| `--password` | `$YAMMM_NEO4J_PASSWORD` | -- | Password |
| `--database` | `$YAMMM_NEO4J_DATABASE` | `neo4j` | Database name |

A `--uri` that names no server on its text is a usage error, exit 2, judged before the schema is read: one the driver refuses, such as a scheme it does not support or a port that is not a number, and one whose address no dial can use: no host, an address that does not split into a host and a port (a colon in the host outside brackets, as in `bolt://::1`, or `bolt://h:`, which the driver dials as `h::7687`), a port above 65535, or a `bolt+unix` URI with no socket path. So is a `--uri` that holds an `@`, the mark of a user name or a password (`bolt://neo4j:secret@h`), wherever it stands, since a password holding `/`, `?` or `#` ends the host part early and a stray `/` empties it; a socket path or a query value holding an `@` is refused with them: the credentials go through `--username` and `--password`, and the refusal does not quote the URI. A port with no host before it, `bolt://:7687`, names this host. A server that does not answer at a well-formed URI exits 3.

The supported floor is Neo4j 5.26: every statement the CLI emits runs on it in the edition `--edition` names.

### gen --to cypher

```bash
yammm gen --to cypher schema.yammm > schema.cypher
yammm gen --to cypher --edition community schema.yammm
yammm gen --to cypher --node-keys schema.yammm
```

Generates one Cypher script that provisions the schema: every `CREATE CONSTRAINT ... IF NOT EXISTS`, then every `CREATE INDEX` / `CREATE VECTOR INDEX` / `CREATE FULLTEXT INDEX ... IF NOT EXISTS` from the `@index` / `@@index` / `@vector` / `@fulltext` / `@@fulltext` annotations, one statement per line, each ended by `;`, for `cypher-shell` or a driver session. Constraints come first: a constraint's backing index serves a declared index over its key, and an index created first makes the server refuse the constraint. The node constraints precede the relationship constraints, which every relation of the schema's import closure that writes a relationship type derives together. Every constraint and index carries a name.

These flags shape the script, and `neo4j diff` takes the same five:

| Flag | Default | Description |
| ---- | ------- | ----------- |
| `--edition` | `enterprise` | `enterprise` or `community`, in any case. Community holds UNIQUE constraints only; the omitted kinds are reported with `W_NEO4J_EDITION_CONSTRAINT_OMITTED` |
| `--node-keys` | `false` | One NODE KEY in place of UNIQUE + NOT NULL for a primary key (Enterprise; under `--edition community` it degrades to UNIQUE with `W_NEO4J_NODE_KEY_UNSUPPORTED`) |
| `--type-constraints` | `all` | Which properties get an `IS :: <TYPE>` constraint: `all`, `required` or `none`, in any case |
| `--separator` | `__` | Label separator (schema__Type); an empty value means `__` |
| `--prefix` | *(none)* | Global label prefix, if the target graph was generated with one |

A label is `<prefix><schema><separator><Type>`, as written. A prefix or separator that composes no Neo4j identifier and a schema name that holds the separator or runs into it are each refused with `E_NEO4J_INVALID_IDENTIFIER`, at exit 1, before any statement is written and before `neo4j diff` connects.

### neo4j diff

```bash
yammm neo4j diff --uri bolt://localhost:7687 schema.yammm
yammm neo4j diff --uri bolt://localhost:7687 --edition community --separator __ schema.yammm
```

Compares the script `gen --to cypher` emits for the schema with the live database's constraints **and indexes**, in one plan: the indexes it reads block constraint creates, and the constraints it reads block index creates. Reports constraints and indexes to create, drop, and those already present. Each drift line is followed by one `blocker:` line (`index blocker:` for an index drift) per database object its create needs dropped first, the constraints first. A schema-owned remote index that the schema could declare, that no declaration takes and that no drift names surfaces as a drop until it is annotated. The schema describes the whole database: it owns the labels its import closure composes and the relationship types its relations write, so a database several schemas write is diffed under one schema that imports each of them.

`diff` takes **the same five flags** as `gen --to cypher` — set every one of them to match how the target graph was generated. A flag left at its default when the graph was built with another value makes the desired side disagree with the database by construction, and the plan reports drift the operator never introduced.

Exit codes: `0` only when everything compared came back in sync. Drift, creates, or drops (constraints or indexes) exit `1`. An index whose definition could **not** be verified exits `3` — one whose vector configuration the server did not report, or one still populating — and so does a constraint or index introspection that failed or returned rows the diff cannot read. So do two constraints, or two indexes, under one name, and a row whose entity type is not `NODE` or `RELATIONSHIP`, which the diff cannot plan from: each is printed as an `E_NEO4J_INVALID_REMOTE_OBJECT` error. None is reported as success: a drift gate must not read "no drift" from a comparison that never ran. Drift outranks unverified, so a run with both exits `1`.

### Typical Neo4j workflow

```bash
yammm gen --to cypher schema.yammm > schema.cypher
cypher-shell -f schema.cypher
yammm neo4j diff --uri bolt://localhost:7687 schema.yammm
```

---

## Exit Codes

| Code | Meaning |
| ---- | ------- |
| 0 | Success (no errors) |
| 1 | An error in the input (a validation failure, a constraint violation, a schema `fmt` cannot parse, an import that names no file, a schema file larger than 16 MiB given to a command that loads the schema), or drift `neo4j diff` finds |
| 2 | Usage error (bad flags, missing or extra arguments, an unknown command or help topic, an empty path operand or path flag, a schema, data or module-root path that is not valid UTF-8 once a `..` in it is evaluated on its text, given to a command that loads the schema; `fmt` opens its operand as given, so such a path it cannot open exits 3; a metadata key or value that is not valid UTF-8; a `--uri` that names no server on its text or holds an `@`; an `--output` that names standard error under `--json`) |
| 3 | Runtime error (connection failure, I/O error, a path the filesystem refuses, an imported schema the filesystem cannot read, such as a directory or a file the process may not read, a module root it cannot open, a `neo4j diff` comparison that could not be verified, a database object `neo4j diff` cannot classify, an internal fault (a command that panics reports a Fatal `E_INTERNAL` whose `stack_trace` detail holds the stack, which text output also prints), a failure the command did not classify) |

---

## Diagnostics Go to stderr, at Every Severity

A diagnostic a command prints goes to **stderr**, whatever its severity. One
report, named below, also states diagnostics on stdout. The list says what a
command prints, and names what some commands find and do not print.

- **A warning is not a failure.** A run that meets none of the Exit Codes
  table's conditions for `1`, `2` or `3` exits `0`, whatever warnings it
  prints. Scripting that gates on the exit code sees no warning; scripting
  that gates on "did it print anything" does.
- **stdout holds each command's own output**: generated Cypher, Go source,
  Markdown, formatted schema text and `fmt -l`'s path list, a report, a
  shell completion script, help text, `--version`'s line.
- **One report carries diagnostics on stdout.** `yammm snapshot info --dir`
  sends the diagnostics of the directory read to stderr, and puts each file's
  result in its stdout report: in text a row's status with its first error or
  first warning and no other issue of that file, and under `--json`
  each entry's `diagnostics`. The exit code is read from every file's result.
- **`yammm neo4j diff` prints what `gen --to cypher` prints.** It generates
  the script it compares and prints that generation's diagnostics at every
  severity, so `neo4j diff --edition community` prints the
  `W_NEO4J_EDITION_CONSTRAINT_OMITTED` that
  `yammm gen --to cypher --edition community` prints.
- **`yammm fmt` judges the parser's grammar alone.** For a file the parser's
  grammar does not match, it reports the first place that does not match. A
  file the parser's grammar matches is formatted, and `fmt` prints none of the
  diagnostics `yammm validate` reports for it, such as inverted bounds or a
  relation name the language refuses.
- **`yammm check` and `yammm snapshot save` leave out two consequences.** When
  the document holds a root the pipeline refused, the `E_UNRESOLVED_REQUIRED`
  that names that root as a missing target is not printed. The refusal of the
  root is. After any `E_DATA_PARSE`, no `E_UNRESOLVED_REQUIRED` that names a
  missing target is printed, since the fault stopped the read or refused an
  element, which may be the target's.
- **A schema that passes can still print.** The `-_`-in-a-constraint-bound
  warning (`E_INVALID_CONSTRAINT`, "minus sign before
  '_' (unbounded) has no effect") is one. `yammm snapshot verify
  --revalidate` reports what the revalidation finds as Warnings.
  `E_SNAPSHOT_UNSUPPORTED_HASH_ALGORITHM` is an Error on `yammm snapshot
  verify`, `yammm snapshot info` without `--header-only` or `--dir`, `yammm
  snapshot save --into` and `yammm snapshot update-metadata`, which read the
  body: the document is refused, not warned about.
  `yammm snapshot info --header-only` and `--dir` read the header and the types
  table alone and report it as a Warning, unless the header fails another way:
  then they report that failure alone.

`W_ANNOTATION_SHADOWED` is a warning, and it is the only signal that a
subtype's property re-declaration dropped an inherited property annotation.
**Do not read a zero exit code as "no diagnostics."** Read the
output.

With `--json`, each command writes exactly one JSON document to stderr,
a clean run included, so a consumer parses stderr unconditionally. A `help`,
`completion` or `--version` that succeeds writes no document; `help` given a
topic no command answers, and `completion` given no shell or one it does not
know, exit 2 and write the refusal as any usage error. A failure that is not itself a diagnostic — a bad flag, an
unreadable path, a lost connection — is inside that document as an
`E_COMMAND_FAILED` error whose `exit_code` detail is the process exit code.
So is an exit code the document's issues do not earn: `neo4j diff` drift or an
index it could not verify, and a `snapshot info --dir` entry that failed, whose
issues are in the stdout report; the issue states what the exit reads.
A file the CLI opens or reads itself fails as `E_COMMAND_FAILED`; a read inside
the snapshot library, as `snapshot info --header-only` and `--dir` make, fails
as `E_SNAPSHOT_IO`. Both exit 3. A diagnostic's span is `{"source", "start", "end"}`, and each position is
`{"line", "column", "offset"}`, `offset` being the 0-based byte offset; v0.21.1
named it `"byte"`. A snapshot command that reads one `.ys` file (`snapshot info` without `--dir`,
`verify`, `update-metadata`, and `save --into`) places each issue the read draws in that
file (a `--dir` entry carries its issues beside its name and path instead): its span names the file, with positions of line 0 and column 0 and no
`offset`, and text output prefixes the file's name. `E_SNAPSHOT_IO` names its
path in its message instead, and a cancellation or an internal fault names no
file.
