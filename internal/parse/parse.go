package parse

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/alecthomas/participle/v2"
	"github.com/alecthomas/participle/v2/lexer"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/location"
)

// Parse reads one schema source and returns its node tree together with every diagnostic found, ordered by
// position. The tree is never nil: a source that fails outright yields an empty file node. sourceID names the
// source that spans belong to, and the zero SourceID is supported. A source can start with one UTF-8 byte
// order mark: it is skipped, and every span still counts it, as three bytes and one column of line 1.
func Parse(src []byte, sourceID location.SourceID) (*File, []diag.Issue) {
	file, _, issues := parseSource(string(src), sourceID, false)
	return file, issues
}

// LexAndParse is [Parse] plus the tokens [Lex] returns, from a single lex.
func LexAndParse(src string, sourceID location.SourceID) (*File, []Token, []diag.Issue) {
	return parseSource(src, sourceID, true)
}

func parseSource(text string, sourceID location.SourceID, withTokens bool) (*File, []Token, []diag.Issue) {
	b := parsed(text, sourceID)

	var stream []Token
	if withTokens {
		stream = make([]Token, 0, len(b.toks))
		for _, t := range b.toks {
			if t.EOF() {
				break
			}
			stream = append(stream, Token{
				Kind:  b.ps.names[t.Type],
				Value: t.Value,
				Start: t.Pos.Offset,
				End:   t.Pos.Offset + len(t.Value),
			})
		}
	}
	return b.file, stream, b.issues
}

func parsed(text string, sourceID location.SourceID) *builder {
	ps := mustParsers()

	base := lexStart(text)
	lx, err := ps.def.LexString("", text[base:])
	if err != nil {
		panic("parse: " + err.Error())
	}
	counted := &countingLexer{inner: lx, base: base}
	plex, err := lexer.Upgrade(counted, ps.elide...)
	if err != nil {
		panic("parse: " + err.Error())
	}

	b := &builder{
		ps: ps, src: text, sourceID: sourceID,
		// Range aliases the PeekingLexer's own storage rather than copying it.
		toks:       plex.Range(0, lexer.RawCursor(counted.n)),
		lineStarts: lineStarts(text), file: &File{},
	}
	b.parseFile(plex)
	b.reportStrayDocs()
	b.checkSourceText()
	slices.SortStableFunc(b.issues, compareIssues)
	slices.SortStableFunc(b.unparsed, compareIssues)
	b.file.Unparsed = b.unparsed
	return b
}

// checkSourceText reports every run of text the source rules refuse inside a comment or a string or regex
// literal. Anywhere else such a character lexes as ANY_OTHER, and the parser reports it.
func (b *builder) checkSourceText() {
	tok := b.ps.tok
	for i := range b.toks {
		t := &b.toks[i]
		switch t.Type {
		case tok.docComment, tok.slComment, tok.str, tok.regexp:
		default:
			continue
		}
		for f, ok := nextTextFault(t.Value, 0); ok; f, ok = nextTextFault(t.Value, f.end) {
			b.report(diag.Error, diag.E_SYNTAX,
				b.spanFromOffsets(t.Pos.Offset+f.start, t.Pos.Offset+f.end), f.why)
		}
	}
}

// countingLexer counts the tokens that pass through, since the PeekingLexer does not name the end of its raw
// token range, and shifts each token's offset by base, the bytes the lexer was not shown.
type countingLexer struct {
	inner lexer.Lexer
	base  int
	n     int
}

func (c *countingLexer) Next() (lexer.Token, error) {
	t, err := c.inner.Next()
	if err != nil {
		return t, err //nolint:wrapcheck // the caller panics on any lexer failure
	}
	t.Pos.Offset += c.base
	c.n++
	return t, nil
}

// bytesPerToken is the measured mean over the repo's fixtures, and sizes lexAll's slice.
const bytesPerToken = 3

// lexAll drains the lexer into a slice, EOF token included, with every offset indexing src.
func lexAll(ps *parsers, src string) ([]lexer.Token, error) {
	base := lexStart(src)
	lx, err := ps.def.LexString("", src[base:])
	if err != nil {
		return nil, fmt.Errorf("lex source: %w", err)
	}
	toks := make([]lexer.Token, 0, len(src)/bytesPerToken+8)
	for {
		t, err := lx.Next()
		if err != nil {
			return nil, fmt.Errorf("lex source: %w", err)
		}
		t.Pos.Offset += base
		toks = append(toks, t)
		if t.EOF() {
			return toks, nil
		}
	}
}

type builder struct {
	ps       *parsers
	src      string
	sourceID location.SourceID
	toks     []lexer.Token

	// lineStarts lets positionAt search for a line, since counting newlines from zero on every call makes a
	// parse quadratic in file size.
	lineStarts []int

	// runeMarks[i] is the number of runes before [builder.runeMark] i, built on first use, since counting
	// each column from the line's start makes a parse quadratic in a line's length. counted is the bytes read
	// to place positions, which tests bound.
	runeMarks []int
	counted   int

	file   *File
	issues []diag.Issue

	unparsed []diag.Issue

	// docUsed holds the index in toks of each block comment a declaration attached or recovery skipped; every
	// other one is reported.
	docUsed map[int]bool

	// closers maps the index of each "(" and "[" that closes to the index of its closer, built on first use.
	closers map[int]int
	// runEnds maps the index of each "abstract" and "part" to [builder.afterRun]'s answer for it, built on
	// first use.
	runEnds map[int]int
}

// lineStarts returns the byte offset of each line's first byte. It breaks on "\n", "\r\n" and a bare "\r",
// which is internal/source's rule.
func lineStarts(src string) []int {
	starts := []int{0}
	for i := 0; i < len(src); i++ {
		switch src[i] {
		case '\n':
			starts = append(starts, i+1)
		case '\r':
			if i+1 < len(src) && src[i+1] == '\n' {
				starts = append(starts, i+2)
				i++
				continue
			}
			starts = append(starts, i+1)
		}
	}
	return starts
}

func (b *builder) parseFile(plex *lexer.PeekingLexer) {
	b.parseHeader(plex)
	b.parseImports(plex)
	b.parseDecls(plex)
}

