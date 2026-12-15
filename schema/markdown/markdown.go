package markdown

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
	"github.com/yuin/goldmark"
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
// the package doc describes. The output is deterministic, and its structure is verified before return. An
// error reports a generator bug, and is never a *[github.com/simon-lentz/yammm/diag.ResultError]. Marshal
// panics on a zero Schema.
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

// marshal emits the document, emits it again when the read of its headings moved an anchor of the outline,
// and returns it checked once [generator.readComments] finds nothing to emit again for.
func (g *generator) marshal() ([]byte, error) {
	for {
		g.emitDocument()
		if g.authorHeadings {
			moved, err := g.reanchor()
			if err != nil {
				return nil, err
			}
			if moved {
				g.reset()
				g.emitDocument()
			}
		}
		again, err := g.readComments()
		if err != nil {
			return nil, err
		}
		if !again {
			return g.finish()
		}
		g.reset()
	}
}

// readComments reads the emitted document as cmark-gfm does, and its blocks as goldmark does when it holds "]:",
// and reports whether to emit it again. A first read that finds definitions emits again with them; any other
// forces an escape at each "<" a doc comment holds as raw HTML.
func (g *generator) readComments() (bool, error) {
	doc := g.buf.Bytes()
	read := readCmark(doc, references{limit: max(len(doc), expansionCap)})
	if !g.refsRead {
		g.refsRead = true
		if len(read.refs) > 0 {
			// The comments were read without each other's definitions: read nothing more of this emission.
			g.refs, g.closedDocs = read.refs, map[string]string{}
			return true, nil
		}
	}
	starts := read.starts
	if bytes.Contains(doc, []byte("]:")) {
		// goldmark also reads a definition over the whole document, and each one holds a "]:".
		starts = append(starts, g.blockStarts(doc)...)
	}
	slices.Sort(starts)
	forced := false
	k, entered := 0, -1
	var from, ordinal, held int
	var own []int
	for _, at := range slices.Compact(starts) {
		for k < len(g.authored) && g.authored[k].end <= at {
			k++
		}
		if k == len(g.authored) {
			break
		}
		a := g.authored[k]
		if at < a.start {
			continue
		}
		if entered != k {
			entered, from, ordinal, held, own = k, a.start, 0, len(g.forced[k]), nil
			if a.cell != "" {
				own = cellTags(a.cell, g.refs)
			}
		}
		ordinal += bytes.Count(doc[from:at], []byte("<"))
		from = at
		for len(own) > 0 && own[0] < ordinal {
			own = own[1:]
		}
		if len(own) > 0 && own[0] == ordinal {
			continue
		}
		if _, found := slices.BinarySearch(g.forced[k][:held], ordinal); found {
			return false, fmt.Errorf("markdown: the document reads raw HTML at %d, which the doc comment escapes", at)
		}
		g.forced[k] = append(g.forced[k], ordinal)
		forced = true
	}
	for k := range g.forced {
		slices.Sort(g.forced[k])
	}
	return forced, nil
}

// blockStarts returns where goldmark reads raw HTML or a line of an HTML block in doc, save in a description
// cell, whose inline text can hide no heading from the anchors goldmark allocates.
func (g *generator) blockStarts(doc []byte) []int {
	_, starts := htmlStarts(parseDocument(g.md, doc), doc)
	kept, k := starts[:0], 0
	for _, at := range starts {
		for k < len(g.authored) && g.authored[k].end <= at {
			k++
		}
		if k < len(g.authored) && g.authored[k].start <= at && g.authored[k].cell != "" {
			continue
		}
		kept = append(kept, at)
	}
	return kept
}

// reanchor allocates every anchor over the headings read in the emitted document, doc-comment headings
// included, and reports whether an outline anchor moved. Heading text does not depend on anchors, so a second
// emission allocates the same ones.
func (g *generator) reanchor() (bool, error) {
	src := g.buf.Bytes()
	read, err := documentHeadings(g.md, parseDocument(g.md, src), src)
	if err != nil {
		return false, fmt.Errorf("markdown: %w", err)
	}
	at := make(map[int]int, len(g.outline))
	for i, h := range g.outline {
		at[h.offset] = i
	}
	var alloc anchorAllocator
	anchors := make([]string, len(g.outline))
	found := 0
	for _, p := range read {
		if i, own := at[p.offset]; own {
			anchors[i] = alloc.allocate(g.outline[i].text)
			found++
		} else {
			alloc.allocate(p.text)
		}
	}
	if found != len(g.outline) {
		return false, fmt.Errorf("markdown: the document reads %d of its %d headings", found, len(g.outline))
	}
	moved := false
	for i, anchor := range anchors {
		if g.outline[i].anchor != anchor {
			g.outline[i].anchor = anchor
			moved = true
		}
	}
	for _, h := range g.outline {
		if h.kind == kindTypeSection {
			g.types[h.typ.ID()].anchor = h.anchor
		}
	}
	return moved, nil
}

