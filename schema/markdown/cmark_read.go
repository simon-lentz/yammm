package markdown

import (
	"bytes"
	"html"
	"maps"
	"math"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/cases"
)

// inlineRead is what cmark-gfm reads in one inline text: where each raw HTML span starts, and the extent of
// each code span.
type inlineRead struct {
	html []int
	code [][2]int
}

// readInline returns how cmark-gfm reads s as inline Markdown, a link label looked up in refs, through the
// description cell's own reading.
func readInline(s string, refs *references) inlineRead {
	var r inlineRead
	f := lineFolder{src: s, out: make([]byte, 0, len(s)), reading: &r, refs: refs}
	f.fold()
	return r
}

// references is the link reference definitions a reading looks labels up in: each normalized label and the size
// cmark-gfm counts for a lookup of it. cmark-gfm finds no definition once the sizes counted would pass limit.
type references struct {
	size        map[string]int
	used, limit int
}

// lookup reports whether cmark-gfm finds a definition for the raw label, and counts its size.
func (r *references) lookup(raw string) bool {
	if r == nil || len(r.size) == 0 || len(raw) < 1 || len(raw) > maxLabelLength {
		return false
	}
	size, ok := r.size[normalizeLabel(raw)]
	if !ok || size > r.limit-r.used {
		return false
	}
	r.used += size
	return true
}

// expansionCap is cmark-gfm's least cap on the sizes a document's lookups add up to; a longer document's cap is
// its length.
const expansionCap = 100_000

// maxLabelLength is the longest link label cmark-gfm reads.
const maxLabelLength = 1000

// cmarkReading is how GitHub's cmark-gfm 0.29.0.gfm.14, with its table extension and footnotes, reads a
// document. It holds where raw HTML and each line of an HTML block start, each code span and code block line,
// the lines where a "<" would open an HTML block, and each definition's size.
type cmarkReading struct {
	starts []int
	code   [][2]int
	blocks [][2]int
	lines  []blockLine
	refs   map[string]int
}

// blockLine is a line whose text starts at at, where a "<" would open an HTML block. interrupts is set when
// that block would interrupt a paragraph, which no block of type 7 does.
type blockLine struct {
	at         int
	interrupts bool
}

// readCmark returns how cmark-gfm reads src, a link label looked up in refs and in src's own definitions. Its
// blocks are read by blockReader, and the text of each paragraph, heading and table cell by [readInline] once
// every definition is read.
func readCmark(src []byte, refs references) cmarkReading {
	var r cmarkReading
	root := &cmarkBlock{kind: documentBlock, open: true}
	refs.size = maps.Clone(refs.size)
	p := blockReader{src: src, root: root, current: root, reading: &r, refs: refs}
	for start := 0; start < len(src); {
		end := bytes.IndexByte(src[start:], '\n')
		if end < 0 {
			end = len(src) - start
		}
		p.processLine(start, start+end)
		start += end + 1
	}
	for p.current != root {
		p.current = p.finalize(p.current)
	}
	for _, t := range p.texts {
		p.readText(t)
	}
	r.refs = p.refs.size
	slices.SortFunc(r.code, func(a, b [2]int) int { return a[0] - b[0] })
	slices.SortFunc(r.lines, func(a, b blockLine) int { return a.at - b.at })
	return r
}

type blockKind uint8

const (
	documentBlock blockKind = iota
	quoteBlock
	listBlock
	itemBlock
	footnoteBlock
	paragraphBlock
	headingBlock
	codeBlock
	htmlBlock
	thematicBlock
	tableBlock
	rowBlock
)

// cmarkBlock is one block of cmark-gfm's tree, linked to its parent, its last child and the sibling before it.
type cmarkBlock struct {
	kind               blockKind
	parent, last, prev *cmarkBlock
	open               bool

	// A list or an item: ordered, its marker, or the delimiter after an ordered marker's digits, the marker's
	// column, and the marker's width with the spaces after it.
	ordered               bool
	marker                byte
	markerOffset, padding int

	fenced                   bool
	fenceChar                byte
	fenceLength, fenceOffset int
	infoRead                 bool
	htmlType                 int
	setext                   bool
	tableVisited             bool
	columns, autocompleted   int

	content cmarkText
}

// cmarkText is the text cmark-gfm stores for a block, and the offset in src of each of its bytes.
type cmarkText struct {
	text []byte
	at   []int
}

func (t *cmarkText) add(b []byte, at int) {
	t.text = append(t.text, b...)
	for i := range b {
		t.at = append(t.at, at+i)
	}
}

func (t cmarkText) from(i int) cmarkText { return cmarkText{t.text[i:], t.at[i:]} }

// unescapePipes returns the text of t from i to j, trimmed, with the backslash before each pipe removed.
func (t cmarkText) unescapePipes(i, j int) cmarkText {
	var out cmarkText
	for k := i; k < j; k++ {
		if t.text[k] == '\\' && k+1 < j && t.text[k+1] == '|' {
			k++
		}
		out.text, out.at = append(out.text, t.text[k]), append(out.at, t.at[k])
	}
	trimmed := trimCmarkSpace(out.text)
	a := len(out.text) - len(bytes.TrimLeftFunc(out.text, isCmarkSpaceRune))
	return cmarkText{trimmed, out.at[a : a+len(trimmed)]}
}

func trimCmarkSpace(b []byte) []byte { return bytes.TrimFunc(b, isCmarkSpaceRune) }

func isCmarkSpaceRune(r rune) bool { return r == ' ' || r == '\t' || r == '\n' || r == '\r' }