func (b *builder) parseHeader(plex *lexer.PeekingLexer) {
	head, err := tryParse(b.ps.schemaHead, plex)
	if err != nil {
		// The loader stops on a schema with no name, so this failure is fatal where other syntax errors are
		// not.
		b.file.SchemaNameFailed = true
		// Reported before re-syncing: the header's recovery runs to the first declaration, and a malformed
		// literal in anything it skips would take over this diagnostic.
		from := plex.Peek().Pos.Offset
		past, _ := resumeFloor(err, from)
		b.docBefore(from)
		b.syntaxErr(diag.Fatal, err, "in the schema header", from, past)
		r := b.fileResume(true)
		r.atLeastOne = false
		b.skip(plex, past, r)
		b.claimDocs(from, plex.Peek().Pos.Offset)
		return
	}
	b.file.NameRaw = head.Name.Raw
	b.file.NameSpan = b.spanOf(head.Name.Pos, head.Name.EndPos)
	b.file.Doc = b.docBefore(head.Pos.Offset)
	b.file.Span = b.spanOf(head.Pos, head.EndPos)

	name, err := b.unquoteAt(&head.Name, "invalid schema name")
	if err != nil {
		b.file.SchemaNameFailed = true
		return
	}
	if !IsIdentifier(name) {
		b.reportf(diag.E_INVALID_NAME, b.file.NameSpan,
			"schema name %s is not an identifier: it must begin with an ASCII letter and hold only ASCII letters, digits and underscores",
			diag.QuoteValue(name))
		b.file.SchemaNameFailed = true
		return
	}
	b.file.Name = name
}

func (b *builder) parseImports(plex *lexer.PeekingLexer) {
	for {
		t := plex.Peek()
		if t.EOF() || t.Value != "import" {
			return
		}
		imp, err := tryWhole(b.ps.imp, plex,
			func() bool {
				i := b.tokenAt(plex.Peek().Pos.Offset)
				t := &b.toks[i]
				return t.EOF() || t.Value == "import" || b.declarationAt(i, false)
			},
			func(_ *importNode, strict error, next int) bool { return !refusedBeyond(strict, next) })
		if err != nil {
			b.failed(plex, err, diag.Error, "in an import declaration", func(past int, _ bool) bool {
				return b.skip(plex, past, b.fileResume(true))
			})
			if imp != nil {
				b.addImport(imp, true)
			}
			continue
		}
		b.addImport(imp, false)
	}
}

// addImport adds imp. aliasRefused reports that its "as" clause did not parse, which leaves imp with no
// alias.
func (b *builder) addImport(imp *importNode, aliasRefused bool) {
	path, err := b.unquoteAt(&imp.Path, "invalid import path")
	n := &Import{
		Path:         path,
		PathRefused:  err != nil,
		PathRaw:      imp.Path.Raw,
		PathSpan:     b.spanOf(imp.Path.Pos, imp.Path.EndPos),
		Span:         b.spanOf(imp.Pos, imp.EndPos),
		AliasRefused: aliasRefused,
	}
	if imp.Alias != nil {
		n.HasAlias = true
		n.Alias = imp.Alias.value()
		n.AliasSpan = b.spanOf(imp.Alias.Pos, imp.Alias.EndPos)
	}
	b.file.Imports = append(b.file.Imports, n)
}

// parseDecls tries each declaration shape in turn, and when both fail reports whichever attempt reached
// further. Until a declaration begins, a failure also resumes at "import", and the imports there are read.
func (b *builder) parseDecls(plex *lexer.PeekingLexer) {
	ends := func() bool {
		i := b.tokenAt(plex.Peek().Pos.Offset)
		t := &b.toks[i]
		return t.EOF() || t.Type == b.ps.tok.rbrace || t.Value == "import" || b.declarationAt(i, false)
	}
	never := func(*dtDeclNode, error, int) bool { return false }
	begun := false
	for {
		if plex.Peek().EOF() {
			return
		}
		if !begun && plex.Peek().Value == "import" {
			b.parseImports(plex)
			continue
		}
		dt, dtErr := tryWhole(b.ps.dtDecl, plex, ends, never)
		if dtErr == nil {
			begun = true
			b.addDataType(dt)
			continue
		}
		head, headErr := tryParse(b.ps.typeHead, plex)
		if headErr != nil {
			first := b.tokenAt(plex.Peek().Pos.Offset)
			begun = begun || b.beginsDeclaration(first)
			b.recordLost(first)
			b.failed(plex, deeperErr(dtErr, headErr), diag.Error, "in a declaration", func(past int, _ bool) bool {
				return b.skip(plex, past, b.fileResume(!begun))
			})
			continue
		}
		begun = true
		b.parseTypeBody(plex, head)
	}
}

// beginsDeclaration reports whether b.toks[i] is "type" or a modifier, the first word only a declaration
// writes.
func (b *builder) beginsDeclaration(i int) bool {
	t := &b.toks[i]
	return t.Type == b.ps.tok.lcWord && (t.Value == "type" || isModifier(t.Value))
}

// recordLost records the declaration that begins at b.toks[first] and did not parse, when its words reach the
// name it declares.
func (b *builder) recordLost(first int) {
	name, ok := b.declarationHead(first)
	if !ok {
		return
	}
	n := &b.toks[name]
	b.file.Lost = append(b.file.Lost, LostDecl{
		Name:     n.Value,
		DataType: b.toks[b.code(name+1)].Value == "=",
		Span:     b.spanFromOffsets(b.toks[first].Pos.Offset, n.Pos.Offset+len(n.Value)),
	})
}

func (b *builder) addDataType(dt *dtDeclNode) {
	b.file.DataTypes = append(b.file.DataTypes, &DataTypeDecl{
		Name:       dt.Name.Value,
		NameSpan:   b.spanOf(dt.Name.Pos, dt.Name.EndPos),
		Constraint: b.builtin(&dt.C, b.spanOf(dt.C.Pos, dt.C.EndPos)),
		Doc:        b.docBefore(dt.Pos.Offset),
		Span:       b.spanOf(dt.Pos, dt.EndPos),
	})
}

func (b *builder) parseTypeBody(plex *lexer.PeekingLexer, head *typeHeadNode) {
	nt := &TypeDecl{
		Name:       head.Name.Value,
		NameSpan:   b.spanOf(head.Name.Pos, head.Name.EndPos),
		IsAbstract: head.Abstract,
		IsPart:     head.Part,
		Doc:        b.docBefore(head.Pos.Offset),
	}
	if head.Extends != nil {
		for i := range head.Extends.Refs {
			nt.Extends = append(nt.Extends, b.typeRef(&head.Extends.Refs[i]))
		}
	}

	end := b.parseMembers(plex, nt)
	nt.Span = b.spanFromOffsets(head.Pos.Offset, end)
	b.file.Types = append(b.file.Types, nt)
}

