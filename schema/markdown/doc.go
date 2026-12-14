// Package markdown generates a Markdown reference document, with a Mermaid class diagram, from a yammm schema
// and its whole import closure. [Marshal] takes a loaded schema and returns one document in GitHub-flavored
// Markdown. It reads no instance data, and it returns a plain error, since its only failures are generator
// bugs.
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
// An invariant shows its message as a quoted Go string literal, its doc comment, and its declaration as the
// source lays it out.
//
// # Anchors
//
// Each internal link uses the anchor GitHub gives the heading it names: the heading's slug, suffixed -1, -2,
// and so on when an earlier heading took it. A Markdown heading inside a doc comment takes an anchor too.
// When a doc comment may hold one, the generator reads the emitted document with a CommonMark parser and
// allocates over every heading it reads.
//
// The parser is goldmark and not GitHub's cmark-gfm, so where the two read a doc comment differently, a link
// can land on another heading.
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
// A doc comment is written as its author's Markdown, so its links, tables and headings are not checked. Two
// things are changed:
//
//   - The "<" that starts raw HTML is escaped, so the HTML shows as its text. In a block, the generator
//     finds raw HTML as goldmark reads the comment, and where cmark-gfm reads it otherwise, such as after a
//     URL that runs through a backslash, the HTML can reach the document.
//   - A fenced code block the comment leaves open is closed at its end.
//
// An escape inside a code span shows only when its line, unescaped, would open an HTML block and so break the
// span.
//
// A description cell holds the comment on one line, which GitHub reads as inline Markdown, so a heading, a
// list, a quote or a table shows as its characters. The text is folded as cmark-gfm reads it:
//
//   - A line break becomes <br>, with a space beside it where an emphasis delimiter or a www link needs one.
//     Inside a code span or the white space of a link's tail it becomes a space, and inside a link's
//     destination or title the reference &#10;.
//   - A backslash that ends a line before a line of text is the hard break and gives way to the <br>. One
//     before a blank line is doubled.
//   - A pipe after an even run of backslashes gains one, and a code span that holds a pipe becomes a <code>
//     element, since the table drops a backslash before a pipe.
//   - The "(" after a link text is escaped when no tail forms there, and the "<" of a declaration is escaped
//     when nothing ends it.
//
// # Schema Text
//
// Every other text the schema supplies renders literally. A property's name and type and a DataType's name
// and definition are code spans, or <code> elements where a code span cannot hold the text. Other text is
// escaped for Markdown. GitHub links a www host, a URL and an email address even through an escape, so an
// empty HTML comment splits each. It reads a pair of dollars as math, so each dollar outside code stands in a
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
// Before it returns, [Marshal] reads its own text back with a CommonMark parser, each doc comment replaced by
// a placeholder, and returns an error when:
//
//   - a block is left open at the end;
//   - the headings are not exactly the ones it wrote, each with an anchor of its own that its slug gives;
//   - a link is not one it wrote to such a heading, or raw HTML is not a tag it writes;
//   - a table does not have the columns and rows it wrote, or a description cell holds a line break;
//   - a line of the class diagram is not one of the forms it writes.
//
// Each is a generator bug. No schema is refused for its names or its doc comments.
//
// [Marshal] is safe for concurrent use. Annotations do not appear in the document.
//
// # Dependencies
//
//	schema/markdown  ──imports──▶  location, schema, github.com/yuin/goldmark,
//	                               github.com/yuin/goldmark/ast,
//	                               github.com/yuin/goldmark/extension,
//	                               github.com/yuin/goldmark/extension/ast,
//	                               github.com/yuin/goldmark/text
package markdown