// blockReader reads src's blocks line by line, as cmark-gfm's blocks.c does. offset is a byte of line and
// column its column, a tab reaching the next multiple of four.
type blockReader struct {
	src     []byte
	reading *cmarkReading
	root    *cmarkBlock
	current *cmarkBlock
	// texts holds the inline text of each paragraph, heading and table cell, read once refs holds every
	// definition.
	texts []cmarkText
	refs  references

	line                                       []byte
	lineAt                                     int
	offset, column, firstNonspace              int
	firstNonspaceColumn, indent, thematicKills int
	blank, partialTab                          bool
}

func (p *blockReader) peek(i int) byte {
	if i < len(p.line) {
		return p.line[i]
	}
	return 0
}

// processLine reads the line src[start:end], which cmark-gfm ends with a "\n".
func (p *blockReader) processLine(start, end int) {
	p.line = append(append(p.line[:0], p.src[start:end]...), '\n')
	p.lineAt = start
	p.offset, p.column, p.firstNonspace, p.firstNonspaceColumn = 0, 0, 0, 0
	p.thematicKills, p.indent, p.blank, p.partialTab = 0, 0, false, false
	last, allMatched, ok := p.checkOpenBlocks()
	if !ok {
		return
	}
	p.addText(p.openNewBlocks(last, allMatched), last)
}

func (p *blockReader) findFirstNonspace() {
	toTab := 4 - p.column%4
	if p.firstNonspace <= p.offset {
		p.firstNonspace, p.firstNonspaceColumn = p.offset, p.column
	loop:
		for {
			switch p.peek(p.firstNonspace) {
			case ' ':
				p.firstNonspace++
				p.firstNonspaceColumn++
				if toTab--; toTab == 0 {
					toTab = 4
				}
			case '\t':
				p.firstNonspace++
				p.firstNonspaceColumn += toTab
				toTab = 4
			default:
				break loop
			}
		}
	}
	p.indent = p.firstNonspaceColumn - p.column
	c := p.peek(p.firstNonspace)
	p.blank = c == '\n'
}

// advance moves offset by count bytes, or by count columns when columns is set, which can take part of a tab.
func (p *blockReader) advance(count int, columns bool) {
	for count > 0 {
		c := p.peek(p.offset)
		if c == 0 {
			return
		}
		if c != '\t' {
			p.partialTab = false
			p.offset++
			p.column++
			count--
			continue
		}
		toTab := 4 - p.column%4
		if !columns {
			p.partialTab = false
			p.column += toTab
			p.offset++
			count--
			continue
		}
		p.partialTab = toTab > count
		step := min(count, toTab)
		p.column += step
		if !p.partialTab {
			p.offset++
		}
		count -= step
	}
}

// checkOpenBlocks matches the line's start against each open block's continuation, outermost first. It
// returns the last block matched, whether every open block matched, and false when a closing fence ends the
// line.
func (p *blockReader) checkOpenBlocks() (*cmarkBlock, bool, bool) {
	container := p.root
	for container.last != nil && container.last.open {
		container = container.last
		p.findFirstNonspace()
		matched := true
		switch container.kind {
		case headingBlock, rowBlock:
			matched = false
		case tableBlock:
			matched = rowFromString(p.line[p.firstNonspace:]) != nil
		case quoteBlock:
			matched = p.indent <= 3 && p.peek(p.firstNonspace) == '>'
			if matched {
				p.advance(p.indent+1, true)
				if isSpaceOrTab(p.peek(p.offset)) {
					p.advance(1, true)
				}
			}
		case itemBlock:
			switch {
			case p.indent >= container.markerOffset+container.padding:
				p.advance(container.markerOffset+container.padding, true)
			case p.blank && container.last != nil:
				p.advance(p.firstNonspace-p.offset, false)
			default:
				matched = false
			}
		case footnoteBlock:
			switch {
			case p.indent >= 4:
				p.advance(4, true)
			default:
				matched = p.line[0] == '\n'
			}
		case codeBlock:
			var closed bool
			matched, closed = p.continueCode(container)
			if closed {
				return nil, false, false
			}
		case htmlBlock:
			matched = container.htmlType <= 5 || !p.blank
		case paragraphBlock:
			matched = !p.blank
		}
		if !matched {
			return container.parent, false, true
		}
	}
	return container, true, true
}

// continueCode matches a line inside a code block, and reports whether the line is its closing fence.
func (p *blockReader) continueCode(c *cmarkBlock) (bool, bool) {
	if !c.fenced {
		switch {
		case p.indent >= 4:
			p.advance(4, true)
			return true, false
		case p.blank:
			p.advance(p.firstNonspace-p.offset, false)
			return true, false
		}
		return false, false
	}
	if p.indent <= 3 && p.peek(p.firstNonspace) == c.fenceChar {
		if n := scanCloseFence(p.line, p.firstNonspace); n >= c.fenceLength {
			p.advance(n, false)
			p.current = p.finalize(c)
			return false, true
		}
	}
	for i := c.fenceOffset; i > 0 && isSpaceOrTab(p.peek(p.offset)); i-- {
		p.advance(1, true)
	}
	return true, false
}

