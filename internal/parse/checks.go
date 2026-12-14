package parse

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/location"
)

// Bounds on a Vector's dimension count. The upper one keeps a declared dimension from exhausting memory
// downstream.
const (
	MinVectorDimensions = 1
	MaxVectorDimensions = 65536
)

// MaxIndexedVectorDimensions is the most dimensions a Neo4j vector index takes. A Vector may hold more, up to
// [MaxVectorDimensions], but a load refuses an @vector that names one.
const MaxIndexedVectorDimensions = 4096

const unbounded = "_"

// relationNameRE is UPPER_SNAKE, so a relation name's lower-case spelling, its field name, names one
// relation.
var relationNameRE = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)

func (b *builder) checkRelationName(name string, span location.Span) {
	if relationNameRE.MatchString(name) {
		return
	}
	b.reportf(diag.E_INVALID_NAME, span,
		"relation name %q is not UPPER_SNAKE: an uppercase letter, then uppercase letters, digits or underscores", name)
}

// constraint maps a parsed datatype reference and runs the checks that read only the constraint's own written
// arguments.
func (b *builder) constraint(c *constraintNode) *Constraint {
	span := b.spanOf(c.Pos, c.EndPos)
	switch {
	case c.B != nil:
		return b.builtin(c.B, span)
	case c.Ali != nil:
		return b.aliasConstraint(c.Ali, span)
	}
	return &Constraint{Span: span}
}

func (b *builder) aliasConstraint(a *aliasC, span location.Span) *Constraint {
	ref := &TypeRef{
		Name:     a.Name.Value,
		NameSpan: b.spanOf(a.Name.Pos, a.Name.EndPos),
		Span:     b.spanOf(a.Pos, a.EndPos),
	}
	if a.Qual != nil {
		ref.Qualifier = *a.Qual
	}
	return &Constraint{Kind: ConstraintAlias, Span: span, Alias: ref}
}

func (b *builder) builtin(c *builtinNode, span location.Span) *Constraint {
	switch {
	case c.Int != nil:
		return b.intConstraint(c.Int, span)
	case c.Flt != nil:
		return b.floatConstraint(c.Flt, span)
	case c.Boo != nil:
		return &Constraint{Kind: ConstraintBoolean, Span: span}
	case c.Str != nil:
		return b.stringConstraint(c.Str, span)
	case c.Enu != nil:
		return b.enumConstraint(c.Enu, span)
	case c.Pat != nil:
		return b.patternConstraint(c.Pat, span)
	case c.Tim != nil:
		return &Constraint{Kind: ConstraintTimestamp, Span: span}
	case c.Dat != nil:
		return &Constraint{Kind: ConstraintDate, Span: span}
	case c.UUID != nil:
		return &Constraint{Kind: ConstraintUUID, Span: span}
	case c.Vec != nil:
		return b.vectorConstraint(c.Vec, span)
	case c.Lst != nil:
		return b.listConstraint(c.Lst, span)
	}
	return &Constraint{Span: span}
}

func (b *builder) intConstraint(c *intC, span location.Span) *Constraint {
	out := &Constraint{Kind: ConstraintInteger, Span: span}
	bounds := c.Bounds
	if bounds == nil {
		return out
	}
	whole := b.spanOf(c.Pos, c.EndPos)
	out.Bounds = b.boundsOf(bounds)
	minV, badMin := b.intBound(&bounds.MinTok)
	maxV, badMax := b.intBound(&bounds.MaxTok)
	out.IntMin, out.IntMax = minV, maxV
	out.MinRefused, out.MaxRefused = badMin, badMax
	if minV != nil && maxV != nil && *minV > *maxV {
		b.reportf(diag.E_INVALID_CONSTRAINT, whole,
			"integer bounds inverted: min %d > max %d", *minV, *maxV)
	}
	return out
}

