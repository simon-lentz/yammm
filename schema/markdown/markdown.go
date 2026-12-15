package markdown

import (
	"bytes"
	"slices"
	"strconv"
	"strings"

	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

// Option configures [Marshal].
type Option func(*config)

type config struct {
	classDiagram bool
	classMembers bool
}

// WithClassDiagram includes or omits the Mermaid class-diagram section (default true).
func WithClassDiagram(include bool) Option {
	return func(c *config) {
		c.classDiagram = include
	}
}

// WithClassMembers includes or omits the member lines inside each diagram class (default true). With false,
// classes keep their stereotypes and edges.
func WithClassMembers(include bool) Option {
	return func(c *config) {
		c.classMembers = include
	}
}

// Marshal renders a schema and its transitive import closure as one self-contained Markdown document, which
// the package doc describes. The output is deterministic, and the error is always nil. Marshal panics on a zero
// Schema.
func Marshal(s schema.Schema, opts ...Option) ([]byte, error) {
	if s.IsZero() {
		panic("markdown.Marshal: zero Schema")
	}
	cfg := config{classDiagram: true, classMembers: true}
	for _, o := range opts {
		o(&cfg)
	}
	return newGenerator(s, cfg).marshal()
}

// marshal emits the document, and emits it again when a doc comment's heading moved an anchor of the outline.
func (g *generator) marshal() ([]byte, error) {
	g.emitDocument()
	if g.reanchor() {
		g.buf.Reset()
		g.headings = nil
		g.labelled = false
		g.emitDocument()
	}
	return g.buf.Bytes(), nil
}

// writtenHeading is one heading the document holds, in document order: its text, and its index in the outline,
// or -1 for a doc comment's heading.
type writtenHeading struct {
	text    string
	outline int
}

// reanchor allocates every anchor over the headings written, each doc comment's included, and reports whether an
// outline anchor moved. Heading text does not depend on anchors, so a second emission writes the same headings.
func (g *generator) reanchor() bool {
	if len(g.headings) == len(g.outline) {
		return false
	}
	var alloc anchorAllocator
	moved := false
	for _, h := range g.headings {
		anchor := alloc.allocate(h.text)
		if h.outline >= 0 && g.outline[h.outline].anchor != anchor {
			g.outline[h.outline].anchor = anchor
			moved = true
		}
	}
	for _, h := range g.outline {
		if h.kind == kindTypeSection {
			g.types[h.typ.ID()].anchor = h.anchor
		}
	}
	return moved
}

type outlineKind int

const (
	kindTitle outlineKind = iota
	kindClassDiagram
	kindTypes
	kindTypeSection
	kindDataTypes
	kindImportedSchema
)

// outlineEntry is one heading of the document, in document order. The outline allocates every anchor and is
// what emitDocument walks, so the headings written and the anchors linked to are one list.
type outlineEntry struct {
	kind   outlineKind
	level  int
	text   string // as rendered, which the anchor is derived from
	md     string // as Markdown source, with inline syntax escaped
	anchor string
	schema schema.Schema // kindDataTypes, kindImportedSchema
	typ    schema.Type   // kindTypeSection
}

func (g *generator) emitDocument() {
	for i, h := range g.outline {
		if i > 0 {
			g.buf.WriteString("\n")
		}
		g.headings = append(g.headings, writtenHeading{text: h.text, outline: i}) // every case below writes its heading first
		switch h.kind {
		case kindTitle:
			g.buf.WriteString("# " + h.md + "\n")
			g.writeDocBlock(g.entry, g.entry.Documentation(), 2, false)
		case kindClassDiagram:
			g.emitClassDiagram(h)
		case kindTypes:
			g.buf.WriteString("## " + h.md + "\n")
		case kindTypeSection:
			g.emitTypeSection(h.typ)
		case kindDataTypes:
			hashes := "##"
			if h.level == 3 {
				hashes = "###"
			}
			g.buf.WriteString(hashes + " " + h.md + "\n\n")
			g.writeDataTypeTable(h.schema, slices.Collect(h.schema.DataTypes()))
		case kindImportedSchema:
			g.buf.WriteString("## " + h.md + "\n")
			g.writeDocBlock(h.schema, h.schema.Documentation(), 3, false)
		}
	}
}

func (g *generator) writeDataTypeTable(sch schema.Schema, dts []schema.DataType) {
	tw := g.newTable(0, "Name", "Definition", "Description")
	for _, dt := range dts {
		tw.row(codeCell(dt.Name()), codeCell(dt.Constraint().String()), g.docCell(sch, dt.Documentation()))
	}
}

// tableWriter writes one table into the document. Each cell is Markdown on one line.
type tableWriter struct {
	g      *generator
	indent string
}

// newTable writes a table's header and separator rows, indented by indent, and returns the writer for its
// body rows.
func (g *generator) newTable(indent int, cols ...string) *tableWriter {
	tw := &tableWriter{g: g, indent: strings.Repeat(" ", indent)}
	sep := make([]string, len(cols))
	for i := range cols {
		sep[i] = "---"
	}
	tw.row(cols...)
	tw.row(sep...)
	return tw
}

func (tw *tableWriter) row(cells ...string) {
	b := &tw.g.buf
	b.WriteString(tw.indent + "|")
	for _, c := range cells {
		b.WriteString(" " + c + " |")
	}
	b.WriteByte('\n')
}

// typeEntry records how one type in the closure is addressed in the emitted document.
type typeEntry struct {
	typ       schema.Type
	display   string // see displayName
	displayMD string // display with inline Markdown syntax escaped
	anchor    string
	mermaidID string
}

type generator struct {
	buf        bytes.Buffer
	entry      schema.Schema
	closure    []schema.Schema
	declaredIn map[schema.TypeID]schema.Schema
	types      map[schema.TypeID]*typeEntry
	outline    []outlineEntry
	headings   []writtenHeading
	bySource   map[location.SourceID]schema.Schema
	sources    schema.Sources
	contents   map[location.SourceID][]byte // read once
	cfg        config

	// labelled records that writeClass emitted a labelled class, which the floor sentence is about.
	labelled bool
}

func newGenerator(s schema.Schema, cfg config) *generator {
	g := &generator{
		entry:      s,
		closure:    slices.Collect(s.Closure()),
		declaredIn: map[schema.TypeID]schema.Schema{},
		bySource:   map[location.SourceID]schema.Schema{},
		types:      make(map[schema.TypeID]*typeEntry),
		sources:    s.Sources(),
		contents:   map[location.SourceID][]byte{},
		cfg:        cfg,
	}
	mermaidIDs := map[string]bool{}
	for _, sch := range g.closure {
		g.bySource[sch.SourceID()] = sch
		for t := range sch.Types() {
			g.declaredIn[t.ID()] = sch
			display, displayMD := g.displayName(sch, t)
			g.types[t.ID()] = &typeEntry{
				typ:       t,
				display:   display,
				displayMD: displayMD,
				mermaidID: uniqueMermaidID(mermaidID(display), mermaidIDs),
			}
		}
	}
	g.buildOutline()
	return g
}

// displayName returns how the document names t, as text and as Markdown, by the package doc's naming rule. A
// type the entry reaches only through another import is never written as a tag, since no data file can name
// it.
func (g *generator) displayName(sch schema.Schema, t schema.Type) (string, string) {
	if tag, ok := schema.AddressableTag(g.entry, t.ID()); ok {
		return tag, escapeInline(tag)
	}
	name := sch.Name()
	return t.Name() + " (" + name + ")", t.Name() + " (" + escapeInline(name) + ")"
}

// buildOutline lists the document's headings in the order emitDocument writes them and allocates each anchor.
// A section with nothing to say has no entry.
func (g *generator) buildOutline() {
	var alloc anchorAllocator
	add := func(e outlineEntry) {
		e.anchor = alloc.allocate(e.text)
		g.outline = append(g.outline, e)
	}
	entryName := g.entry.Name()
	add(outlineEntry{kind: kindTitle, level: 1, text: "Schema " + entryName, md: "Schema " + escapeInline(entryName)})
	if g.cfg.classDiagram {
		add(outlineEntry{kind: kindClassDiagram, level: 2, text: "Class Diagram", md: "Class Diagram"})
	}
	g.addSchemaTypes(add, g.entry, true)
	for _, sch := range g.closure[1:] {
		name := sch.Name()
		text, md := "Schema "+name, "Schema "+escapeInline(name)
		if alias, ok := g.entry.FindImportAlias(sch.SourceID()); ok {
			text += " (imported as " + alias + ")"
			md += " (imported as " + alias + ")"
		}
		add(outlineEntry{kind: kindImportedSchema, level: 2, text: text, md: md, schema: sch})
		g.addSchemaTypes(add, sch, false)
	}
	for i, h := range g.outline {
		if h.kind == kindTypeSection {
			g.types[h.typ.ID()].anchor = g.outline[i].anchor
		}
	}
}

// addSchemaTypes adds one schema's type sections and its data-type table. The entry schema's sit under
// headings of their own, and an imported schema's directly under its heading.
func (g *generator) addSchemaTypes(add func(outlineEntry), sch schema.Schema, entry bool) {
	types := slices.Collect(sch.Types())
	if entry && len(types) > 0 {
		add(outlineEntry{kind: kindTypes, level: 2, text: "Types", md: "Types"})
	}
	for _, t := range types {
		e := g.types[t.ID()]
		add(outlineEntry{kind: kindTypeSection, level: 3, text: e.display, md: e.displayMD, typ: t})
	}
	if len(slices.Collect(sch.DataTypes())) > 0 {
		level := 3
		if entry {
			level = 2
		}
		add(outlineEntry{kind: kindDataTypes, level: level, text: "Data Types", md: "Data Types", schema: sch})
	}
}

// anchorAllocator hands out anchors as GitHub does: the slug of the heading text, and on a repeat the slug
// suffixed -1, -2, and so on. It skips a suffixed form an earlier heading holds.
type anchorAllocator struct {
	occurrences map[string]int
}

func (a *anchorAllocator) allocate(text string) string {
	if a.occurrences == nil {
		a.occurrences = map[string]int{}
	}
	base := slug(text)
	result := base
	for {
		if _, taken := a.occurrences[result]; !taken {
			break
		}
		a.occurrences[base]++
		result = base + "-" + strconv.Itoa(a.occurrences[base])
	}
	a.occurrences[result] = 0
	return result
}

// uniqueMermaidID returns base, or base suffixed _2, _3, and so on when an earlier class took it, and records
// the result.
func uniqueMermaidID(base string, taken map[string]bool) string {
	id := base
	for i := 2; taken[id]; i++ {
		id = base + "_" + strconv.Itoa(i)
	}
	taken[id] = true
	return id
}

// link renders a link to e's section.
func (g *generator) link(e *typeEntry) string {
	return "[" + e.displayMD + "](#" + e.anchor + ")"
}

// resolveSuper finds the closure entry for an extends reference, resolved in the schema that declares t. It
// returns false when the document holds no such type.
func (g *generator) resolveSuper(t schema.Type, ref schema.TypeRef) (*typeEntry, bool) {
	sch, ok := g.declaredIn[t.ID()]
	if !ok {
		return nil, false
	}
	super, ok := sch.ResolveType(ref)
	if !ok {
		return nil, false
	}
	e, ok := g.types[super.ID()]
	return e, ok
}