// openNewBlocks opens the blocks the rest of the line starts inside container, and returns the innermost.
func (p *blockReader) openNewBlocks(container *cmarkBlock, allMatched bool) *cmarkBlock {
	maybeLazy := p.current.kind == paragraphBlock
	kind := container.kind
	for depth := 1; kind != codeBlock && kind != htmlBlock; depth++ {
		p.findFirstNonspace()
		indented, at := p.indent >= 4, p.firstNonspace
		var n int
		if !indented && p.peek(at) == '>' {
			p.advance(at+1-p.offset, false)
			if isSpaceOrTab(p.peek(p.offset)) {
				p.advance(1, true)
			}
			container = p.addChild(container, quoteBlock)
		} else if n = scanATXHeadingStart(p.line, at); !indented && n > 0 {
			p.advance(at+n-p.offset, false)
			container = p.addChild(container, headingBlock)
		} else if n = scanOpenFence(p.line, at); !indented && n > 0 {
			container = p.addChild(container, codeBlock)
			container.fenced, container.fenceChar, container.fenceLength = true, p.line[at], min(n, 255)
			container.fenceOffset = at - p.offset
			p.advance(at+n-p.offset, false)
		} else if n = htmlBlockStart(p.lineText(at), kind != paragraphBlock); !indented && n > 0 {
			container = p.addChild(container, htmlBlock)
			container.htmlType = n
		} else if !indented && kind == paragraphBlock && scanSetextLine(p.line, at) {
			if p.resolveReferences(container) {
				container.kind, container.setext = headingBlock, true
				p.advance(len(p.line)-1-p.offset, false)
			}
		} else if !indented && (kind != paragraphBlock || allMatched) && p.thematicKills <= at && p.scanThematicBreak(at) {
			container = p.addChild(container, thematicBlock)
			p.advance(len(p.line)-1-p.offset, false)
		} else if n = scanFootnoteDefinition(p.line, at); !indented && depth < maxListDepth && n > 0 {
			p.advance(at+n-p.offset, false)
			container = p.addChild(container, footnoteBlock)
		} else if n = listMarkerLength(p.line, at, kind == paragraphBlock); (!indented || kind == listBlock) && p.indent < 4 && depth < maxListDepth && n > 0 {
			container = p.openItem(container, n)
		} else if indented && !maybeLazy && !p.blank {
			p.advance(4, true)
			container = p.addChild(container, codeBlock)
		} else if next := p.openTableBlock(indented, container); next != nil {
			container = next
		} else {
			return container
		}
		switch container.kind {
		case paragraphBlock, headingBlock, codeBlock:
			return container
		}
		kind = container.kind
		maybeLazy = false
	}
	return container
}

// maxListDepth is cmark-gfm's bound on the blocks one line opens: past it, a list marker or a footnote label
// opens none.
const maxListDepth = 100

// openItem opens a list item whose marker is n bytes at firstNonspace, and its list unless container is a
// list the item continues.
func (p *blockReader) openItem(container *cmarkBlock, n int) *cmarkBlock {
	at := p.firstNonspace
	c := p.line[at+n-1]
	ordered := c == '.' || c == ')'
	p.advance(at+n-p.offset, false)
	savedTab, savedOffset, savedColumn := p.partialTab, p.offset, p.column
	for p.column-savedColumn <= 5 && isSpaceOrTab(p.peek(p.offset)) {
		p.advance(1, true)
	}
	padding := n
	if i := p.column - savedColumn; i >= 5 || i < 1 || p.peek(p.offset) == '\n' {
		padding++
		p.offset, p.column, p.partialTab = savedOffset, savedColumn, savedTab
		if i > 0 {
			p.advance(1, true)
		}
	} else {
		padding += i
	}
	if container.kind != listBlock || container.ordered != ordered || container.marker != c {
		container = p.addChild(container, listBlock)
		container.ordered, container.marker = ordered, c
	}
	item := p.addChild(container, itemBlock)
	item.markerOffset, item.padding = p.indent, padding
	return item
}

// openTableBlock opens a table or a table row as cmark-gfm's table extension does, or returns nil.
func (p *blockReader) openTableBlock(indented bool, container *cmarkBlock) *cmarkBlock {
	switch {
	case indented:
	case container.kind == paragraphBlock:
		p.openTable(container)
		return container
	case container.kind == tableBlock && !p.blank && container.autocompleted <= maxAutocompletedCells:
		row := rowFromString(p.line[p.firstNonspace:])
		if row == nil {
			return nil
		}
		block := p.addChild(container, rowBlock)
		var line cmarkText
		line.add(p.line[p.firstNonspace:], p.lineAt+p.firstNonspace)
		read := min(len(row.cells), container.columns)
		for _, c := range row.cells[:read] {
			p.texts = append(p.texts, line.unescapePipes(c[0], c[1]))
		}
		container.autocompleted += container.columns - read
		p.reading.lines = append(p.reading.lines, blockLine{at: p.lineAt + p.firstNonspace})
		p.advance(len(p.line)-1-p.offset, false)
		return block
	}
	return nil
}

const maxAutocompletedCells = 0x80000

// openTable makes para a table when the line is a delimiter row with as many cells as para's last line. The
// lines before that one stay a paragraph.
func (p *blockReader) openTable(para *cmarkBlock) {
	if para.tableVisited || scanTableStart(p.line, p.firstNonspace) == 0 {
		return
	}
	delimiter := rowFromString(p.line[p.firstNonspace:])
	if delimiter == nil {
		return
	}
	header := rowFromString(para.content.text)
	if header == nil || len(header.cells) != len(delimiter.cells) {
		para.tableVisited = true
		return
	}
	if header.paragraphOffset > 0 {
		p.texts = append(p.texts, para.content.unescapePipes(0, header.paragraphOffset))
	}
	for _, c := range header.cells {
		p.texts = append(p.texts, para.content.unescapePipes(c[0], c[1]))
	}
	para.kind, para.columns = tableBlock, len(header.cells)
	p.addChild(para, rowBlock)
	p.advance(len(p.line)-1-p.offset, false)
}