// intBound parses one signed integer bound and reports whether it refused the bound. An unbounded side has no
// value and is not refused.
func (b *builder) intBound(t *boundTok) (*int64, bool) {
	if t.Text == unbounded {
		b.warnPointlessMinus(t.Neg, t.Pos.Offset)
		return nil, false
	}
	text := t.Text
	if t.Neg {
		text = "-" + text
	}
	v, err := strconv.ParseInt(text, 10, 64)
	if err != nil {
		b.reportf(diag.E_INVALID_CONSTRAINT, b.spanOf(t.Pos, t.EndPos),
			"invalid integer bound: %v", err)
		return nil, true
	}
	return &v, false
}

func (b *builder) floatConstraint(c *fltC, span location.Span) *Constraint {
	out := &Constraint{Kind: ConstraintFloat, Span: span}
	bounds := c.Bounds
	if bounds == nil {
		return out
	}
	whole := b.spanOf(c.Pos, c.EndPos)
	out.Bounds = b.fltBoundsOf(bounds)
	minV, badMin := b.floatBound(&bounds.MinTok)
	maxV, badMax := b.floatBound(&bounds.MaxTok)
	out.FloatMin, out.FloatMax = minV, maxV
	out.MinRefused, out.MaxRefused = badMin, badMax
	if minV != nil && maxV != nil && *minV > *maxV {
		b.reportf(diag.E_INVALID_CONSTRAINT, whole,
			"float bounds inverted: min %v > max %v", *minV, *maxV)
	}
	return out
}

func (b *builder) floatBound(t *fltBoundTok) (*float64, bool) {
	if t.Text == unbounded {
		b.warnPointlessMinus(t.Neg, t.Pos.Offset)
		return nil, false
	}
	text := t.Text
	if t.Neg {
		text = "-" + text
	}
	v, err := strconv.ParseFloat(text, 64)
	if err != nil {
		b.reportf(diag.E_INVALID_CONSTRAINT, b.spanOf(t.Pos, t.EndPos),
			"invalid float bound: %v", err)
		return nil, true
	}
	return &v, false
}

// warnPointlessMinus reports a minus sign written before the unbounded marker, at the sign, which is the
// character to delete.
func (b *builder) warnPointlessMinus(neg bool, at int) {
	if !neg {
		return
	}
	span := b.spanFromOffsets(at, at+1)
	b.report(diag.Warning, diag.E_INVALID_CONSTRAINT, span,
		"minus sign before '_' (unbounded) has no effect")
}

func (b *builder) stringConstraint(c *strC, span location.Span) *Constraint {
	out := &Constraint{Kind: ConstraintString, Span: span}
	bounds := c.Bounds
	if bounds == nil {
		return out
	}
	out.Bounds = b.lenBoundsOf(bounds)
	out.LenMin, out.LenMax, out.MinRefused, out.MaxRefused = b.lengthBounds(bounds, b.spanOf(c.Pos, c.EndPos), "string")
	return out
}

func (b *builder) listConstraint(c *lstC, span location.Span) *Constraint {
	out := &Constraint{Kind: ConstraintList, Span: span}
	if c.Elem != nil {
		out.Elem = b.constraint(c.Elem)
	}
	bounds := c.Bounds
	if bounds == nil {
		return out
	}
	out.Bounds = b.lenBoundsOf(bounds)
	out.LenMin, out.LenMax, out.MinRefused, out.MaxRefused = b.lengthBounds(bounds, b.spanOf(c.Pos, c.EndPos), "list")
	return out
}

// lengthBounds parses an unsigned length pair and reports which bounds it refused. kind names the constraint
// in the diagnostics.
func (b *builder) lengthBounds(bd *lenBoundsC, whole location.Span, kind string) (minOut, maxOut *int64, minRefused, maxRefused bool) {
	minV, badMin := b.lengthBound(&bd.MinTok, kind, "minimum")
	maxV, badMax := b.lengthBound(&bd.MaxTok, kind, "maximum")
	if minV != nil && maxV != nil && *minV > *maxV {
		b.reportf(diag.E_INVALID_CONSTRAINT, whole,
			"%s length bounds inverted: min %d > max %d", kind, *minV, *maxV)
	}
	return minV, maxV, badMin, badMax
}