// parseMembers consumes the type body up to its closing brace and returns the body's end offset. A body that
// ends without its "}" is reported once, unless the failure before it already covers it.
func (b *builder) parseMembers(plex *lexer.PeekingLexer, nt *TypeDecl) int {
	var skipped skipScan
	// covered: the last member failed and its report stands for a missing "}" ([builder.failed]).
	covered := false
	for {
		t := plex.Peek()
		i := b.tokenAt(t.Pos.Offset)
		switch {
		case t.EOF():
			if !covered {
				b.reportUnparsed(diag.Error, b.pointAt(t.Pos), "unexpected end of input in a type body")
			}
			nt.LostMember = true
			return len(b.src)
		case b.declarationAt(i, true):
			if !covered {
				b.reportUnparsed(diag.Error, b.tokenSpan(t), `type body has no closing "}" before this declaration`)
			}
			nt.LostMember = true
			return b.endBefore(t.Pos.Offset)
		case t.Type == b.ps.tok.rbrace:
			nt.LostMember = nt.LostMember || skipped.end()
			plex.Next()
			return t.Pos.Offset + 1
		}
		m, err := b.tryMember(plex)
		if err != nil {
			from := t.Pos.Offset
			covered = b.failed(plex, err, diag.Error, "in a type body", func(past int, ends bool) bool {
				if ends {
					advanceTo(plex, past)
					return false
				}
				return b.skip(plex, past, b.memberResume())
			})
			nt.LostMember = nt.LostMember || b.scanSkip(&skipped, from, plex.Peek().Pos.Offset)
			continue
		}
		covered = false
		nt.LostMember = nt.LostMember || skipped.end()
		b.addMember(nt, m)
	}
}

// tryMember parses one member. An invariant needs a token that ends a member after it, and any other member
// fails only when it began an optional part and dropped it.
func (b *builder) tryMember(plex *lexer.PeekingLexer) (*memberNode, error) {
	return tryWhole(b.ps.member, plex,
		func() bool { return b.memberEnds(b.tokenAt(plex.Peek().Pos.Offset)) },
		func(m *memberNode, strict error, next int) bool {
			if m.Inv != nil {
				return false
			}
			if t := &b.toks[b.tokenAt(next)]; t.Type == b.ps.tok.lpar || t.Value == "@" {
				return true
			}
			return !refusedBeyond(strict, next)
		})
}

func (b *builder) addMember(nt *TypeDecl, m *memberNode) {
	switch {
	case m.Inv != nil:
		b.addInvariant(nt, m.Inv)
	case m.TAnn != nil:
		if na := b.annotation(
			m.TAnn.Name, m.TAnn.Args, b.docBefore(m.TAnn.Pos.Offset),
			b.spanOf(m.TAnn.Pos, m.TAnn.EndPos), 0,
		); na != nil {
			nt.Annotations = append(nt.Annotations, na)
		}
	case m.Assoc != nil:
		b.addAssociation(nt, m.Assoc)
	case m.Comp != nil:
		b.addComposition(nt, m.Comp)
	case m.Prop != nil:
		b.addProp(nt, m.Prop)
	}
}

func (b *builder) addAssociation(nt *TypeDecl, a *assocNode) {
	rel := &Relation{
		Kind:     RelationAssociation,
		Name:     a.Name.value(),
		NameSpan: b.spanOf(a.Name.Pos, a.Name.EndPos),
		Target:   b.typeRef(&a.Target),
		Doc:      b.docBefore(a.Pos.Offset),
		Span:     b.spanOf(a.Pos, a.EndPos),
	}
	b.checkRelationName(rel.Name, rel.NameSpan)
	rel.Optional, rel.Many = multiplicityOf(a.Mult)
	if a.Body != nil {
		for i := range a.Body.Props {
			rel.Properties = append(rel.Properties, b.edgeProp(&a.Body.Props[i]))
		}
	}
	nt.Relations = append(nt.Relations, rel)
}

func (b *builder) addComposition(nt *TypeDecl, c *compNode) {
	rel := &Relation{
		Kind:     RelationComposition,
		Name:     c.Name.value(),
		NameSpan: b.spanOf(c.Name.Pos, c.Name.EndPos),
		Target:   b.typeRef(&c.Target),
		Doc:      b.docBefore(c.Pos.Offset),
		Span:     b.spanOf(c.Pos, c.EndPos),
	}
	b.checkRelationName(rel.Name, rel.NameSpan)
	rel.Optional, rel.Many = multiplicityOf(c.Mult)
	nt.Relations = append(nt.Relations, rel)
}

func (b *builder) edgeProp(p *relPropNode) *Property {
	return &Property{
		Name:       p.Name.Value,
		NameSpan:   b.spanOf(p.Name.Pos, p.Name.EndPos),
		Constraint: b.constraint(&p.Type),
		IsRequired: p.Required,
		Doc:        b.docBefore(p.Pos.Offset),
		Span:       b.spanOf(p.Pos, p.EndPos),
	}
}

// multiplicityOf reads the spellings the grammar admits, which never reach the final return. An omitted
// multiplicity means optional and single.
func multiplicityOf(m *multNode) (optional, many bool) {
	if m == nil {
		return true, false
	}
	if m.Many {
		return true, true
	}
	tail := ""
	if m.Tail != nil {
		tail = *m.Tail
	}
	switch {
	case m.Head == "_" && tail == "many":
		return true, true
	case m.Head == "_":
		return true, false
	case m.Head == "one" && tail == "many":
		return false, true
	case m.Head == "one":
		return false, false
	}
	return true, false
}

func (b *builder) addProp(nt *TypeDecl, p *propNode) {
	np := &Property{
		Name:         p.Name.Value,
		NameSpan:     b.spanOf(p.Name.Pos, p.Name.EndPos),
		Constraint:   b.constraint(&p.Type),
		IsPrimaryKey: p.Primary,
		IsRequired:   p.Required,
		Doc:          b.docBefore(p.Pos.Offset),
		Span:         b.spanOf(p.Pos, p.EndPos),
	}
	nameLine := b.positionAt(p.Name.Pos.Offset).Line
	// Every annotation after one that begins a line stands on that line or a later one, so it is detached
	// too.
	detached := 0
	for i := range p.Anns {
		a := &p.Anns[i]
		if detached == 0 && b.startsLine(a.Pos.Offset) {
			detached = nameLine
		}
		if na := b.annotation(a.Name, a.Args, "", b.spanOf(a.Pos, a.EndPos), detached); na != nil {
			np.Annotations = append(np.Annotations, na)
		}
	}
	nt.Properties = append(nt.Properties, np)
}