// addText adds what is left of the line to container, or to the open paragraph as a lazy line.
func (p *blockReader) addText(container, lastMatched *cmarkBlock) {
	p.findFirstNonspace()
	if p.current != lastMatched && container == lastMatched && !p.blank && p.current.kind == paragraphBlock {
		p.addLine(p.current, false)
		return
	}
	for p.current != lastMatched {
		p.current = p.finalize(p.current)
	}
	switch {
	case container.kind == codeBlock:
		p.addCodeLine(container)
	case container.kind == htmlBlock:
		p.addHTMLLine()
		if scanHTMLBlockEnd(container.htmlType, p.lineText(p.firstNonspace)) {
			container = p.finalize(container)
		}
	case p.blank:
	case container.kind == paragraphBlock || container.kind == headingBlock:
		if container.kind == headingBlock && !container.setext {
			p.chopClosingSequence()
		}
		p.advance(p.firstNonspace-p.offset, false)
		p.addLine(container, true)
	default:
		container = p.addChild(container, paragraphBlock)
		p.advance(p.firstNonspace-p.offset, false)
		p.addLine(container, false)
	}
	p.current = container
}

// addLine adds the rest of the line to a paragraph's or a heading's text. interrupts is set on a paragraph's
// line that every open block's continuation matched, after its first.
func (p *blockReader) addLine(b *cmarkBlock, interrupts bool) {
	if b.kind == paragraphBlock && p.indent < 4 {
		p.reading.lines = append(p.reading.lines, blockLine{p.lineAt + p.firstNonspace, interrupts})
	}
	from := p.offset
	if p.partialTab {
		from++
		for range 4 - p.column%4 {
			b.content.add([]byte{' '}, p.lineAt+p.offset)
		}
	}
	if from < len(p.line) {
		b.content.add(p.line[from:], p.lineAt+from)
	}
}

func (p *blockReader) addCodeLine(c *cmarkBlock) {
	if c.fenced && !c.infoRead {
		c.infoRead = true
		return
	}
	p.reading.blocks = append(p.reading.blocks, [2]int{p.lineAt + p.offset, p.lineAt + len(p.line) - 1})
}

// addHTMLLine records the "<" that starts an HTML block's line, save an autolink's.
func (p *blockReader) addHTMLLine() {
	at := p.offset
	for isSpaceOrTab(p.peek(at)) {
		at++
	}
	if p.peek(at) == '<' && autolinkLength(p.lineText(at+1)) == 0 {
		p.reading.starts = append(p.reading.starts, p.lineAt+at)
	}
}

// chopClosingSequence drops an ATX heading's closing run of "#" from the line, as cmark-gfm does.
func (p *blockReader) chopClosingSequence() {
	n := len(p.line)
	for n > 0 && isCmarkSpace(p.line[n-1]) {
		n--
	}
	end := n
	for n > 0 && p.line[n-1] == '#' {
		n--
	}
	if n != end && n > 0 && isSpaceOrTab(p.line[n-1]) {
		end = n - 1
		for end > 0 && isCmarkSpace(p.line[end-1]) {
			end--
		}
	}
	p.line = p.line[:max(end, p.offset)]
}

func (p *blockReader) addChild(parent *cmarkBlock, kind blockKind) *cmarkBlock {
	for !canContain(parent.kind, kind) {
		parent = p.finalize(parent)
	}
	child := &cmarkBlock{kind: kind, parent: parent, prev: parent.last, open: true}
	parent.last = child
	return child
}

func (b *cmarkBlock) unlink() {
	if b.parent.last == b {
		b.parent.last = b.prev
		return
	}
	for c := b.parent.last; c != nil; c = c.prev {
		if c.prev == b {
			c.prev = b.prev
			return
		}
	}
}

func canContain(parent, child blockKind) bool {
	switch parent {
	case documentBlock, quoteBlock, footnoteBlock, itemBlock:
		return child != itemBlock && child != rowBlock
	case listBlock:
		return child == itemBlock
	case tableBlock:
		return child == rowBlock
	}
	return false
}

// finalize closes b, reads a paragraph's or a heading's text, and returns b's parent. A paragraph that held only
// link reference definitions leaves the tree.
func (p *blockReader) finalize(b *cmarkBlock) *cmarkBlock {
	b.open = false
	switch b.kind {
	case paragraphBlock:
		if !p.resolveReferences(b) {
			b.unlink()
			break
		}
		p.texts = append(p.texts, b.content)
	case headingBlock:
		p.texts = append(p.texts, b.content)
	}
	return b.parent
}

// resolveReferences drops the link reference definitions that start para's text, and reports whether text is
// left.
func (p *blockReader) resolveReferences(para *cmarkBlock) bool {
	t, at := para.content.text, 0
	for at < len(t) && t[at] == '[' {
		n, label, size := referenceLength(t[at:])
		if n == 0 {
			break
		}
		if _, ok := p.refs.size[label]; !ok && label != "" {
			if p.refs.size == nil {
				p.refs.size = map[string]int{}
			}
			p.refs.size[label] = size
		}
		at += n
	}
	para.content = para.content.from(at)
	rest := bytes.TrimLeft(para.content.text, " \t")
	return len(rest) > 0 && !isLineEnd(rest[0])
}

// readText reads t as inline Markdown, trailing white space dropped, and records its raw HTML and code spans at
// their offsets in src.
func (p *blockReader) readText(t cmarkText) {
	n := len(t.text)
	for n > 0 && isCmarkSpace(t.text[n-1]) {
		n--
	}
	read := readInline(string(t.text[:n]), &p.refs)
	for _, h := range read.html {
		p.reading.starts = append(p.reading.starts, t.at[h])
	}
	for _, c := range read.code {
		p.reading.code = append(p.reading.code, [2]int{t.at[c[0]], t.at[c[1]-1] + 1})
	}
}

// lineText returns the line from at, without its "\n".
func (p *blockReader) lineText(at int) string {
	return string(p.line[min(at, len(p.line)-1) : len(p.line)-1])
}