// lengthBound parses one length bound. The grammar admits no negative one, and the check keeps a grammar
// change from making it silent.
func (b *builder) lengthBound(t *lenTok, kind, side string) (*int64, bool) {
	if t.Text == unbounded {
		return nil, false
	}
	span := b.spanOf(t.Pos, t.EndPos)
	v, err := strconv.ParseInt(t.Text, 10, 64)
	if err != nil {
		b.reportf(diag.E_INVALID_CONSTRAINT, span,
			"invalid %s length bound: %v", kind, err)
		return nil, true
	}
	if v < 0 {
		b.reportf(diag.E_INVALID_CONSTRAINT, span,
			"%s %s length cannot be negative: %d", kind, side, v)
		return nil, true
	}
	return &v, false
}

// enumConstraint collects the enum's values, dropping any that has no value, is empty, or repeats an earlier
// one. The two-value minimum counts the values written, since a dropped one has its own diagnostic.
func (b *builder) enumConstraint(c *enuC, span location.Span) *Constraint {
	out := &Constraint{Kind: ConstraintEnum, Span: span}
	seen := make(map[string]bool, len(c.Values))
	for i := range c.Values {
		v := &c.Values[i]
		lit := Literal{Raw: v.Raw, Span: b.spanOf(v.Pos, v.EndPos)}
		text, err := unquote(v.Raw)
		switch {
		case err != nil:
			b.reportUnquote(lit.Span, "invalid enum value", err)
		case text == "":
			b.report(diag.Error, diag.E_INVALID_CONSTRAINT, lit.Span, "enum value cannot be empty")
		case seen[text]:
			b.reportf(diag.E_INVALID_CONSTRAINT, lit.Span, "duplicate enum value %q", text)
		default:
			seen[text] = true
			lit.Text, lit.Kept = text, true
		}
		out.EnumLits = append(out.EnumLits, lit)
	}
	if len(c.Values) < 2 {
		b.reportf(diag.E_INVALID_CONSTRAINT, b.spanOf(c.Pos, c.EndPos),
			"enum must have at least two values (got %d)", len(c.Values))
	}
	return out
}

func (b *builder) patternConstraint(c *patC, span location.Span) *Constraint {
	p := &c.Pattern
	lit := b.patternLiteral(p)
	return &Constraint{Kind: ConstraintPattern, Span: span, PatternLit: lit}
}

// patternLiteral judges a Pattern's literal. It is Kept only when it unquotes, holds no text the source rules
// refuse, and compiles.
func (b *builder) patternLiteral(p *strTok) *Literal {
	lit := &Literal{Raw: p.Raw, Span: b.spanOf(p.Pos, p.EndPos)}
	written, err := unquote(p.Raw)
	refused := errors.Is(err, errRefusedText)
	if err != nil && !refused {
		b.reportUnquote(lit.Span, "invalid pattern", err)
		return lit
	}
	if !utf8.ValidString(p.Raw) {
		// The byte is reported where it stands, and the pattern has no text to compile.
		return lit
	}
	if !refused {
		lit.Text = written
	}
	// regexp reads a NUL and a byte order mark as characters, so a pattern refused for one is still judged.
	re, err := regexp.Compile(written)
	switch {
	case err != nil:
		b.reportf(diag.E_INVALID_CONSTRAINT, lit.Span,
			"invalid regex pattern %q: %v", written, err)
	case !refused:
		lit.Regex, lit.Kept = re, true
	}
	return lit
}