// annotation builds one annotation, or returns nil for one whose argument list did not parse: a bare
// annotation in the tree would draw a second diagnostic for having no arguments.
func (b *builder) annotation(name lcWordNode, args *argsNode, doc string, span location.Span, detached int) *Annotation {
	if args == nil && b.parenFollows(name.EndPos.Offset) {
		return nil
	}
	na := &Annotation{
		Name:             name.Value,
		NameSpan:         b.spanOf(name.Pos, name.EndPos),
		Doc:              doc,
		DetachedFromLine: detached,
		Span:             span,
	}
	if args == nil {
		return na
	}
	na.HasParens = true
	for i := range args.Args {
		na.Args = append(na.Args, b.arg(&args.Args[i]))
	}
	return na
}

// arg classifies one annotation argument. A quoted string that will not unquote becomes a literal whose Text
// is its raw spelling and draws no diagnostic here, since schema's annotation rules judge it.
func (b *builder) arg(a *argNode) Arg {
	out := Arg{Span: b.spanOf(a.Pos, a.EndPos)}
	switch {
	case a.Ident != nil:
		out.Kind, out.Text = ArgIdentifier, *a.Ident
	case a.UC != nil:
		out.Kind, out.Text = ArgIdentifier, *a.UC
	case a.Lit != nil:
		out.Kind, out.Text = ArgLiteral, *a.Lit
		if isQuoted(*a.Lit) {
			if text, err := unquote(*a.Lit); err == nil {
				out.Kind, out.Text, out.Raw = ArgString, text, *a.Lit
			}
		}
	}
	return out
}

func (b *builder) addInvariant(nt *TypeDecl, inv *invNode) {
	// An invariant left out of the tree still owns its doc comment.
	doc := b.docBefore(inv.Pos.Offset)
	// Unreachable: ParseTypeWith fails the whole member parse instead.
	res, ok := inv.Expr.(exprResult)
	if !ok {
		b.reportUnparsed(diag.Error, b.pointAt(inv.Pos), "invariant missing expression")
		return
	}
	// A message that will not unquote drops the invariant, so its expression's literals are not reported. One
	// the source rules refuse does not stop them.
	b.file.Expressions = append(b.file.Expressions, b.spanFromOffsets(res.Start, res.End))
	msg, err := b.unquoteAt(&inv.Msg, "invalid invariant message")
	if err == nil || errors.Is(err, errRefusedText) {
		for _, d := range res.Diags {
			b.report(diag.Error, diag.E_INVALID_INVARIANT, b.spanFromOffsets(d.Start, d.End), d.Msg)
		}
	}
	if err != nil {
		return
	}
	ni := &Invariant{
		MessageRaw:  inv.Msg.Raw,
		MessageSpan: b.spanOf(inv.Msg.Pos, inv.Msg.EndPos),
		Expr:        res.E,
		Text:        res.Text,
		NoValue:     res.NoValue,
		Doc:         doc,
		Span:        b.spanOf(inv.Pos, inv.EndPos),
	}
	ni.Message = msg
	nt.Invariants = append(nt.Invariants, ni)
}

func (b *builder) typeRef(r *typeRefNode) *TypeRef {
	out := &TypeRef{
		Name:     r.Name.Value,
		NameSpan: b.spanOf(r.Name.Pos, r.Name.EndPos),
		Span:     b.spanOf(r.Pos, r.EndPos),
	}
	if r.Qual != nil {
		out.Qualifier = *r.Qual
	}
	return out
}

// tryParse attempts one construct, restoring the lexer on failure to the construct's first token.
func tryParse[G any](p *participle.Parser[G], plex *lexer.PeekingLexer) (*G, error) {
	cp := plex.MakeCheckpoint()
	v, err := p.ParseFromLexer(plex, participle.AllowTrailing(true))
	if err != nil {
		plex.LoadCheckpoint(cp)
		return nil, err //nolint:wrapcheck // the caller inspects participle's error type to place the diagnostic
	}
	return v, nil
}

// tryWhole parses one construct, which stands when ends admits the token after it, or when keep accepts the
// error of a second parse, which fails because it allows no trailing token. Otherwise it restores the lexer
// and returns that error with the first parse's value, nil when that parse failed.
func tryWhole[G any](p *participle.Parser[G], plex *lexer.PeekingLexer, ends func() bool, keep func(v *G, strict error, next int) bool) (*G, error) {
	cp := plex.MakeCheckpoint()
	v, err := tryParse(p, plex)
	if err != nil || ends() {
		return v, err
	}
	next := plex.Peek().Pos.Offset
	after := plex.MakeCheckpoint()
	plex.LoadCheckpoint(cp)
	_, strict := p.ParseFromLexer(plex)
	if keep(v, strict, next) {
		plex.LoadCheckpoint(after)
		return v, nil
	}
	plex.LoadCheckpoint(cp)
	return v, strict //nolint:wrapcheck // the caller inspects participle's error type to place the diagnostic
}

// refusedBeyond reports whether strict, the error of a parse with no trailing token allowed, lies past next,
// the token after the construct as first parsed: an optional part of the construct began and was dropped.
func refusedBeyond(strict error, next int) bool {
	pe, ok := errors.AsType[participle.Error](strict)
	return ok && pe.Position().Offset > next
}

// resume says where recovery may stop: at admits b.toks[i] at brace depth depth, and closes stops at the
// body's own "}". free is false inside a "(" or "[" that never closes, save at a line's first token;
// atLeastOne forces progress.
type resume struct {
	at         func(i, depth int, free bool) bool
	atLeastOne bool
	closes     bool
}

// skip moves plex past a failed construct to where parsing resumes, never before the byte past, and reports
// whether it stopped inside a group the skipped text opened. A run of modifiers it passed without stopping
// began the declaration it names, so no word of that run resumes parsing.
func (b *builder) skip(plex *lexer.PeekingLexer, past int, r resume) (inside bool) {
	tok := b.ps.tok
	i := b.tokenAt(plex.Peek().Pos.Offset)
	depth, consumed, unclosed, run := 0, 0, 0, -1
	for ; !b.toks[i].EOF(); consumed++ {
		t := &b.toks[i]
		if r.closes && depth == 0 && t.Type == tok.rbrace {
			break
		}
		if i > run && (consumed > 0 || !r.atLeastOne) && t.Pos.Offset >= past &&
			r.at(i, depth, unclosed == 0 || b.startsLine(t.Pos.Offset)) {
			break
		}
		if i > run && b.modifierAt(i) && r.at(i, depth, true) {
			if name, ok := b.declarationHead(i); ok {
				run = name
			}
		}
		last := i
		switch t.Type {
		case tok.lpar, tok.lbrack:
			if c := b.closerOf(i); c >= 0 {
				last = c
			} else {
				unclosed++
			}
		case tok.lbrace:
			depth++
			unclosed = 0
		case tok.rbrace:
			depth--
			unclosed = 0
		}
		i = b.code(last + 1)
	}
	advanceTo(plex, b.toks[i].Pos.Offset)
	return depth > 0 || unclosed > 0
}

