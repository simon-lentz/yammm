// Package gogen generates Go source from a yammm schema: one self-contained, stdlib-only package for the
// schema and its whole import closure. The command yammm gen --to go runs it. [Marshal] takes a loaded schema
// and returns formatted, type-checked bytes. It reads no instance data, and it returns a plain error, since
// its failures are refusals of its inputs and generator bugs and carry no source location.
//
// # Generated Declarations
//
//   - A named Go type for every DataType, with value constants when it is an Enum.
//   - A named string type, with its value constants, for every enum declared inline: <Owner><Field> for a
//     property's, at any List depth, and <DataType>Element for the innermost element of a List DataType.
//   - A Date type when a position emits Date.
//   - One struct per type in the closure, abstract and part types included. Inherited members are flattened
//     into each struct. A concrete type's struct has the method RawProperties (see Raw Properties).
//   - One EDGE_ struct per declared association.
//   - A Graph aggregate.
//   - Under [WithLabels], a string constant for each label and one for each relationship type.
//   - SerializedSources, SerializedEntry and SchemaHash (see Embedded Source).
//
// The doc comment of a type, a property or an edge property becomes the Go declaration's, one "//" line for
// each of its lines. No other doc comment is written. The output is formatted with go/format, which rewrites
// a doc comment as go/doc reads it, so the layout can differ from the schema's: go/printer removes every rune
// at a line's end that unicode.IsSpace matches, and go/doc reads a line of white space alone as a paragraph
// break. A line Go would read as a build line is written as a one-line /* */ comment, with each form feed in
// it a space.
//
// Annotations shape no declaration. They survive in the embedded source, so a schema re-loaded from it
// derives the same store DDL.
//
// # Type Mapping
//
//	String, UUID, Pattern         →  string
//	Enum                          →  <Owner><Field>     (generated, a string type)
//	Integer                       →  int64
//	Float                         →  float64
//	Boolean                       →  bool
//	Timestamp                     →  time.Time
//	Date                          →  Date               (generated)
//	Vector                        →  []float64
//	List<T>                       →  []T
//
// A field typed by a DataType keeps the DataType's own Go type, at any List depth.
//
// The library stores a Date as "2006-01-02", which time.Time refuses to decode. The generated Date embeds
// time.Time, so a value is built as Date{Time: t}, and its JSON and text codecs speak the stored text. Each
// refuses to write a year outside 0 to 9999. A DataType over a Date or a Timestamp is a struct embedding
// time.Time too. The validator reads such a value through JSON, through RawProperties or as its .Time: the
// value itself draws E_TYPE_MISMATCH.
//
// Each json tag holds the wire name verbatim. An optional field is a pointer with ,omitempty, or a slice with
// ,omitzero, which leaves out a nil slice and writes a present empty list as []. encoding/json reads omitzero
// from Go 1.24, and an older build writes a nil slice as null, which instance validation reads as absent. A
// required field has neither option: an unset slice or pointer is written null, and an unset scalar as its
// zero value. A nil inner slice of a nested List is written as a null element, which instance validation
// refuses.
//
// # Associations and the Graph Aggregate
//
// An EDGE_ struct holds the target's primary key under "_target_" keys, with the association's own properties
// beside them, the shape an instance document gives an association:
//
//	type EDGE_Person_employer_Company struct {
//		TargetID string    `json:"_target_id"` // the target Company's primary key
//		Since    time.Time `json:"since"`      // an edge property
//	}
//
// A to-one association is a *EDGE_ field and a to-many one a []*EDGE_ field. Every subtype that inherits an
// association points at the struct of the type that declares it. A composition is a []*Child field for every
// multiplicity, since an instance document holds an array for (one) too.
//
// Graph holds one slice field per concrete type the entry schema can name, keyed by its
// [github.com/simon-lentz/yammm/schema.AddressableTag]:
//
//	type Graph struct {
//		Person []*Person `json:"Person,omitempty"`
//		Region []*Region `json:"common.Region,omitempty"`
//	}
//
// So an instance document decodes into Graph, once it holds no byte order mark and none of JSONC's comments
// and trailing commas. A type the entry schema reaches only through another import has a struct and no Graph
// field.
//
// # Raw Properties
//
// RawProperties returns a value as the Properties of a [github.com/simon-lentz/yammm/instance.RawInstance],
// its compositions and edges included:
//
//	valid, err := validator.ValidateOne(ctx, "Person", instance.RawInstance{Properties: person.RawProperties()})
//
// A nil field has no key, so an edge that was never set is absent, and an unset scalar of a required field is
// its zero value. A value that composes itself overflows the stack, which ends the program.
//
// # Embedded Source
//
// SerializedSources returns every source the schema's load held, by key, and SerializedEntry names the
// entry's key. Re-load them with [github.com/simon-lentz/yammm/schema.LoadSourcesWithEntry] and
// [github.com/simon-lentz/yammm/schema.WithSyntheticRoot] and no module root, which reads no disk. SchemaHash
// is the schema's [github.com/simon-lentz/yammm/schema.StructuralHash].
//
// A key is never an absolute path, so one build of the generator gives the same bytes in every checkout:
//
//   - The entry keys by its path under the load's module root
//     ([github.com/simon-lentz/yammm/schema.Schema.ModuleRoot]), with ".." segments when it lies outside it.
//   - A file entry loaded with no root keys against its own directory, or against the nearest ancestor under
//     which the re-load can read every key and import.
//   - A [github.com/simon-lentz/yammm/schema.LoadString] source keys by the base name it was loaded under,
//     in NFC.
//   - An imported source keys by the text that imports it, resolved against its importer's key. So an import
//     through a symlinked directory keys by the path the import names and not by where the link resolves.
//   - A source nothing imports keys as the entry does.
//
// [Marshal] re-loads the store as emitted before it returns, and requires the input's StructuralHash.
//
// # Error Conditions
//
// [Marshal] returns an error, and no output, when:
//
//   - [CheckPackageName] refuses the [WithPackageName] value ([ErrInvalidPackageName]);
//   - [CheckInitialism] refuses a [WithInitialisms] acronym ([ErrInvalidInitialism]);
//   - one source is imported by two paths under two keys, or two sources take one key, which a relative
//     import through a symlink can cause: no store re-loads either;
//   - a source has no path relative to the root, such as one on another drive, or a LoadString name has no
//     base, such as ".";
//   - the re-load's key rule refuses a key: one that holds a backslash or a character that does not print,
//     or that looks absolute;
//   - the path of the module root, or of the directory of a file entry loaded with no root, now holds a
//     symlink loop or runs through a file;
//   - the generator meets a bug of its own: output that does not parse or type-check, imports another
//     package or never settles under gofmt, or a store that fails the re-load check. A store that does not
//     re-load wraps the load's *[github.com/simon-lentz/yammm/diagnostic.ResultError].
//
// # Output Guarantees
//
// The output is deterministic, and gofmt leaves it as written. Type-checking needs no Go toolchain, GOROOT or
// build cache. The package name derived from the schema name is the name lowered, with its underscores
// dropped, and takes a "_" suffix when it is a keyword, a predeclared identifier, "main", "init" or
// "documentation".
//
// [Marshal] is safe for concurrent use.
//
// # Names
//
// Every top-level declaration shares one namespace. The names Graph, SchemaHash, SerializedSources,
// SerializedEntry, SerializedModel, SerializedModelEntry and Date are reserved. Each entity has a bare
// spelling:
//
//   - a type or a DataType: its name as an exported identifier, under the initialisms (URL for Url);
//   - an EDGE_ struct: EDGE_<Owner>_<edge>_<Target>, where <edge> is the relation's name in lower case;
//   - an inline enum: <Owner><Field>, where <Owner> is the bare spelling of its type or its EDGE_ struct;
//   - the inline enum a List DataType holds: <DataType>Element;
//   - an enum value constant: its enum's bare spelling and the value as an exported identifier ("a-b" gives
//     AB);
//   - a label constant: "Label" and its type's bare spelling;
//   - a relationship type constant: "Rel" and the relation's name in lower case, as an exported identifier
//     (RelWorksAt for WORKS_AT).
//
// An entity takes its bare spelling when no other entity and no reserved name has it. Otherwise every
// claimant takes its exact spelling:
//
//	Type_<schema>__<Name>                                   a type
//	DataType_<schema>__<Name>                               a data type
//	Association_<schema>__<Owner>__<RELATION>               an EDGE_ struct
//	Enum_<schema>__<Owner>__<field>                         an inline enum on a type
//	AssociationEnum_<schema>__<Owner>__<RELATION>__<field>  an inline enum on an edge
//	Element_<schema>__<DataType>                            a List element enum
//	Const_<its enum's exact spelling>__<value>              an enum value constant
//	Label_<schema>__<Name>                                  a label constant
//	Rel_<RELATION>                                          a relationship type constant
//
// Each part writes a rune other than a letter or a digit as "_<hex>_", its code point in upper-case
// hexadecimal, save the enum part of a value constant, which is already exact. So Url and URL in schema geo
// are Type_geo__Url and Type_geo__URL, and a contested LevelAB, the value "a-b" of Level, is
// Const_DataType_geo__Level__a_2D_b.
//
// A bare spelling either starts "EDGE_" or holds "_" only after a digit or an "X" and before a digit. An
// exact spelling holds "_" directly after its word, which ends in another letter and is never "EDGE", so no
// bare spelling is an exact one. An exact spelling reads back to one family and one identity, so no two
// entities share one. A name therefore depends on the set of claims and never on their order. A declaration
// or [WithLabels] added can move an entity to its exact spelling but never give its name to another.
//
// The fields of one struct share a namespace of their own, with the method RawProperties where the struct has
// it. A field's bare spelling is its property's name, or its relation's name in lower case, as an exported
// identifier. An EDGE_ struct's key field is "Target" and then the key property's. A field whose bare spelling
// another field or the method has takes "Field_" and its wire key. A Graph field takes its type's Go name.
package gogen