func (p *blockReader) scanThematicBreak(at int) bool {
	c := p.peek(at)
	if c != '*' && c != '_' && c != '-' {
		p.thematicKills = at
		return false
	}
	count, i := 1, at+1
	for ; ; i++ {
		next := p.peek(i)
		if next == c {
			count++
		} else if next != ' ' && next != '\t' {
			break
		}
	}
	if count >= 3 && isLineEnd(p.peek(i)) {
		return true
	}
	p.thematicKills = i
	return false
}

func isSpaceOrTab(c byte) bool { return c == ' ' || c == '\t' }

func isLineEnd(c byte) bool { return c == '\n' }

// isTableSpace is the spacechar of cmark-gfm's table scanners.
func isTableSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\v' || c == '\f' }

// isScannerSpace is the spacechar of cmark-gfm's scanners.
func isScannerSpace(c byte) bool { return isCmarkSpace(c) || c == '\v' || c == '\f' }

func runAt(line []byte, at int, c byte) int {
	n := 0
	for at+n < len(line) && line[at+n] == c {
		n++
	}
	return n
}

func scanATXHeadingStart(line []byte, at int) int {
	n := runAt(line, at, '#')
	if n == 0 || n > 6 || at+n >= len(line) {
		return 0
	}
	if isLineEnd(line[at+n]) {
		return n + 1
	}
	spaces := 0
	for at+n+spaces < len(line) && isSpaceOrTab(line[at+n+spaces]) {
		spaces++
	}
	if spaces == 0 {
		return 0
	}
	return n + spaces
}

// scanOpenFence returns the length of the fence that opens at line[at], or 0.
func scanOpenFence(line []byte, at int) int {
	if at >= len(line) {
		return 0
	}
	c := line[at]
	n := runAt(line, at, c)
	if (c != '`' && c != '~') || n < 3 {
		return 0
	}
	if c == '`' && bytes.IndexByte(line[at+n:], '`') >= 0 {
		return 0
	}
	return n
}

func scanCloseFence(line []byte, at int) int {
	if at >= len(line) {
		return 0
	}
	c := line[at]
	n := runAt(line, at, c)
	if (c != '`' && c != '~') || n < 3 || len(bytes.Trim(line[at+n:], " \t\n")) > 0 {
		return 0
	}
	return n
}

func scanSetextLine(line []byte, at int) bool {
	if at >= len(line) {
		return false
	}
	c := line[at]
	n := runAt(line, at, c)
	return (c == '=' || c == '-') && n > 0 && len(bytes.Trim(line[at+n:], " \t\n")) == 0 &&
		isLineEnd(bytes.TrimLeft(line[at+n:], " \t")[0])
}

// scanFootnoteDefinition returns the length of a footnote definition's label, its colon and the blanks after
// it, at line[at], or 0.
func scanFootnoteDefinition(line []byte, at int) int {
	if at >= len(line) || !bytes.HasPrefix(line[at:], []byte("[^")) {
		return 0
	}
	i := at + 2
	for i < len(line) && !strings.ContainsRune("] \r\n\x00\t", rune(line[i])) {
		i++
	}
	if i == at+2 || !bytes.HasPrefix(line[i:], []byte("]:")) {
		return 0
	}
	i += 2
	for i < len(line) && isSpaceOrTab(line[i]) {
		i++
	}
	return i - at
}

// listMarkerLength returns the length of the list marker at line[at], or 0. A marker that interrupts a
// paragraph must have text after it, and an ordered one must be 1.
func listMarkerLength(line []byte, at int, interrupts bool) int {
	if at >= len(line) {
		return 0
	}
	i := at
	switch c := line[i]; {
	case c == '*' || c == '-' || c == '+':
		i++
	case '0' <= c && c <= '9':
		start := 0
		for digits := 0; digits < 9 && i < len(line) && '0' <= line[i] && line[i] <= '9'; digits++ {
			start = 10*start + int(line[i]-'0')
			i++
		}
		if interrupts && start != 1 || i == len(line) || line[i] != '.' && line[i] != ')' {
			return 0
		}
		i++
	default:
		return 0
	}
	if i == len(line) || !isCmarkSpace(line[i]) {
		return 0
	}
	if interrupts && len(bytes.TrimLeft(line[i:], " \t")) > 0 && isLineEnd(bytes.TrimLeft(line[i:], " \t")[0]) {
		return 0
	}
	return i - at
}

// scanHTMLBlockEnd reports whether line holds the end of an HTML block of type t.
func scanHTMLBlockEnd(t int, line string) bool {
	switch t {
	case 1:
		lower := strings.ToLower(line)
		return strings.Contains(lower, "</script>") || strings.Contains(lower, "</pre>") ||
			strings.Contains(lower, "</textarea>") || strings.Contains(lower, "</style>")
	case 2:
		return strings.Contains(line, "-->")
	case 3:
		return strings.Contains(line, "?>")
	case 4:
		return strings.Contains(line, ">")
	case 5:
		return strings.Contains(line, "]]>")
	}
	return false
}

// tableRow is a table row's cells, each the bytes from and to of a cell's text, and where the row starts when
// lines before it are not a row's.
type tableRow struct {
	cells           [][2]int
	paragraphOffset int
}

// rowFromString reads s as a table row ending in a line break, or returns nil.
func rowFromString(s []byte) *tableRow {
	row := &tableRow{}
	offset := scanCellEnd(s, 0)
	for more := true; offset < len(s) && more; {
		cell := scanCell(s, offset)
		pipe := scanCellEnd(s, offset+cell)
		if cell > 0 || pipe > 0 {
			if len(row.cells) == math.MaxUint16 {
				return nil
			}
			row.cells = append(row.cells, [2]int{offset, offset + cell})
		}
		offset += cell + pipe
		if pipe > 0 {
			continue
		}
		end := scanRowEnd(s, offset)
		offset += end
		more = end > 0 && offset != len(s)
		if more {
			row.paragraphOffset = offset
			row.cells = row.cells[:0]
			offset += scanCellEnd(s, offset)
		}
	}
	if offset != len(s) || len(row.cells) == 0 {
		return nil
	}
	return row
}