func (g *generator) reset() {
	g.authored = nil
	g.buf.Reset()
	g.links = nil
	g.tables = nil
	g.labelled = false
	g.diagramAt = -1
}

func (g *generator) finish() ([]byte, error) {
	if err := g.selfCheck(); err != nil {
		return nil, err
	}
	return g.buf.Bytes(), nil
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
	offset int           // where emitDocument wrote the heading line
	schema schema.Schema // kindDataTypes, kindImportedSchema
	typ    schema.Type   // kindTypeSection
}

func (g *generator) emitDocument() {
	for i, h := range g.outline {
		if i > 0 {
			g.buf.WriteString("\n")
		}
		g.outline[i].offset = g.buf.Len() // every case below writes its heading first
		switch h.kind {
		case kindTitle:
			g.buf.WriteString("# " + h.md + "\n")
			if doc := g.entry.Documentation(); doc != "" {
				g.buf.WriteString("\n")
				g.writeAuthorText(doc, false)
				g.buf.WriteString("\n")
			}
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
			g.writeDataTypeTable(slices.Collect(h.schema.DataTypes()))
		case kindImportedSchema:
			g.buf.WriteString("## " + h.md + "\n")
			if doc := h.schema.Documentation(); doc != "" {
				g.buf.WriteString("\n")
				g.writeAuthorText(doc, false)
				g.buf.WriteString("\n")
			}
		}
	}
}

func (g *generator) writeDataTypeTable(dts []schema.DataType) {
	tw := g.newTable(0, "Name", "Definition", "Description")
	for _, dt := range dts {
		tw.row(codeCellOf(dt.Name()), codeCellOf(dt.Constraint().String()), g.descriptionCellOf(dt.Documentation()))
	}
}

// selfCheck verifies the structure the generator wrote, as the package doc's Output Guarantees states. It
// reads ownText, so no doc comment decides the verdict, and a failure is a generator bug.
func (g *generator) selfCheck() error {
	own, at := g.ownText()
	doc := probeText(g.md, own)
	if _, open := doc.open(); open {
		return errors.New("markdown: self-check: the document ends inside an open block")
	}
	root, out := doc.root, doc.src
	read, err := markdownHeadings(root, out)
	if err != nil {
		return fmt.Errorf("markdown: self-check: %w", err)
	}
	anchors := make(map[string]bool, len(g.outline))
	for _, h := range g.outline {
		got, ok := read[at(h.offset)]
		if !ok || got.Parent() != root {
			return fmt.Errorf("markdown: self-check: heading %q is not read as a top-level heading", h.text)
		}
		text, err := textContent(g.md, got, out)
		switch {
		case err != nil:
			return fmt.Errorf("markdown: self-check: %w", err)
		case got.Level != h.level || text != h.text:
			return fmt.Errorf("markdown: self-check: heading %q is read as level %d %q", h.text, got.Level, text)
		case !isAnchorOf(h.anchor, slug(h.text)):
			return fmt.Errorf("markdown: self-check: heading %q takes anchor #%s, which is neither its slug #%s nor a numbered form of it", h.text, h.anchor, slug(h.text))
		case anchors[h.anchor]:
			return fmt.Errorf("markdown: self-check: two headings take anchor #%s", h.anchor)
		}
		anchors[h.anchor] = true
		delete(read, at(h.offset))
	}
	if len(read) > 0 {
		text, err := textContent(g.md, read[slices.Min(slices.Collect(maps.Keys(read)))], out)
		if err != nil {
			return fmt.Errorf("markdown: self-check: %w", err)
		}
		return fmt.Errorf("markdown: self-check: text outside doc comments is read as the heading %q", text)
	}
	links := map[string]int{}
	for _, a := range g.links {
		links[a]++
	}
	linked, err := ownInlines(root, out)
	if err != nil {
		return fmt.Errorf("markdown: self-check: %w", err)
	}
	for _, a := range slices.Sorted(maps.Keys(linked)) {
		if links[a] == 0 {
			return fmt.Errorf("markdown: self-check: internal link #%s is read %d times outside doc comments and written by no emitter", a, linked[a])
		}
	}
	for _, a := range slices.Sorted(maps.Keys(links)) {
		n := links[a]
		if !anchors[a] {
			return fmt.Errorf("markdown: self-check: internal link #%s resolves to no emitted heading", a)
		}
		if linked[a] != n {
			return fmt.Errorf("markdown: self-check: internal link #%s is written %d times and read %d", a, n, linked[a])
		}
	}
	shapes, err := tables(root, out)
	if err != nil {
		return fmt.Errorf("markdown: self-check: %w", err)
	}
	for _, tw := range g.tables {
		if tw.bad != "" {
			return fmt.Errorf("markdown: self-check: %s", tw.bad)
		}
		got, ok := shapes[at(tw.offset)]
		if !ok {
			return errors.New("markdown: self-check: a table the generator wrote is not read as a table")
		}
		if got.cols != tw.cols || got.rows != tw.rows {
			return fmt.Errorf("markdown: self-check: a table written with %d columns and %d rows is read with %d and %d", tw.cols, tw.rows, got.cols, got.rows)
		}
	}
	if g.diagramAt >= 0 {
		body, ok := fencedCodeAt(root, out, at(g.diagramAt))
		if !ok {
			return errors.New("markdown: self-check: the class diagram is not read as a fenced code block")
		}
		if err := checkDiagram(body); err != nil {
			return fmt.Errorf("markdown: self-check: %w", err)
		}
	}
	return nil
}