func advanceTo(plex *lexer.PeekingLexer, offset int) {
	for t := plex.Peek(); !t.EOF() && t.Pos.Offset < offset; t = plex.Peek() {
		plex.Next()
	}
}

// fileResume is where recovery between declarations stops. Inside a body the failed construct opened, a
// declaration counts only as [builder.declarationAt] judges one inside a type body.
func (b *builder) fileResume(imports bool) resume {
	return resume{atLeastOne: true, at: func(i, depth int, _ bool) bool {
		if depth > 0 {
			return b.declarationAt(i, true)
		}
		return b.declarationAt(i, false) || imports && b.toks[i].Value == "import"
	}}
}

// memberResume is where recovery inside a type body stops: the body's "}", a member outside every group the
// failed member left open, and a declaration at any depth, which closes the body.
func (b *builder) memberResume() resume {
	return resume{atLeastOne: true, closes: true, at: func(i, depth int, free bool) bool {
		return depth == 0 && free && b.memberAt(i) || b.declarationAt(i, true)
	}}
}

// memberEnds reports whether a member may end before b.toks[i]: the end of input,
// the body's "}", another member or a declaration.
func (b *builder) memberEnds(i int) bool {
	t := &b.toks[i]
	return t.EOF() || t.Type == b.ps.tok.rbrace || b.memberAt(i) || b.declarationAt(i, true)
}

// memberAt reports whether b.toks[i] begins a sequence only a member begins, as the package doc lists them.
func (b *builder) memberAt(i int) bool {
	tok := b.ps.tok
	t := &b.toks[i]
	switch {
	case t.Value == "-->", t.Value == "*->", t.Value == "@@":
		return true
	case t.Value == "!":
		return b.toks[b.code(i+1)].Type == tok.str
	case t.Type == tok.lcWord && !propertyNameExclusions[t.Value]:
		n := b.code(i + 1)
		switch b.toks[n].Type {
		case tok.ucWord:
			return true
		case tok.lcWord:
			return b.toks[b.code(n+1)].Type == tok.period
		}
	}
	return false
}

// declarationAt reports whether b.toks[i] begins a sequence only a declaration begins, as the package doc
// lists them. Every word of a modifier run begins one by this test.
func (b *builder) declarationAt(i int, inBody bool) bool {
	name, ok := b.declarationHead(i)
	if !ok {
		return false
	}
	k := b.code(name + 1)
	switch b.toks[k].Value {
	case "{", "=":
		return true
	case "extends":
		return !inBody || b.parentsThenBrace(k)
	}
	return false
}

// declarationHead returns the index of the name that a declaration beginning at b.toks[i] declares. A
// modifier on the line of the "@", "@@" or "as" before it names that annotation or alias and begins no
// declaration.
func (b *builder) declarationHead(i int) (int, bool) {
	tok := b.ps.tok
	if b.modifierAt(i) {
		if b.namesTheClauseBefore(i) {
			return 0, false
		}
		i = b.afterRun(i)
	}
	if b.toks[i].Type != tok.lcWord || b.toks[i].Value != "type" {
		return 0, false
	}
	name := b.code(i + 1)
	if b.toks[name].Type != tok.ucWord || IsDatatypeKeyword(b.toks[name].Value) {
		return 0, false
	}
	return name, true
}

func (b *builder) namesTheClauseBefore(i int) bool {
	p := b.codeBefore(i)
	if p < 0 || b.startsLine(b.toks[i].Pos.Offset) {
		return false
	}
	switch b.toks[p].Value {
	case "@", "@@", "as":
		return true
	}
	return false
}

func isModifier(word string) bool {
	return word == "abstract" || word == "part"
}

func (b *builder) modifierAt(i int) bool {
	return b.toks[i].Type == b.ps.tok.lcWord && isModifier(b.toks[i].Value)
}

// afterRun returns the index of the first token the grammar sees after the run of "abstract" and "part" that
// b.toks[i] stands in. Recovery asks at every word of a run, so the ends are found once.
func (b *builder) afterRun(i int) int {
	if b.runEnds == nil {
		b.runEnds = map[int]int{}
		for k := len(b.toks) - 1; k >= 0; k-- {
			if !b.modifierAt(k) {
				continue
			}
			n := b.code(k + 1)
			if end, ok := b.runEnds[n]; ok {
				n = end
			}
			b.runEnds[k] = n
		}
	}
	return b.runEnds[i]
}

// parentsThenBrace reports whether the "extends" at b.toks[k] is followed by a parent list and then "{".
func (b *builder) parentsThenBrace(k int) bool {
	tok := b.ps.tok
	i := b.code(k + 1)
	for {
		if t := b.toks[i].Type; (t == tok.lcWord || t == tok.ucWord) && b.toks[b.code(i+1)].Type == tok.period {
			i = b.code(b.code(i+1) + 1)
		}
		if b.toks[i].Type != tok.ucWord {
			return false
		}
		i = b.code(i + 1)
		switch b.toks[i].Type {
		case tok.lbrace:
			return true
		case tok.comma:
			if i = b.code(i + 1); b.toks[i].Type == tok.lbrace {
				return true
			}
		default:
			return false
		}
	}
}

// closerOf returns the index of the token that closes the "(" or "[" at b.toks[i], or -1 when none closes it
// before the next brace.
func (b *builder) closerOf(i int) int {
	if b.closers == nil {
		b.matchGroups()
	}
	if c, ok := b.closers[i]; ok {
		return c
	}
	return -1
}

// matchGroups pairs each "(" and "[" with the token that closes it. A closer closes the innermost open group
// of its own kind, which leaves every group opened inside that one unclosed, and so does a brace every open
// group.
func (b *builder) matchGroups() {
	tok := b.ps.tok
	b.closers = map[int]int{}
	var open []int
	for i := range b.toks {
		switch t := b.toks[i].Type; t {
		case tok.lpar, tok.lbrack:
			open = append(open, i)
		case tok.rpar, tok.rbrack:
			want := tok.lpar
			if t == tok.rbrack {
				want = tok.lbrack
			}
			for k, at := range slices.Backward(open) {
				if b.toks[at].Type == want {
					b.closers[at] = i
					open = open[:k]
					break
				}
			}
		case tok.lbrace, tok.rbrace:
			open = open[:0]
		}
	}
}

