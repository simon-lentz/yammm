// Package markdown generates a Markdown reference document, with a Mermaid class diagram, from a yammm schema
// and its whole import closure. [Marshal] takes a loaded schema and returns one document in GitHub-flavored
// Markdown. It reads no instance data.
//
// # Document Structure
//
//   - "# Schema <Name>": the title and the schema's doc comment.
//   - "## Class Diagram": one Mermaid classDiagram fence over the import closure, omitted under
//     [WithClassDiagram] false.
//   - "## Types": one "### <TypeName>" section per entry-schema type in declaration order, with its badges,
//     doc comment, property table, associations, compositions and invariants.
//   - "## Data Types": a table of the schema's named DataTypes.
//   - "## Schema <Name> (imported as <alias>)": one section per imported schema in closure order. A schema
//     the entry does not import directly heads as "## Schema <Name>".
//
// A section with nothing to say is omitted, except an imported schema's heading and the class diagram.
//
// A type is named as the entry schema names it: the bare name for its own types, the tag "<alias>.<TypeName>"
// for one it imports directly ([github.com/simon-lentz/yammm/schema.AddressableTag]), and "<TypeName>
// (<schemaName>)" for one it reaches only through another import. An inherited property, relation or
// invariant names the ancestor that declares it, as "from <Owner>".
//
// An invariant shows its message as a string literal the schema reads back, its doc comment, and its
// declaration as the source lays it out.
//
// # Anchors
//
// Each internal link uses the anchor GitHub gives the heading it names: the heading's slug, suffixed -1, -2,
// and so on when an earlier heading took it. A doc comment's heading takes an anchor too, so the generator
// allocates over every heading it writes, in document order.
//
// # Class Diagram
//
// A class lists its own members, each with its DataType's name or its bare kind; the per-type tables hold
// the constraints.
// Inheritance edges convey inherited members and relations. An abstract type carries <<Abstract>>, and a part
// type that is not abstract <<Part>>. An edge label is the relation's name and its DSL multiplicity.
//
// A class id is the type's display name with every character but an ASCII letter, a digit or an underscore
// made an underscore, and every "direction" written "direc_tion". A later clash takes the suffix _2, _3, and
// so on. A class whose id differs from its name carries the name as a label. That form needs Mermaid 10.1.0
// or later, and a document that uses it says so before the fence.
//
// Mermaid shows a size message in place of a diagram over its maxTextSize, 50,000 characters by default, and
// the generator splits none. [WithClassMembers] false makes a large diagram shorter.
//
// # Doc Comments
//
// A doc comment is a Go doc comment (go.dev/doc/comment), written as go/doc/comment's Printer writes Markdown.
// Its headings sit one level below the section that holds it. A doc link of a type's name links that type's
// section in the declaring schema, and one of an import alias and a type's name that type's section in the
// import; any other bracketed text reads literally. What the printer leaves and GitHub reads as syntax is
// escaped as schema text is: a dollar, a tilde, an ampersand, a ">", a heading's "#" and an autolink.
//
// A description cell holds the comment on one line: a heading as its text, blocks apart by two <br>
// elements, list items by one, and a code block as a <code> element.
//
// # Schema Text
//
// Every other text the schema supplies renders literally. A property's name and type and a DataType's name
// and definition are code spans, or <code> elements where a code span cannot hold the text. Other text is
// escaped for Markdown. GitHub links a www host, a URL and an email address even through an escape, so an
// empty <span> element splits each. It reads a pair of dollars as math, so each dollar outside code stands in a
// <span>.
//
// In the diagram, a class label writes every character but an ASCII letter or digit, a dot, and an underscore
// between two of them as an entity code. An edge label and a member line write the characters Mermaid reads
// as syntax so, and the multiplicity one:many as one#58;many.
//
// # Output Guarantees
//
// The same schema, options and build of the generator give the same bytes, with no absolute path, so a
// committed document can be checked by regenerating it. docs/API.md's Versioning Policy states how the
// document may change.
//
// [Marshal] is safe for concurrent use. Annotations do not appear in the document.
package markdown