// isAnchorOf reports whether anchor is one anchorAllocator gives a heading that slugs to base.
func isAnchorOf(anchor, base string) bool {
	suffix, ok := strings.CutPrefix(anchor, base)
	if !ok || suffix == "" {
		return ok
	}
	n, err := strconv.Atoi(strings.TrimPrefix(suffix, "-"))
	return err == nil && n > 0 && suffix == "-"+strconv.Itoa(n)
}

// docStandIn is the paragraph the self-check reads in place of a doc comment's block.
const docStandIn = "doc"

// ownText returns the emitted document with each doc comment replaced, a block by docStandIn and a
// description cell by an empty cell. It also returns the function that maps an offset of the generator's own
// text to its offset there.
func (g *generator) ownText() ([]byte, func(int) int) {
	doc := g.buf.Bytes()
	if len(g.authored) == 0 {
		return doc, func(offset int) int { return offset }
	}
	own := make([]byte, 0, len(doc))
	// shorter[i] is how much shorter the text before g.authored[i] is there.
	shorter := make([]int, len(g.authored)+1)
	from := 0
	for i, a := range g.authored {
		own = append(append(own, doc[from:a.start]...), a.standIn...)
		from = a.end
		shorter[i+1] = shorter[i] + (a.end - a.start) - len(a.standIn)
	}
	own = append(own, doc[from:]...)
	return own, func(offset int) int {
		i, _ := slices.BinarySearchFunc(g.authored, offset, func(a authorText, offset int) int { return a.end - 1 - offset })
		return offset - shorter[i]
	}
}

// writtenAsIs reports whether doc holds nothing raw HTML or an open block needs: no "<", and no run of three
// backticks or tildes.
func writtenAsIs(doc string) bool {
	return !strings.Contains(doc, "<") && !strings.Contains(doc, "```") && !strings.Contains(doc, "~~~")
}

// closed returns doc with its raw HTML escaped, the "<" at each ordinal of forced among them, and the fenced code
// block it leaves open closed. A text with no forced escape is read once per distinct text.
func (g *generator) closed(doc string, forced []int) string {
	if writtenAsIs(doc) {
		return doc
	}
	if text, ok := g.closedDocs[doc]; ok && len(forced) == 0 {
		return text
	}
	text := doc
	if strings.Contains(doc, "<") {
		text = escapeRawHTML(g.md, doc, g.refs, forced)
	}
	text = closeAuthorText(g.md, text)
	if len(forced) == 0 {
		g.closedDocs[doc] = text
	}
	return text
}

// writeAuthorText writes a doc comment as a block, indented under its bullet when underBullet is set.
func (g *generator) writeAuthorText(doc string, underBullet bool) {
	text := g.closed(doc, g.forced[len(g.authored)])
	standIn := docStandIn
	if underBullet {
		text, standIn = indentUnderBullet(text), indentUnderBullet(standIn)
	}
	start := g.buf.Len()
	g.buf.WriteString(text)
	g.authored = append(g.authored, authorText{start: start, end: g.buf.Len(), standIn: standIn})
	g.authorHeadings = g.authorHeadings || mayHoldMarkdownHeading(doc)
}

// authorText is a doc comment's byte range in the emitted document, the text the self-check reads in its place,
// and the comment a description cell holds.
type authorText struct {
	start, end int
	standIn    string
	cell       string
}

// mayHoldMarkdownHeading reports whether doc holds what a Markdown heading needs: a "#", or a line of "=" or
// of "-" alone under its block quote markers and indentation.
func mayHoldMarkdownHeading(doc string) bool {
	if strings.Contains(doc, "#") {
		return true
	}
	for line := range strings.SplitSeq(doc, "\n") {
		line = strings.Trim(line, " \t>")
		if line != "" && (strings.Trim(line, "=") == "" || strings.Trim(line, "-") == "") {
			return true
		}
	}
	return false
}