// tokenAt returns the index of the first token at or after offset.
func (b *builder) tokenAt(offset int) int {
	i, _ := slices.BinarySearchFunc(b.toks, offset, func(t lexer.Token, target int) int {
		return t.Pos.Offset - target
	})
	return i
}

// code returns the index of the first token at or after i that the grammar sees. b.toks ends with the
// end-of-input token, which is one.
func (b *builder) code(i int) int {
	for i < len(b.toks)-1 && b.ps.tok.trivia(&b.toks[i]) {
		i++
	}
	return i
}

// codeBefore returns the index of the last token before i that the grammar sees, or -1 when there is none.
func (b *builder) codeBefore(i int) int {
	i--
	for i >= 0 && b.ps.tok.trivia(&b.toks[i]) {
		i--
	}
	return i
}

// endBefore returns the end offset of the last token before the one at offset that the grammar sees, or
// offset when there is none.
func (b *builder) endBefore(offset int) int {
	p := b.codeBefore(b.tokenAt(offset))
	if p < 0 {
		return offset
	}
	return b.toks[p].Pos.Offset + len(b.toks[p].Value)
}

// skipScan carries what recovery skipped in one type body across consecutive skips, since one argument list
// that does not close can be skipped in several pieces.
type skipScan struct {
	depth     int  // parentheses the skipped text left open
	insideAt  int  // the least depth of a member start inside them, 0 for none
	annotated bool // the last token that is no space or comment was "@"
}

// scanSkip reports whether the text [from, to) that recovery skipped may hold a member: a token that can
// begin one, or an upper-case word such as a misspelled modifier, outside parentheses that close. An
// annotation's name is none.
func (b *builder) scanSkip(s *skipScan, from, to int) bool {
	tok := b.ps.tok
	for i := b.tokenAt(from); i < len(b.toks) && b.toks[i].Pos.Offset < to; i++ {
		t := &b.toks[i]
		if tok.trivia(t) {
			continue
		}
		name := s.annotated
		s.annotated = false
		switch {
		case t.Type == tok.lpar:
			s.depth++
		case t.Type == tok.rpar:
			if s.depth > 0 {
				s.depth--
				if s.insideAt > s.depth {
					s.insideAt = 0
				}
			}
		case t.Value == "@":
			s.annotated = true
		case name && (t.Type == tok.lcWord || t.Type == tok.ucWord):
		case t.Type == tok.ucWord || memberStart(tok, t):
			if s.depth == 0 {
				return true
			}
			if s.insideAt == 0 || s.depth < s.insideAt {
				s.insideAt = s.depth
			}
		}
	}
	return false
}

// end closes the skipped text where parsing resumes or the body ends: a parenthesis still open there may have
// swallowed a member its author wrote.
func (s *skipScan) end() bool {
	lost := s.insideAt > 0
	*s = skipScan{}
	return lost
}

// parenFollows reports whether the first token the grammar sees at or after offset is "(".
func (b *builder) parenFollows(offset int) bool {
	return b.toks[b.code(b.tokenAt(offset))].Type == b.ps.tok.lpar
}

// startsLine reports whether the token at offset begins a line. A block comment is read as absent, its line
// breaks with it.
func (b *builder) startsLine(offset int) bool {
	// Backward from offset: a scan of the line per annotation makes a line of them quadratic.
	for i := b.tokenAt(offset) - 1; i >= 0; i-- {
		t := &b.toks[i]
		if !b.ps.tok.trivia(t) {
			return false
		}
		b.counted += len(t.Value)
		if t.Type != b.ps.tok.docComment && strings.ContainsAny(t.Value, "\r\n") {
			return true
		}
	}
	return true
}

// memberStart reports whether t can begin a type-body member. The property position excludes only
// propertyNameExclusions: the other words of reservedLC are legal property names.
func memberStart(tok tokenTypes, t *lexer.Token) bool {
	switch t.Value {
	case "@@", "!", "-->", "*->":
		return true
	}
	return t.Type == tok.lcWord && !propertyNameExclusions[t.Value]
}

// deeperErr picks whichever error reached further into the input, which is the declaration shape the author
// was most likely writing.
func deeperErr(a, c error) error {
	var pa, pc participle.Error
	okA, okC := errors.As(a, &pa), errors.As(c, &pc)
	switch {
	case okA && okC && pa.Position().Offset >= pc.Position().Offset:
		return a
	case okA && okC:
		return c
	case okA:
		return a
	default:
		return c
	}
}

// docBefore returns the documentation of the block comment that stands directly before the token at offset,
// past white space and line comments, and records the comment as attached.
func (b *builder) docBefore(offset int) string {
	tok := b.ps.tok
	for j := b.tokenAt(offset) - 1; j >= 0; j-- {
		t := &b.toks[j]
		switch t.Type {
		case tok.ws, tok.slComment:
			continue
		case tok.docComment:
			b.useDoc(j)
			return DocText(b.src, t.Pos.Offset+len("/*"), t.Pos.Offset+len(t.Value)-len("*/"))
		}
		return ""
	}
	return ""
}

// claimDocs records every block comment in [from, to) as text recovery skipped, which draws no report.
func (b *builder) claimDocs(from, to int) {
	for i := b.tokenAt(from); i < len(b.toks) && b.toks[i].Pos.Offset < to; i++ {
		if b.toks[i].Type == b.ps.tok.docComment {
			b.useDoc(i)
		}
	}
}

func (b *builder) useDoc(i int) {
	if b.docUsed == nil {
		b.docUsed = map[int]bool{}
	}
	b.docUsed[i] = true
}

// reportStrayDocs reports each block comment that documents no declaration and stands in no skipped text.
func (b *builder) reportStrayDocs() {
	for i := range b.toks {
		if t := &b.toks[i]; t.Type == b.ps.tok.docComment && !b.docUsed[i] {
			b.reportUnparsed(diag.Error, b.tokenSpan(t), "block comment is not directly before a declaration that takes one")
		}
	}
}

// failed reports one diagnostic for a construct that did not parse, after resync, since only then is the
// construct's whole extent known. It reports whether that diagnostic also stands for the missing end of the
// enclosing body.
func (b *builder) failed(plex *lexer.PeekingLexer, err error, sev diag.Severity, what string, resync func(past int, ends bool) bool) bool {
	from := plex.Peek().Pos.Offset
	b.docBefore(from)
	inside := resync(resumeFloor(err, from))
	to := plex.Peek().Pos.Offset
	b.claimDocs(from, to)
	b.syntaxErr(sev, err, what, from, to)
	at := errorOffset(err, from)
	return inside || at >= to || b.toks[b.tokenAt(at)].Type == b.ps.tok.rbrace
}