// scanCell returns the length of the cell text at s[at]: up to a line break or a pipe no backslash precedes.
func scanCell(s []byte, at int) int {
	i := at
	for i < len(s) && !isLineEnd(s[i]) && (s[i] != '|' || i > at && s[i-1] == '\\') {
		i++
	}
	return i - at
}

func scanCellEnd(s []byte, at int) int {
	if at >= len(s) || s[at] != '|' {
		return 0
	}
	n := 1
	for at+n < len(s) && isTableSpace(s[at+n]) {
		n++
	}
	return n
}

func scanRowEnd(s []byte, at int) int {
	i := at
	for i < len(s) && isTableSpace(s[i]) {
		i++
	}
	if at >= len(s) || i >= len(s) || s[i] != '\n' {
		return 0
	}
	return i + 1 - at
}

// scanTableStart returns the length of the delimiter row at line[at], or 0.
func scanTableStart(line []byte, at int) int {
	i := at
	if i < len(line) && line[i] == '|' {
		i++
	}
	i = scanTableMarker(line, i)
	if i < 0 {
		return 0
	}
	for i < len(line) && line[i] == '|' {
		next := scanTableMarker(line, i+1)
		if next < 0 {
			i++
			break
		}
		i = next
	}
	for i < len(line) && isTableSpace(line[i]) {
		i++
	}
	if i >= len(line) || line[i] != '\n' {
		return 0
	}
	return i + 1 - at
}

// scanTableMarker returns where the delimiter cell at line[at] ends, or -1.
func scanTableMarker(line []byte, at int) int {
	i := at
	for i < len(line) && isTableSpace(line[i]) {
		i++
	}
	if i < len(line) && line[i] == ':' {
		i++
	}
	n := runAt(line, i, '-')
	if n == 0 {
		return -1
	}
	i += n
	if i < len(line) && line[i] == ':' {
		i++
	}
	for i < len(line) && isTableSpace(line[i]) {
		i++
	}
	return i
}

// referenceLength returns the length of the link reference definition s starts with, or 0, as
// cmark_parse_reference_inline reads it, its normalized label, and the size cmark-gfm counts for it.
func referenceLength(s []byte) (int, string, int) {
	i := linkLabelEnd(s, 0)
	if i < 0 || i >= len(s) || s[i] != ':' || len(trimCmarkSpace(s[1:i-1])) == 0 {
		return 0, "", 0
	}
	label := normalizeLabel(string(s[1 : i-1]))
	i = skipSpacesAndLineEnd(s, i+1)
	url := linkURLLength(s, i)
	if url < 0 {
		return 0, "", 0
	}
	size := len(cleanURL(s[i : i+url]))
	i += url
	beforeTitle := i
	i = skipSpacesAndLineEnd(s, i)
	title := 0
	if i != beforeTitle {
		title = linkTitleLength(s, i)
	}
	if title > 0 {
		// A definition that ends before the title still keeps it, as cmark-gfm's does.
		size += len(cleanTitle(s[i : i+title]))
		i += title
	} else {
		i = beforeTitle
	}
	if end, ok := lineEndAfterSpaces(s, i); ok {
		return end, label, size
	}
	if title > 0 {
		if end, ok := lineEndAfterSpaces(s, beforeTitle); ok {
			return end, label, size
		}
	}
	return 0, "", 0
}

// linkLabelEnd returns where the link label at s[at] ends, after its "]", or -1, as cmark-gfm's link_label reads
// it: no unescaped bracket inside, and at most 1,000 bytes.
func linkLabelEnd[S ~string | ~[]byte](s S, at int) int {
	n := 0
	for i := at + 1; i < len(s); i++ {
		switch c := s[i]; {
		case c == ']':
			return i + 1
		case c == '[':
			return -1
		case c == '\\' && i+1 < len(s) && isASCIIPunct(s[i+1]):
			i++
			n++
		}
		if n++; n > maxLabelLength {
			return -1
		}
	}
	return -1
}

// normalizeLabel folds a label's case and its runs of white space as cmark-gfm does: by Unicode's full case
// folding, save the runes cmark-gfm's older table does not fold.
func normalizeLabel(label string) string {
	var b strings.Builder
	var fold *cases.Caser
	for i, r := range label {
		switch {
		case r < utf8.RuneSelf:
			c := label[i]
			if 'A' <= c && c <= 'Z' {
				c += 'a' - 'A'
			}
			b.WriteByte(c)
		case unicode.Is(cmarkUnfolded, r):
			b.WriteRune(r)
		default:
			if fold == nil {
				c := cases.Fold()
				fold = &c
			}
			b.WriteString(fold.String(string(r)))
		}
	}
	return strings.Join(strings.FieldsFunc(b.String(), isCmarkSpaceRune), " ")
}

// cmarkUnfolded holds the runes Unicode folds and cmark-gfm 0.29.0.gfm.14's case_fold_switch.inc does not.
var cmarkUnfolded = &unicode.RangeTable{
	R16: []unicode.Range16{
		{0x13a0, 0x13f5, 1},
		{0x1c89, 0x1c89, 1},
		{0x1c90, 0x1cba, 1},
		{0x1cbd, 0x1cbf, 1},
		{0x2c2f, 0x2c2f, 1},
		{0xa7b8, 0xa7c2, 2},
		{0xa7c4, 0xa7c7, 1},
		{0xa7c9, 0xa7c9, 1},
		{0xa7cb, 0xa7cc, 1},
		{0xa7ce, 0xa7dc, 2},
		{0xa7f5, 0xa7f5, 1},
	},
	R32: []unicode.Range32{
		{0x10570, 0x1057a, 1},
		{0x1057c, 0x1058a, 1},
		{0x1058c, 0x10592, 1},
		{0x10594, 0x10595, 1},
		{0x10d50, 0x10d65, 1},
		{0x16e40, 0x16e5f, 1},
		{0x16ea0, 0x16eb8, 1},
	},
}

