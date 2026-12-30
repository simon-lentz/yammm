# CLI Reference

`yammm <command> --help` lists every flag.

| Command | Does |
| ------- | ---- |
| `yammm validate <schema>` | Reports a schema's diagnostics |
| `yammm fmt [-l] [-w] <schema>...` | Formats schemas |
| `yammm check <schema> <data>...` | Validates data and writes nothing |
| `yammm gen --to go\|md\|cypher <schema>` | Generates Go source, Markdown or Neo4j DDL |
| `yammm neo4j diff <schema>` | Compares a live database with the DDL |
| `yammm snapshot save -o <snapshot> <schema> <data>...` | Validates data and saves it as `.ys` |
| `yammm snapshot verify <schema> <snapshot>` | Checks a snapshot against a schema |
| `yammm snapshot info <snapshot>` | Prints a snapshot's metadata and counts |
| `yammm snapshot update-metadata <snapshot>` | Rewrites a snapshot's metadata |
| `yammm lsp` | Serves an editor over stdin and stdout, with its log on stderr |

Flags that several commands share:

| Flag | Commands | Meaning |
| ---- | -------- | ------- |
| `--json` | All but `lsp` | One JSON document of diagnostics on stderr. `snapshot info` also prints its report as JSON on stdout. An `-o` that writes stderr's file exits 2, unless that file is a terminal or another device, or the path names stdout's own descriptor, such as `/dev/stdout` |
| `--no-color` | All | No ANSI color |
| `--module-root <dir>` | All that load a schema | The root of module-style imports. Default: the nearest ancestor with `yammm.mod`, else the schema's directory |

## Output and Exit Codes

Diagnostics go to stderr. stdout holds only the command's output, so a clean `validate` or `check` prints nothing. The command prints every issue it gets: a schema load stops at 100 errors, and one instance or one snapshot read at 100 failures.

A write replaces the named file whole, so a command that fails leaves the old file. It follows symbolic links, and only the owner can read a new file.

| Exit | Meaning |
| ---- | ------- |
| 0 | No errors. **Warnings may be on stderr**, so read it |
| 1 | An error in the schema or data, or drift that `neo4j diff` found. For `lsp`, an `exit` before `shutdown` |
| 2 | Wrong flags or arguments |
| 3 | A file, database or internal failure, a failed write of stdout or of the `--json` document, a signal, or an index `neo4j diff` could not verify |

When several apply, 2 comes before 3, and 3 before 1. On SIGINT or SIGTERM a command stops, writes its diagnostics and exits 3. A second signal, or a signal while the diagnostics are written, ends the run at once, and the diagnostics can be cut short. `lsp` exits 0.

With `--json`, stderr is one `{"issues": [...]}` document, empty when clean. Each issue holds `code`, `severity` and `message`, and `path` and `span` where they apply.

## fmt

Without a flag, `fmt` prints the formatted text. `-w` rewrites the files. `-l` lists the files that differ and still exits 0, so a CI check reads its output:

```bash
out=$(yammm fmt -l schema.yammm) && test -z "$out"
```

## Data Files

`check` and `snapshot save` read JSON, with comments and trailing commas allowed. Several files form one document. The top level maps each type name to an array of instances:

```yammm-schema
schema "shop"

type Customer {
    id String primary
}

part type LineItem {
    sku String primary
    quantity Integer[1, _] required
}

type Order {
    id String primary
    --> PLACED_BY (one) Customer {
        channel String required
    }
    --> WATCHED_BY (many) Customer
    *-> ITEMS (one:many) LineItem
}
```

```json
{
  "Customer": [{"id": "c1"}, {"id": "c2"}],
  "Order": [{
    "id": "o1",
    "placed_by": {"_target_id": "c1", "channel": "web"},
    "watched_by": [{"_target_id": "c1"}, {"_target_id": "c2"}],
    "items": [{"sku": "A-1", "quantity": 2}]
  }]
}
```

- A relation's key is its name in lower case.
- A `(one)` association is an object and a `(many)` association an array. `_target_<key>` names each key property of the target.
- A composition is always an array, `(one)` included.
- A type imported `as geo` is `"geo.Region"`.
- The targets of required associations must be in the same document, or in the `--into` snapshot.

## snapshot

```bash
yammm snapshot save -o data.ys -m env=prod schema.yammm data.json
yammm snapshot save --into data.ys schema.yammm more.json
yammm snapshot verify schema.yammm data.ys
yammm snapshot update-metadata --set env=dev --unset owner data.ys
```