func (b *builder) vectorConstraint(c *vecC, span location.Span) *Constraint {
	out := &Constraint{Kind: ConstraintVector, Span: span}
	dimSpan := b.spanOf(c.Dims.Pos, c.Dims.EndPos)
	out.DimsLit = &IntLit{Text: c.Dims.Text, Span: dimSpan}

	dim, err := strconv.Atoi(c.Dims.Text)
	if err != nil {
		b.reportf(diag.E_INVALID_CONSTRAINT, b.spanOf(c.Pos, c.EndPos),
			"invalid vector dimensions: %v", err)
		return out
	}
	switch {
	case dim < MinVectorDimensions:
		b.reportf(diag.E_INVALID_CONSTRAINT, dimSpan,
			"vector dimensions must be at least %d (got %d)", MinVectorDimensions, dim)
	case dim > MaxVectorDimensions:
		b.reportf(diag.E_INVALID_CONSTRAINT, dimSpan,
			"vector dimensions exceed maximum of %d (got %d)", MaxVectorDimensions, dim)
	default:
		out.VectorDims = &dim
	}
	return out
}

func (b *builder) fltBoundsOf(bd *fltBoundsC) *Bounds {
	return &Bounds{
		Min:  Bound{Text: bd.MinTok.Text, Neg: bd.MinTok.Neg, Span: b.spanOf(bd.MinTok.Pos, bd.MinTok.EndPos)},
		Max:  Bound{Text: bd.MaxTok.Text, Neg: bd.MaxTok.Neg, Span: b.spanOf(bd.MaxTok.Pos, bd.MaxTok.EndPos)},
		Span: b.spanOf(bd.Pos, bd.EndPos),
	}
}

func (b *builder) boundsOf(bd *numBoundsC) *Bounds {
	return &Bounds{
		Min:  Bound{Text: bd.MinTok.Text, Neg: bd.MinTok.Neg, Span: b.spanOf(bd.MinTok.Pos, bd.MinTok.EndPos)},
		Max:  Bound{Text: bd.MaxTok.Text, Neg: bd.MaxTok.Neg, Span: b.spanOf(bd.MaxTok.Pos, bd.MaxTok.EndPos)},
		Span: b.spanOf(bd.Pos, bd.EndPos),
	}
}

func (b *builder) lenBoundsOf(bd *lenBoundsC) *Bounds {
	return &Bounds{
		Min:  Bound{Text: bd.MinTok.Text, Span: b.spanOf(bd.MinTok.Pos, bd.MinTok.EndPos)},
		Max:  Bound{Text: bd.MaxTok.Text, Span: b.spanOf(bd.MaxTok.Pos, bd.MaxTok.EndPos)},
		Span: b.spanOf(bd.Pos, bd.EndPos),
	}
}

// unquoteAt unquotes a literal and returns its value, or no value and the error [reportUnquote] was given.
func (b *builder) unquoteAt(t *strTok, what string) (string, error) {
	text, err := unquote(t.Raw)
	if err != nil {
		b.reportUnquote(b.spanOf(t.Pos, t.EndPos), what, err)
		return "", err
	}
	return text, nil
}

// reportUnquote reports why the literal at span has no value. Text the source rules refuse draws nothing
// here: checkSourceText reports it at its own bytes.
func (b *builder) reportUnquote(span location.Span, what string, err error) {
	switch {
	case errors.Is(err, errRefusedText):
	case errors.Is(err, errUnquoteSyntax):
		b.reportUnparsed(diag.Error, span, fmt.Sprintf("%s: %v", what, err))
	default:
		b.reportf(diag.E_SYNTAX, span, "%s: %v", what, err)
	}
}

// unquotePrefix begins every unquote error. Consumers match the diagnostic text.
const unquotePrefix = "unquote string: "

var (
	errUnquoteSyntax = errors.New(unquotePrefix + "invalid syntax")
	errUnquoteUTF8   = errors.New(unquotePrefix + "the value its escapes write is not valid UTF-8")
	errRefusedText   = errors.New(unquotePrefix + "the literal holds text the source rules refuse")
)