// errorOffset returns the byte at which err places the failure, or from when it carries no position.
func errorOffset(err error, from int) int {
	if ee, ok := errors.AsType[*exprError](err); ok {
		return ee.pos.Offset
	}
	if ut, ok := errors.AsType[*participle.UnexpectedTokenError](err); ok {
		return ut.Unexpected.Pos.Offset
	}
	if pe, ok := errors.AsType[participle.Error](err); ok {
		return pe.Position().Offset
	}
	return from
}

// resumeFloor returns the byte the failed parse reached, and whether the failed construct is known to end
// there. Recovery that restarts before it reports the same defect twice.
func resumeFloor(err error, from int) (past int, ends bool) {
	if ee, ok := errors.AsType[*exprError](err); ok && ee.reach > ee.pos.Offset {
		return ee.reach, ee.ends
	}
	if pe, ok := errors.AsType[participle.Error](err); ok {
		return pe.Position().Offset, false
	}
	return from, false
}

// syntaxErr turns a participle failure into one diagnostic. A malformed numeric literal anywhere in [from,
// to) owns it, and after that a List nested past the bound.
func (b *builder) syntaxErr(sev diag.Severity, err error, what string, from, to int) {
	if bad := b.firstInvalidNumber(from, to); bad != nil {
		b.reportUnparsed(sev, b.tokenSpan(bad), InvalidNumberMessage(bad.Value))
		return
	}
	if deep := b.firstDeepList(from, to); deep != nil {
		b.reportUnparsed(sev, b.tokenSpan(deep), fmt.Sprintf("List nests deeper than %d levels", MaxNesting))
		return
	}
	if ut, ok := errors.AsType[*participle.UnexpectedTokenError](err); ok {
		start := ut.Unexpected.Pos.Offset
		span := b.spanFromOffsets(start, start+len(ut.Unexpected.Value))
		b.reportUnparsed(sev, span, fmt.Sprintf("unexpected token %q %s", ut.Unexpected, what))
		return
	}
	if pe, ok := errors.AsType[participle.Error](err); ok {
		at := pe.Position().Offset
		b.reportUnparsed(sev, b.tokenSpanAt(at), pe.Message())
		return
	}
	// The error carries no position, and byte 0 would blame an unrelated line.
	b.reportUnparsed(sev, b.tokenSpanAt(from), err.Error())
}

// tokenSpanAt returns the extent of the token starting at offset, or a zero-width span there when no token
// does. An editor underlines nothing for a zero-width range.
func (b *builder) tokenSpanAt(offset int) location.Span {
	i, ok := slices.BinarySearchFunc(b.toks, offset, func(t lexer.Token, target int) int {
		return t.Pos.Offset - target
	})
	if ok && i < len(b.toks) {
		return b.tokenSpan(&b.toks[i])
	}
	return b.spanFromOffsets(offset, offset)
}

// firstInvalidNumber returns the earliest malformed-numeric token starting in [from, to), or nil.
func (b *builder) firstInvalidNumber(from, to int) *lexer.Token {
	want := b.ps.tok.invalidNumber
	i, _ := slices.BinarySearchFunc(b.toks, from, func(t lexer.Token, target int) int {
		return t.Pos.Offset - target
	})
	for ; i < len(b.toks); i++ {
		t := &b.toks[i]
		if t.EOF() || t.Pos.Offset >= to {
			return nil
		}
		if t.Type == want {
			return t
		}
	}
	return nil
}

func (b *builder) report(sev diag.Severity, code diag.Code, span location.Span, msg string) {
	b.issues = append(b.issues, diag.NewIssue(sev, code, msg).WithSpan(span).Build())
}

// reportUnparsed reports E_SYNTAX for text the grammar does not match, and records the issue for
// [File.Unparsed].
func (b *builder) reportUnparsed(sev diag.Severity, span location.Span, msg string) {
	issue := diag.NewIssue(sev, diag.E_SYNTAX, msg).WithSpan(span).Build()
	b.issues = append(b.issues, issue)
	b.unparsed = append(b.unparsed, issue)
}

func (b *builder) reportf(code diag.Code, span location.Span, format string, args ...any) {
	b.report(diag.Error, code, span, fmt.Sprintf(format, args...))
}

func compareIssues(a, c diag.Issue) int {
	if d := a.Span().Compare(c.Span()); d != 0 {
		return d
	}
	return strings.Compare(a.Code().String(), c.Code().String())
}

// spanOf builds a span between two lexer positions. Only their byte offsets are read: the lexer counts lines
// on "\n" alone, so its line and column are wrong after a bare "\r".
func (b *builder) spanOf(start, end lexer.Position) location.Span {
	return b.spanFromOffsets(start.Offset, end.Offset)
}

// spanFromOffsets builds a span from byte offsets. It forces start before end, since recovery can leave an
// end behind its start.
func (b *builder) spanFromOffsets(start, end int) location.Span {
	s, e := b.positionAt(start), b.positionAt(end)
	if e.Offset < s.Offset {
		e = s
	}
	return location.Span{
		Source: b.sourceID,
		Start:  location.Position{Line: s.Line, Column: s.Column, Offset: s.Offset},
		End:    location.Position{Line: e.Line, Column: e.Column, Offset: e.Offset},
	}
}

func (b *builder) pointAt(pos lexer.Position) location.Span {
	return b.spanOf(pos, pos)
}

func (b *builder) tokenSpan(t *lexer.Token) location.Span {
	return b.spanFromOffsets(t.Pos.Offset, t.Pos.Offset+len(t.Value))
}

// validRuneStartAt returns the first byte of the valid multibyte rune that strictly contains offset, or -1
// when none does.
func validRuneStartAt(src string, offset int) int {
	if offset <= 0 || offset >= len(src) || utf8.RuneStart(src[offset]) {
		return -1
	}
	start := offset
	for start > 0 && !utf8.RuneStart(src[start]) {
		start--
	}
	// An invalid sequence decodes one byte at a time, so the rune found here can end at or before offset.
	_, size := utf8.DecodeRuneInString(src[start:])
	if start+size <= offset {
		return -1
	}
	return start
}