| Flag of `save` | Meaning |
| -------------- | ------- |
| `-o`, `--output` | The output file. Required without `--into` |
| `--into` | A `.ys` file to add the data to. It is also the default output |
| `-m`, `--metadata` | `key=value`, repeatable, each key once |
| `--timestamp` | Records the current time. Without it, the same input gives the same bytes |
| `--indent` | Indented JSON |

| Flag | Meaning |
| ---- | ------- |
| `verify --skip-integrity-check` | Accepts a file edited by hand |
| `verify --revalidate` | Runs the instances through the validator again. Findings are warnings |
| `info --header-only` | Skips the instances and the integrity check |
| `info --dir <dir>` | Reads the header of every `.ys` file in a directory. Takes no file argument |

After a change to the schema's types, properties, constraints, relations or invariant expressions, an old snapshot is `E_SNAPSHOT_INCOMPATIBLE_SCHEMA`. Save it again.

## gen

```bash
yammm gen --to go --package models -o models_gen.go schema.yammm
yammm gen --to md -o SCHEMA.md schema.yammm
yammm gen --to cypher schema.yammm > schema.cypher
```

`-o` names the output file, stdout by default. The output covers every imported schema.

| Target | Flag | Meaning |
| ------ | ---- | ------- |
| `go` | `--package` | Package name. Default: from the schema name |
| `go` | `--initialisms JWT,OIDC` | More acronyms to write in upper case |
| `go` | `--labels` | A constant for each Neo4j label and relationship type. Takes `--separator` and `--prefix` below |
| `md` | `--no-class-diagram` | No Mermaid diagram |
| `md` | `--no-class-members` | A diagram without member lines |
| `cypher` | The three flags below | |

A flag of another target exits 2.

## Neo4j

`gen --to cypher` writes the script for a new database: the graph type, every constraint, then every index, one `;`-ended statement a line. It connects to nothing. These flags shape the DDL. Give `neo4j diff` the same values that built the database, or it reports false drift.

| Flag | Default | Meaning |
| ---- | ------- | ------- |
| `--edition` | `enterprise` | `community` has no graph type: UNIQUE constraints and indexes only |
| `--separator` | `__` | Between schema and type in a label |
| `--prefix` | none | Before every label |

A value of `--edition`, `--to` or `lsp --log-level` is matched as written, in lower case.

`neo4j diff` also takes the connection:

| Flag | Variable | Default |
| ---- | -------- | ------- |
| `--uri` | `YAMMM_NEO4J_URI` | Required, without credentials |
| `--username` | `YAMMM_NEO4J_USERNAME` | `neo4j` |
| `--password` | `YAMMM_NEO4J_PASSWORD` | |
| `--database` | `YAMMM_NEO4J_DATABASE` | `neo4j` |

An empty variable counts as unset. An empty `--database` or a URI with port 0 exits 2.

```bash
yammm gen --to cypher schema.yammm > schema.cypher
cypher-shell -f schema.cypher
yammm neo4j diff --uri bolt://localhost:7687 schema.yammm
```

`diff` applies nothing. With `--script` it writes the plan as a `cypher-shell` script, and still exits 1 when there is a change. Run that script to bring a database that exists to the schema:

```bash
yammm neo4j diff --script --uri bolt://localhost:7687 schema.yammm > plan.cypher
cypher-shell --fail-fast -f plan.cypher
```

Read the script first. It drops what the schema does not declare: on the schema's labels, each uniqueness constraint, node key, constraint of one rule, and index of a kind a schema can declare; on its relationship types, each element and constraint of one rule. With `--edition community` it drops uniqueness constraints and indexes alone. It also drops each object that blocks a declared one, whatever its label or type, and each index that failed or whose vector settings changed, to create it again. When another object still holds a constraint's name at its create, the script creates that constraint under a free name. When several schemas write one database, diff one schema that imports them all.

The script starts with `:use` and the database that `diff` read, which `cypher-shell -d` does not change. `cypher-shell` selects no database whose name holds a space, so `--script` refuses one. When a statement fails, repair the data and write the script again. Do not run the rest of the old script.

A script cannot state an index that `diff` could not verify, so stderr names it. When it is still populating, wait and run `diff` again. When it does not report a vector setting, drop it and run `diff` again.

When a property's type changes, the server refuses the script's `ALTER` while values of the old type are stored. First run that statement with both types, as `n :: INTEGER | FLOAT`, and convert the values. Then write the script again. A required property is `n :: INTEGER NOT NULL | FLOAT NOT NULL`. When the script drops a constraint that states the old type alone, as in a database from `yammm` 0.23 or earlier, run that `DROP` first in place of the statement.