// unquote strips a literal's quotes and resolves the lexer's STRING escapes, where \xHH writes one byte and
// the bytes written must be UTF-8. A literal holding text the source rules refuse is errRefusedText, with the
// bytes as written, unless an escape fault comes first.
func unquote(s string) (string, error) {
	if !isQuoted(s) {
		return s, nil
	}
	body := s[1 : len(s)-1]
	var out strings.Builder
	out.Grow(len(body))
	// escaped holds the offset in out of each byte a \xHH escape wrote: only such a byte can break a
	// character.
	var escaped []int
	for i := 0; i < len(body); {
		c := body[i]
		if c != '\\' {
			out.WriteByte(c)
			i++
			continue
		}
		if i+1 >= len(body) {
			return "", errUnquoteSyntax
		}
		esc := body[i+1]
		i += 2
		switch esc {
		case 'b':
			out.WriteByte('\b')
		case 't':
			out.WriteByte('\t')
		case 'n':
			out.WriteByte('\n')
		case 'f':
			out.WriteByte('\f')
		case 'r':
			out.WriteByte('\r')
		case '0':
			out.WriteByte(0)
		case '"':
			out.WriteByte('"')
		case '\'':
			out.WriteByte('\'')
		case '\\':
			out.WriteByte('\\')
		case 'x':
			if i+2 > len(body) {
				return "", errUnquoteSyntax
			}
			v, err := strconv.ParseUint(body[i:i+2], 16, 8)
			if err != nil {
				return "", errUnquoteSyntax
			}
			escaped = append(escaped, out.Len())
			out.WriteByte(byte(v))
			i += 2
		case 'u':
			if i+4 > len(body) {
				return "", errUnquoteSyntax
			}
			v, err := strconv.ParseUint(body[i:i+4], 16, 16)
			if err != nil {
				return "", errUnquoteSyntax
			}
			r := rune(uint16(v))
			if !utf8.ValidRune(r) {
				return "", errUnquoteSyntax
			}
			out.WriteRune(r)
			i += 4
		default:
			return "", errUnquoteSyntax
		}
	}
	written := out.String()
	if escapeBreaksUTF8(written, escaped) {
		return "", errUnquoteUTF8
	}
	if _, refused := nextTextFault(body, 0); refused {
		return written, errRefusedText
	}
	return written, nil
}

// escapeBreaksUTF8 reports whether one of the bytes at the offsets escaped is no part of a valid character of
// written.
func escapeBreaksUTF8(written string, escaped []int) bool {
	next := 0
	for i := 0; i < len(written) && next < len(escaped); {
		r, size := utf8.DecodeRuneInString(written[i:])
		for next < len(escaped) && escaped[next] < i+size {
			if r == utf8.RuneError && size == 1 {
				return true
			}
			next++
		}
		i += size
	}
	return false
}

// Quote returns s as a double-quoted STRING literal that the parser reads back as s. It holds only characters
// unicode.IsPrint accepts: any other is written as its named escape, as \uXXXX, or above U+FFFF as the \xXX
// bytes of its UTF-8. s must be valid UTF-8.
func Quote(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\b':
			b.WriteString(`\b`)
		case '\t':
			b.WriteString(`\t`)
		case '\n':
			b.WriteString(`\n`)
		case '\f':
			b.WriteString(`\f`)
		case '\r':
			b.WriteString(`\r`)
		case 0:
			b.WriteString(`\0`)
		default:
			switch {
			case unicode.IsPrint(r):
				b.WriteRune(r)
			case r <= 0xFFFF:
				fmt.Fprintf(&b, `\u%04X`, r)
			default:
				for _, c := range []byte(string(r)) {
					fmt.Fprintf(&b, `\x%02X`, c)
				}
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

func isQuoted(s string) bool {
	if len(s) < 2 {
		return false
	}
	return (s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'')
}