// tableWriter writes one table into the document and records its shape. It also records a row the parser
// cannot report: one with a line break, or with a cell count other than the header's, which GitHub's tables
// pad or trim.
type tableWriter struct {
	g      *generator
	indent string
	cols   int
	rows   int
	offset int
	bad    string
}

// tableCell is one cell's Markdown, or the doc comment it holds, which the self-check reads as an empty cell.
type tableCell struct {
	md     string
	doc    string
	author bool
}

func codeCellOf(s string) tableCell { return tableCell{md: codeCell(s)} }

// descriptionCellOf holds a doc comment for a table cell, which the row writes. No block opens in a cell, so the
// comment takes no closer.
func (g *generator) descriptionCellOf(doc string) tableCell {
	return tableCell{doc: doc, author: true}
}

// newTable writes a table's header and separator rows, indented by indent, and returns the writer for its
// body rows.
func (g *generator) newTable(indent int, cols ...string) *tableWriter {
	tw := &tableWriter{g: g, indent: strings.Repeat(" ", indent), cols: len(cols), offset: g.buf.Len()}
	g.tables = append(g.tables, tw)
	header := make([]tableCell, len(cols))
	sep := make([]tableCell, len(cols))
	for i, c := range cols {
		header[i], sep[i] = tableCell{md: c}, tableCell{md: "---"}
	}
	tw.write(header)
	tw.write(sep)
	return tw
}

func (tw *tableWriter) row(cells ...tableCell) {
	switch {
	case tw.bad != "":
	case len(cells) != tw.cols:
		tw.bad = fmt.Sprintf("table row has %d cells, its header %d", len(cells), tw.cols)
	case slices.ContainsFunc(cells, func(c tableCell) bool { return strings.ContainsAny(c.md, "\r\n") }):
		tw.bad = "a table cell holds a line break"
	}
	tw.rows++
	tw.write(cells)
}

// write writes one row of cells and records each doc comment's place in the document. An empty one has no
// place to record.
func (tw *tableWriter) write(cells []tableCell) {
	g := tw.g
	g.buf.WriteString(tw.indent + "|")
	for _, c := range cells {
		g.buf.WriteByte(' ')
		start := g.buf.Len()
		if !c.author {
			g.buf.WriteString(c.md)
		} else if md := descriptionCell(c.doc, g.refs, g.forced[len(g.authored)]); md != "" {
			if strings.ContainsAny(md, "\r\n") && tw.bad == "" {
				tw.bad = "a table cell holds a line break"
			}
			g.buf.WriteString(md)
			g.authored = append(g.authored, authorText{start: start, end: g.buf.Len(), cell: c.doc})
		}
		g.buf.WriteString(" |")
	}
	g.buf.WriteByte('\n')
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
	sources    schema.Sources
	contents   map[location.SourceID][]byte // read once
	cfg        config

	md         goldmark.Markdown
	links      []string     // of every internal link emitted
	authored   []authorText // in document order
	tables     []*tableWriter
	closedDocs map[string]string // each doc comment's text as closed writes it, by its text

	// refs is the link reference definitions the first read of the document finds, which every doc comment is
	// read with, and forced the ordinals of the "<" each doc comment escapes because a read finds raw HTML there,
	// by its index in authored.
	refs     map[string]int
	refsRead bool
	forced   map[int][]int

	// authorHeadings records that a doc comment written as a block may hold a Markdown heading, which takes
	// an anchor the outline did not allocate.
	authorHeadings bool

	// labelled records that writeClass emitted a labelled class, which the floor sentence is about.
	labelled bool
	// diagramAt is where the class diagram's fence starts, or -1 when the document has none.
	diagramAt int
}

func newGenerator(s schema.Schema, cfg config) *generator {
	g := &generator{
		entry:      s,
		closure:    slices.Collect(s.Closure()),
		declaredIn: map[schema.TypeID]schema.Schema{},
		types:      make(map[schema.TypeID]*typeEntry),
		sources:    s.Sources(),
		contents:   map[location.SourceID][]byte{},
		cfg:        cfg,
		md:         newParser(),
		closedDocs: map[string]string{},
		forced:     map[int][]int{},
		diagramAt:  -1,
	}
	mermaidIDs := map[string]bool{}
	for _, sch := range g.closure {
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

// link renders a link to e's section and records its anchor for the self-check.
func (g *generator) link(e *typeEntry) string {
	g.links = append(g.links, e.anchor)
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