// positionAt derives a position from a byte offset, counting columns in runes. An offset inside a valid rune
// moves to that rune's start.
func (b *builder) positionAt(offset int) lexer.Position {
	offset = min(max(offset, 0), len(b.src))
	// An offset inside an invalid sequence stays put: the lexer gives each invalid byte its own token, so
	// moving one would put a token's end before its start.
	if start := validRuneStartAt(b.src, offset); start >= 0 {
		offset = start
	}
	line, atStart := slices.BinarySearch(b.lineStarts, offset)
	if !atStart {
		line--
	}
	return lexer.Position{
		Offset: offset,
		Line:   line + 1,
		Column: 1 + b.runesBefore(offset) - b.runesBefore(b.lineStarts[line]),
	}
}

// runeStride is the bytes between two marks, before each moves back to a character's start.
const runeStride = 8

// runeMark returns mark i: the character boundary at or before byte i*runeStride.
func (b *builder) runeMark(i int) int {
	at := i * runeStride
	if start := validRuneStartAt(b.src, at); start >= 0 {
		return start
	}
	return at
}

// runesBefore returns the number of runes in the source before offset, a character boundary. A byte that is
// not valid UTF-8 is one rune, as the lexer's column counter counts it.
func (b *builder) runesBefore(offset int) int {
	if b.runeMarks == nil {
		b.markRunes()
	}
	i := offset / runeStride
	return b.runeMarks[i] + b.runesBetween(b.runeMark(i), offset)
}

func (b *builder) markRunes() {
	b.runeMarks = make([]int, len(b.src)/runeStride+1)
	prev := 0
	for i := 1; i < len(b.runeMarks); i++ {
		mark := b.runeMark(i)
		b.runeMarks[i] = b.runeMarks[i-1] + b.runesBetween(prev, mark)
		prev = mark
	}
}

func (b *builder) runesBetween(start, end int) int {
	b.counted += end - start
	return utf8.RuneCountInString(b.src[start:end])
}

// DocText returns the documentation of the doc comment whose content, the text between "/*" and "*/", is
// src[start:end], its lines joined by LF. The Comments section of docs/SPEC.md states the rule.
func DocText(src string, start, end int) string {
	content := src[start:end]
	col := 0
	// A one-line comment has no continuation line, so it skips the scan back to its line's start.
	if strings.ContainsAny(content, "\r\n") {
		col = Column(src, start)
	}
	return strings.Join(LayoutDoc(content, col).Lines, "\n")
}

// tabWidth is the columns between two tab stops.
const tabWidth = 4

// Column returns the column of src[offset] in its line, counted from 0 at the line's start as [Advance]
// counts.
func Column(src string, offset int) int {
	start := strings.LastIndexAny(src[:offset], "\r\n") + 1
	return Advance(0, src[start:offset])
}

// Advance returns the column after s is written from column col: a tab moves to the next multiple of four,
// and any other character moves one column.
func Advance(col int, s string) int {
	for _, r := range s {
		if r == '\t' {
			col += tabWidth - col%tabWidth
		} else {
			col++
		}
	}
	return col
}

// DocLayout is a doc comment's content divided as [DocText] reads it: the documentation's lines, and the
// white space the documentation leaves out.
type DocLayout struct {
	// Lines is the documentation's lines; [DocText] joins them by LF.
	Lines []string
	// First is the index of the first line that follows a line end: 0 when a line end precedes the text, 1
	// when the text starts after "/*".
	First int
	// Indent is the leading spaces and tabs removed from every line from First on that holds text: those the
	// lines share, up to the column where the first line's text starts when First is 1.
	Indent string
	// Before counts the line ends between "/*" and the text's first line, and After those between its last
	// line and "*/".
	Before, After int
	// Open is the spaces and tabs between "/*" and text on its line, and Close those before "*/" on its line.
	Open, Close string
}

// LayoutDoc divides a doc comment's content, which starts at column col of its line. The spaces and tabs
// before a line end are in no part.
func LayoutDoc(content string, col int) DocLayout {
	lines := docLines(content)
	l := DocLayout{Close: content[len(strings.TrimRight(content, " \t")):]}
	text := len(lines)
	for text > 0 && lines[text-1] == "" {
		text--
	}
	if text == 0 {
		l.After = len(lines) - 1
		return l
	}
	l.After, lines = len(lines)-text, lines[:text]
	// A first line that follows "/*" holds none of the indentation.
	if first := strings.TrimLeft(lines[0], " \t"); first != "" {
		l.Open, l.First, lines[0] = lines[0][:len(lines[0])-len(first)], 1, first
	} else {
		for lines[l.Before] == "" {
			l.Before++
		}
		lines = lines[l.Before:]
	}
	found := false
	for _, line := range lines[l.First:] {
		if line == "" {
			continue
		}
		lead := leadingBlanks(line)
		if !found {
			l.Indent, found = lead, true
			continue
		}
		l.Indent = l.Indent[:commonPrefixLen(l.Indent, lead)]
	}
	if l.First == 1 {
		l.Indent = l.Indent[:prefixWithin(l.Indent, Advance(col, l.Open))]
	}
	for i, line := range lines {
		lines[i] = strings.TrimPrefix(line, l.Indent)
	}
	l.Lines = lines
	return l
}

// docLines splits text at each CR LF, CR and LF and returns each line without its end and without the spaces
// and tabs before it.
func docLines(text string) []string {
	lines := make([]string, 0, 1+strings.Count(text, "\n")+strings.Count(text, "\r"))
	start := 0
	for i := 0; i < len(text); i++ {
		if text[i] != '\r' && text[i] != '\n' {
			continue
		}
		lines = append(lines, strings.TrimRight(text[start:i], " \t"))
		if text[i] == '\r' && i+1 < len(text) && text[i+1] == '\n' {
			i++
		}
		start = i + 1
	}
	return append(lines, strings.TrimRight(text[start:], " \t"))
}

func leadingBlanks(line string) string {
	return line[:len(line)-len(strings.TrimLeft(line, " \t"))]
}

// prefixWithin returns the length of the longest prefix of blanks, spaces and tabs, that ends at or before
// column limit.
func prefixWithin(blanks string, limit int) int {
	col := 0
	for i := range len(blanks) {
		if col = Advance(col, blanks[i:i+1]); col > limit {
			return i
		}
	}
	return len(blanks)
}

func commonPrefixLen(a, b string) int {
	n := min(len(a), len(b))
	for i := range n {
		if a[i] != b[i] {
			return i
		}
	}
	return n
}

// value returns the alias's spelling, whichever branch matched.
func (a *anyNameNode) value() string {
	switch {
	case a.LC != nil:
		return *a.LC
	case a.UC != nil:
		return *a.UC
	}
	return ""
}