// cleanURL returns a destination as cmark-gfm stores it: without its angle brackets, trimmed, its entities
// decoded and then its backslash escapes.
func cleanURL(url []byte) []byte {
	if len(url) > 0 && url[0] == '<' {
		url = url[1 : len(url)-1]
	}
	url = trimCmarkSpace(url)
	if len(url) == 0 {
		return nil
	}
	return unescapeBackslashes(decodeEntities(url))
}

// cleanTitle returns a title as cmark-gfm stores it: without its quotes or parentheses, its entities decoded and
// then its backslash escapes.
func cleanTitle(title []byte) []byte {
	if first, last := title[0], title[len(title)-1]; len(title) >= 2 && (first == '"' && last == '"' || first == '\'' && last == '\'' || first == '(' && last == ')') {
		title = title[1 : len(title)-1]
	}
	return unescapeBackslashes(decodeEntities(title))
}

// decodeEntities decodes s's entity and numeric character references as cmark-gfm's houdini does.
func decodeEntities(s []byte) []byte {
	var out []byte
	for i := 0; i < len(s); {
		j := bytes.IndexByte(s[i:], '&')
		if j < 0 {
			return append(out, s[i:]...)
		}
		out = append(out, s[i:i+j]...)
		i += j + 1
		text, n := decodeEntity(s[i:])
		if n == 0 {
			text = "&"
		}
		out = append(out, text...)
		i += n
	}
	return out
}

// decodeEntity returns the text of the reference s starts with, after its "&", and its length, or 0, as
// houdini_unescape_ent reads it.
func decodeEntity(s []byte) (string, int) {
	if len(s) >= 3 && s[0] == '#' {
		code, from := rune(0), 1
		base := rune(10)
		if s[1] == 'x' || s[1] == 'X' {
			base, from = 16, 2
		}
		i := from
		for ; i < len(s); i++ {
			d := digitValue(s[i], base)
			if d < 0 {
				break
			}
			code = min(code*base+d, utf8.MaxRune+1)
		}
		if digits := i - from; digits < 1 || digits > 8 || i >= len(s) || s[i] != ';' {
			return "", 0
		}
		return encodeCodePoint(code), i + 1
	}
	for i := 2; i < min(len(s), maxEntityLength); i++ {
		switch s[i] {
		case ' ':
			return "", 0
		case ';':
			text, ok := namedEntity(string(s[:i]))
			if !ok {
				return "", 0
			}
			return text, i + 1
		}
	}
	return "", 0
}

// maxEntityLength bounds how far houdini looks for the ";" that ends an entity's name.
const maxEntityLength = 32

func digitValue(c byte, base rune) rune {
	switch {
	case '0' <= c && c <= '9':
		return rune(c - '0')
	case base == 16 && 'a' <= c|0x20 && c|0x20 <= 'f':
		return rune(c|0x20-'a') + 10
	}
	return -1
}

// encodeCodePoint writes a code point as cmark-gfm does: U+FFFD for zero, a surrogate or one past U+10FFFF, and
// U+FFFE and U+FFFF as the one byte of their low eight bits.
func encodeCodePoint(code rune) string {
	switch {
	case code == 0 || code >= 0xd800 && code < 0xe000 || code > utf8.MaxRune:
		return "\uFFFD"
	case code == 0xfffe:
		return "\xfe"
	case code == 0xffff:
		return "\xff"
	}
	return string(code)
}

// namedEntity returns the text of the HTML5 entity name, as cmark-gfm's entity table gives it. The html
// package's table equals cmark-gfm's save nGt and nLt; a name it does not hold whole decodes as a shorter one
// with the rest of the name, and its ";", after it.
func namedEntity(name string) (string, bool) {
	switch name {
	case "nGt":
		return "\u226b\u20d2", true
	case "nLt":
		return "\u226a\u20d2", true
	}
	for i := range len(name) {
		if c := name[i]; (c < '0' || c > '9') && (c|0x20 < 'a' || c|0x20 > 'z') {
			return "", false
		}
	}
	ref := "&" + name + ";"
	text := html.UnescapeString(ref)
	if text == ref || strings.HasSuffix(text, ";") && name != "semi" {
		return "", false
	}
	return text, true
}

// unescapeBackslashes drops each backslash before an ASCII punctuation character, as cmark_strbuf_unescape does.
func unescapeBackslashes(s []byte) []byte {
	out := s[:0:0]
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) && isASCIIPunct(s[i+1]) {
			i++
		}
		out = append(out, s[i])
	}
	return out
}

// skipSpacesAndLineEnd skips spaces and tabs, at most one line break, and the spaces and tabs after it.
func skipSpacesAndLineEnd(s []byte, i int) int {
	for i < len(s) && isSpaceOrTab(s[i]) {
		i++
	}
	if j := lineEndLength(s, i); j > 0 {
		i += j
		for i < len(s) && isSpaceOrTab(s[i]) {
			i++
		}
	}
	return i
}

func lineEndLength(s []byte, i int) int {
	if i < len(s) && s[i] == '\n' {
		return 1
	}
	return 0
}

// lineEndAfterSpaces returns where the line break after s[i]'s spaces and tabs ends, and whether one, or the
// end of s, follows them.
func lineEndAfterSpaces(s []byte, i int) (int, bool) {
	for i < len(s) && isSpaceOrTab(s[i]) {
		i++
	}
	n := lineEndLength(s, i)
	return i + n, n > 0 || i == len(s)
}

// linkURLLength returns the length of the link destination at s[i], or -1.
func linkURLLength(s []byte, i int) int {
	at := i
	if i < len(s) && s[i] == '<' {
		for i++; i < len(s); i++ {
			switch s[i] {
			case '>':
				if i+1 >= len(s) {
					return -1
				}
				return i + 1 - at
			case '\\':
				i++
			case '\n', '<':
				return -1
			}
		}
		return -1
	}
	parens := 0
loop:
	for i < len(s) {
		switch c := s[i]; {
		case c == '\\' && i+1 < len(s) && isASCIIPunct(s[i+1]):
			i += 2
		case c == '(':
			if parens++; parens > 32 {
				return -1
			}
			i++
		case c == ')':
			if parens == 0 {
				break loop
			}
			parens--
			i++
		case isCmarkSpace(c):
			if i == at {
				return -1
			}
			break loop
		default:
			i++
		}
	}
	if i >= len(s) {
		return -1
	}
	return i - at
}

// linkTitleLength returns the length of the longest link title at s[i], or 0.
func linkTitleLength(s []byte, i int) int {
	if i >= len(s) {
		return 0
	}
	closer, forbidden := s[i], byte(0)
	switch closer {
	case '"', '\'':
	case '(':
		closer, forbidden = ')', '('
	default:
		return 0
	}
	longest := 0
	for j := i + 1; j < len(s); j++ {
		escaped := j-1 > i && s[j-1] == '\\'
		if s[j] == closer {
			longest = j + 1 - i
			if !escaped {
				break
			}
		} else if s[j] == forbidden && !escaped {
			break
		}
	}
	return longest
}

// inCode reports whether cmark-gfm reads the byte at at in a code span or a code block.
func (r *cmarkReading) inCode(at int) bool {
	return inSpans(r.code, at) || inSpans(r.blocks, at)
}

// inSpans reports whether at stands in one of spans, which are ascending and do not overlap.
func inSpans(spans [][2]int, at int) bool {
	i, _ := slices.BinarySearchFunc(spans, at, func(c [2]int, at int) int { return c[0] - at })
	if i < len(spans) && spans[i][0] == at {
		return true
	}
	return i > 0 && at < spans[i-1][1]
}

// line returns the line whose text starts at at.
func (r *cmarkReading) line(at int) (blockLine, bool) {
	i, found := slices.BinarySearchFunc(r.lines, at, func(l blockLine, at int) int { return l.at - at })
	if !found {
		return blockLine{}, false
	}
	return r.lines[i], true
}

func lineFrom(src []byte, at int) string {
	end := bytes.IndexByte(src[at:], '\n')
	if end < 0 {
		return string(src[at:])
	}
	return string(src[at : at+end])
}

// htmlBlockStart returns the CommonMark type, 1 to 7, of the HTML block line opens in cmark-gfm, or 0. A
// block of type 7 opens only when type7 is set.
func htmlBlockStart(line string, type7 bool) int {
	if len(line) < 2 || line[0] != '<' {
		return 0
	}
	rest := line[1:]
	switch {
	case strings.HasPrefix(rest, "!--"):
		return 2
	case rest[0] == '?':
		return 3
	case len(rest) >= 8 && strings.EqualFold(rest[:8], "![CDATA["):
		return 5
	case rest[0] == '!':
		if len(rest) > 1 && 'A' <= rest[1] && rest[1] <= 'Z' {
			return 4
		}
		return 0
	}
	closing := rest[0] == '/'
	if closing {
		rest = rest[1:]
	}
	n := 0
	for n < len(rest) && (isASCIILetter(rest[n]) || '0' <= rest[n] && rest[n] <= '9') {
		n++
	}
	name, after := strings.ToLower(rest[:n]), rest[n:]
	ends := after == "" || isScannerSpace(after[0]) || after[0] == '>'
	switch {
	case n == 0:
		return 0
	case !closing && ends && (name == "script" || name == "pre" || name == "textarea" || name == "style"):
		return 1
	case cmarkBlockTags[name] && (ends || strings.HasPrefix(after, "/>")):
		return 6
	case !type7:
		return 0
	}
	sc := inlineScanner{src: line}
	if end, autolink := sc.htmlEnd(0); end > 0 && !autolink && strings.Trim(line[end:], " \t\f") == "" {
		return 7
	}
	return 0
}

// cmarkBlockTags holds the tag names of type 6 in cmark-gfm 0.29.0.gfm.14.
var cmarkBlockTags = map[string]bool{
	"address": true, "article": true, "aside": true, "base": true, "basefont": true, "blockquote": true,
	"body": true, "caption": true, "center": true, "col": true, "colgroup": true, "dd": true, "details": true,
	"dialog": true, "dir": true, "div": true, "dl": true, "dt": true, "fieldset": true, "figcaption": true,
	"figure": true, "footer": true, "form": true, "frame": true, "frameset": true, "h1": true, "h2": true,
	"h3": true, "h4": true, "h5": true, "h6": true, "head": true, "header": true, "hr": true, "html": true,
	"iframe": true, "legend": true, "li": true, "link": true, "main": true, "menu": true, "menuitem": true,
	"nav": true, "noframes": true, "ol": true, "optgroup": true, "option": true, "p": true, "param": true,
	"section": true, "source": true, "title": true, "summary": true, "table": true, "tbody": true, "td": true,
	"tfoot": true, "th": true, "thead": true, "tr": true, "track": true, "ul": true,
}
