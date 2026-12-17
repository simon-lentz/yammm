package parse

import (
	"fmt"

	"github.com/alecthomas/participle/v2"
	"github.com/alecthomas/participle/v2/lexer"

	"github.com/simon-lentz/yammm/internal/expr"
)

// Every negative lookahead stays outside its capture group. participle's (?! ...) is zero-width, and the
// placement keeps a version that changes that from capturing the lookahead unnoticed.

// ucWordNode and lcWordNode capture one word token with its exact extent. A lexer.Token field would take the
// raw stream's token, elided white space included.
type ucWordNode struct {
	Pos    lexer.Position
	EndPos lexer.Position
	Value  string `parser:"@UC_WORD"`
}

type lcWordNode struct {
	Pos    lexer.Position
	EndPos lexer.Position
	Value  string `parser:"@LC_WORD"`
}

type schemaHeadNode struct {
	Pos    lexer.Position
	EndPos lexer.Position
	Name   strTok `parser:"'schema' @@"`
}

type importNode struct {
	Pos    lexer.Position
	EndPos lexer.Position
	Path   strTok       `parser:"'import' @@"`
	Alias  *anyNameNode `parser:"('as' @@)?"`
}

// anyNameNode is a word in a position that admits either case and refuses every reserved spelling: an import
// alias or a relation name.
type anyNameNode struct {
	Pos    lexer.Position
	EndPos lexer.Position
	LC     *string `parser:"  (?! 'schema' | 'type' | 'datatype' | 'required' | 'primary' | 'extends' | 'includes' | 'abstract' | 'one' | 'many' | 'import' | 'as' | 'part' | 'in' | 'nil' | 'true' | 'false') @LC_WORD"`
	UC     *string `parser:"| (?! 'Integer' | 'Float' | 'Boolean' | 'String' | 'Enum' | 'Pattern' | 'Timestamp' | 'Date' | 'UUID' | 'Vector' | 'List') @UC_WORD"`
}

type dtDeclNode struct {
	Pos    lexer.Position
	EndPos lexer.Position
	Name   ucWordNode  `parser:"'type' (?! 'Integer' | 'Float' | 'Boolean' | 'String' | 'Enum' | 'Pattern' | 'Timestamp' | 'Date' | 'UUID' | 'Vector' | 'List') @@"`
	C      builtinNode `parser:"'=' @@"`
}

type typeHeadNode struct {
	Pos      lexer.Position
	EndPos   lexer.Position
	Abstract bool         `parser:"( @'abstract'"`
	Part     bool         `parser:"| @'part' )?"`
	Name     ucWordNode   `parser:"'type' (?! 'Integer' | 'Float' | 'Boolean' | 'String' | 'Enum' | 'Pattern' | 'Timestamp' | 'Date' | 'UUID' | 'Vector' | 'List') @@"`
	Extends  *extendsNode `parser:"@@?"`
	Open     bool         `parser:"@'{'"`
}

type extendsNode struct {
	Refs []typeRefNode `parser:"'extends' @@ (',' @@)* ','?"`
}

type typeRefNode struct {
	Pos    lexer.Position
	EndPos lexer.Position
	Qual   *string    `parser:"(((?! 'schema' | 'type' | 'datatype' | 'required' | 'primary' | 'extends' | 'includes' | 'abstract' | 'one' | 'many' | 'import' | 'as' | 'part' | 'in' | 'nil' | 'true' | 'false') @LC_WORD | (?! 'Integer' | 'Float' | 'Boolean' | 'String' | 'Enum' | 'Pattern' | 'Timestamp' | 'Date' | 'UUID' | 'Vector' | 'List') @UC_WORD) '.')?"`
	Name   ucWordNode `parser:"(?! 'Integer' | 'Float' | 'Boolean' | 'String' | 'Enum' | 'Pattern' | 'Timestamp' | 'Date' | 'UUID' | 'Vector' | 'List') @@"`
}

type memberNode struct {
	Inv   *invNode     `parser:"  @@"`
	TAnn  *typeAnnNode `parser:"| @@"`
	Assoc *assocNode   `parser:"| @@"`
	Comp  *compNode    `parser:"| @@"`
	Prop  *propNode    `parser:"| @@"`
}

// assocNode and compNode are two nodes because only an association takes a body.
type assocNode struct {
	Pos    lexer.Position
	EndPos lexer.Position
	Name   anyNameNode  `parser:"'-->' @@"`
	Mult   *multNode    `parser:"@@?"`
	Target typeRefNode  `parser:"@@"`
	Body   *relBodyNode `parser:"@@?"`
}

type compNode struct {
	Pos    lexer.Position
	EndPos lexer.Position
	Name   anyNameNode `parser:"'*->' @@"`
	Mult   *multNode   `parser:"@@?"`
	Target typeRefNode `parser:"@@"`
}

type multNode struct {
	Pos    lexer.Position
	EndPos lexer.Position
	Head   string  `parser:"'(' ( @('_' | 'one')"`
	Tail   *string `parser:"(':' @('one' | 'many'))?"`
	Many   bool    `parser:"| @'many' ) ')'"`
}

type relBodyNode struct {
	Pos    lexer.Position
	EndPos lexer.Position
	Props  []relPropNode `parser:"'{' @@* '}'"`
}

// relPropNode is one edge property. It admits 'required' and nothing else — no
// primary key, no trailing annotations.
type relPropNode struct {
	Pos      lexer.Position
	EndPos   lexer.Position
	Name     lcWordNode     `parser:"(?! 'as' | 'part' | 'in' | 'nil' | 'true' | 'false') @@"`
	Type     constraintNode `parser:"@@"`
	Required bool           `parser:"( @'required' (?! UC_WORD | LC_WORD '.') )?"`
}

type invNode struct {
	Pos    lexer.Position
	EndPos lexer.Position
	Msg    strTok      `parser:"'!' @@"`
	Expr   exprCapture `parser:"@@"`
}

type typeAnnNode struct {
	Pos    lexer.Position
	EndPos lexer.Position
	Name   lcWordNode `parser:"'@@' (?! 'as' | 'part' | 'in' | 'nil' | 'true' | 'false') @@"`
	Args   *argsNode  `parser:"@@?"`
}

// propNode's modifier alternatives carry a two-token lookahead, since a trailing 'primary' or 'required' can
// be the next property's name.
type propNode struct {
	Pos      lexer.Position
	EndPos   lexer.Position
	Name     lcWordNode     `parser:"(?! 'as' | 'part' | 'in' | 'nil' | 'true' | 'false') @@"`
	Type     constraintNode `parser:"@@"`
	Primary  bool           `parser:"( @'primary' (?! UC_WORD | LC_WORD '.')"`
	Required bool           `parser:"| @'required' (?! UC_WORD | LC_WORD '.') )?"`
	Anns     []annNode      `parser:"@@*"`
}

type annNode struct {
	Pos    lexer.Position
	EndPos lexer.Position
	Name   lcWordNode `parser:"'@' (?! 'as' | 'part' | 'in' | 'nil' | 'true' | 'false') @@"`
	Args   *argsNode  `parser:"@@?"`
}

type argsNode struct {
	Pos    lexer.Position
	EndPos lexer.Position
	Args   []argNode `parser:"'(' @@ (',' @@)* ','? ')'"`
}

type argNode struct {
	Pos    lexer.Position
	EndPos lexer.Position
	Ident  *string `parser:"(?! 'as' | 'part' | 'in' | 'nil' | 'true' | 'false') @LC_WORD"`
	UC     *string `parser:"| (?! 'Integer' | 'Float' | 'Boolean' | 'String' | 'Enum' | 'Pattern' | 'Timestamp' | 'Date' | 'UUID' | 'Vector' | 'List') @UC_WORD"`
	Lit    *string `parser:"| @(STRING | FLOAT | INTEGER | REGEXP | 'true' | 'false')"`
}

// constraintNode is a built-in type or an alias. A datatype's target is a builtinNode, since an alias may not
// alias another alias.
type constraintNode struct {
	Pos    lexer.Position
	EndPos lexer.Position
	B      *builtinNode `parser:"  @@"`
	Ali    *aliasC      `parser:"| @@"`
}

type builtinNode struct {
	Pos    lexer.Position
	EndPos lexer.Position
	Int    *intC  `parser:"  @@"`
	Flt    *fltC  `parser:"| @@"`
	Boo    *booC  `parser:"| @@"`
	Str    *strC  `parser:"| @@"`
	Enu    *enuC  `parser:"| @@"`
	Pat    *patC  `parser:"| @@"`
	Tim    *timC  `parser:"| @@"`
	Dat    *datC  `parser:"| @@"`
	UUID   *uuidC `parser:"| @@"`
	Vec    *vecC  `parser:"| @@"`
	Lst    *lstC  `parser:"| @@"`
}

type intC struct {
	Pos    lexer.Position
	EndPos lexer.Position
	Kw     bool        `parser:"@'Integer'"`
	Bounds *numBoundsC `parser:"@@?"`
}

type fltC struct {
	Pos    lexer.Position
	EndPos lexer.Position
	Kw     bool        `parser:"@'Float'"`
	Bounds *fltBoundsC `parser:"@@?"`
}

type numBoundsC struct {
	Pos    lexer.Position
	EndPos lexer.Position
	MinTok boundTok `parser:"'[' @@"`
	MaxTok boundTok `parser:"',' @@ ']'"`
}

// fltBoundsC differs from numBoundsC in admitting FLOAT, so Integer[1.5, 3] is a syntax error as every other
// malformed bound is.
type fltBoundsC struct {
	Pos    lexer.Position
	EndPos lexer.Position
	MinTok fltBoundTok `parser:"'[' @@"`
	MaxTok fltBoundTok `parser:"',' @@ ']'"`
}

type boundTok struct {
	Pos    lexer.Position
	EndPos lexer.Position
	Neg    bool   `parser:"@'-'?"`
	Text   string `parser:"@('_' | INTEGER)"`
}

type fltBoundTok struct {
	Pos    lexer.Position
	EndPos lexer.Position
	Neg    bool   `parser:"@'-'?"`
	Text   string `parser:"@('_' | INTEGER | FLOAT)"`
}

type booC struct {
	Pos    lexer.Position
	EndPos lexer.Position
	Kw     bool `parser:"@'Boolean'"`
}

type strC struct {
	Pos    lexer.Position
	EndPos lexer.Position
	Kw     bool        `parser:"@'String'"`
	Bounds *lenBoundsC `parser:"@@?"`
}

// lenBoundsC is the unsigned length bound pair.
type lenBoundsC struct {
	Pos    lexer.Position
	EndPos lexer.Position
	MinTok lenTok `parser:"'[' @@"`
	MaxTok lenTok `parser:"',' @@ ']'"`
}

type lenTok struct {
	Pos    lexer.Position
	EndPos lexer.Position
	Text   string `parser:"@('_' | INTEGER)"`
}

type enuC struct {
	Pos    lexer.Position
	EndPos lexer.Position
	Kw     bool `parser:"@'Enum'"`
	// An empty list parses, so the two-value check reports its rule instead of a punctuation complaint.
	Values []strTok `parser:"'[' (@@ (',' @@)* ','?)? ']'"`
}

type patC struct {
	Pos     lexer.Position
	EndPos  lexer.Position
	Kw      bool   `parser:"@'Pattern'"`
	Pattern strTok `parser:"'[' @@ ']'"`
}

// strTok is one STRING token with its own extent, so a diagnostic can anchor on the value.
type strTok struct {
	Pos    lexer.Position
	EndPos lexer.Position
	Raw    string `parser:"@STRING"`
}

type timC struct {
	Pos    lexer.Position
	EndPos lexer.Position
	Kw     bool `parser:"@'Timestamp'"`
}

type datC struct {
	Pos    lexer.Position
	EndPos lexer.Position
	Kw     bool `parser:"@'Date'"`
}

type uuidC struct {
	Pos    lexer.Position
	EndPos lexer.Position
	Kw     bool `parser:"@'UUID'"`
}

type vecC struct {
	Pos    lexer.Position
	EndPos lexer.Position
	Kw     bool   `parser:"@'Vector'"`
	Dims   intTok `parser:"'[' @@ ']'"`
}

type intTok struct {
	Pos    lexer.Position
	EndPos lexer.Position
	Text   string `parser:"@INTEGER"`
}

type lstC struct {
	Pos    lexer.Position
	EndPos lexer.Position
	Kw     bool            `parser:"@'List' '<'"`
	Level  listLevel       `parser:"@@"`
	Elem   *constraintNode `parser:"@@ '>'"`
	Bounds *lenBoundsC     `parser:"@@?"`
}

type aliasC struct {
	Pos    lexer.Position
	EndPos lexer.Position
	Qual   *string    `parser:"(((?! 'schema' | 'type' | 'datatype' | 'required' | 'primary' | 'extends' | 'includes' | 'abstract' | 'one' | 'many' | 'import' | 'as' | 'part' | 'in' | 'nil' | 'true' | 'false') @LC_WORD | (?! 'Integer' | 'Float' | 'Boolean' | 'String' | 'Enum' | 'Pattern' | 'Timestamp' | 'Date' | 'UUID' | 'Vector' | 'List') @UC_WORD) '.')?"`
	Name   ucWordNode `parser:"(?! 'Integer' | 'Float' | 'Boolean' | 'String' | 'Enum' | 'Pattern' | 'Timestamp' | 'Date' | 'UUID' | 'Vector' | 'List') @@"`
}

// exprCapture is the interface ParseTypeWith is registered for. exprResult implements it.
type exprCapture interface{ exprCapture() }

type exprResult struct {
	E          expr.Expression
	Text       string
	Diags      []exprDiag
	Start, End int
	// NoValue holds each literal in E that has no value, where E holds a nil literal the source did not
	// write.
	NoValue []NoValueLiteral
}

func (exprResult) exprCapture() {}

type parsers struct {
	def        *definition
	tok        tokenTypes
	names      map[lexer.TokenType]string
	elide      []lexer.TokenType
	schemaHead *participle.Parser[schemaHeadNode]
	imp        *participle.Parser[importNode]
	dtDecl     *participle.Parser[dtDeclNode]
	typeHead   *participle.Parser[typeHeadNode]
	member     *participle.Parser[memberNode]
}

// mustParsers returns the shared parser set, building it on first use. It panics on a defect in this
// package's rule table or struct tags, which no input causes.
func mustParsers() *parsers {
	lexerOnce.Do(buildParsers)
	if sharedErr != nil {
		panic("parse: " + sharedErr.Error())
	}
	return shared
}

// elidedTokens names the kinds the grammar never sees. participle reads its elide set off the PeekingLexer,
// so the Elide option and the types handed to that lexer both derive from this list.
var elidedTokens = []string{"WS", "SL_COMMENT", "DOC_COMMENT"}

func buildParsers() {
	def, err := newDefinition(rules)
	if err != nil {
		sharedErr = err
		return
	}
	syms := def.Symbols()
	tok, err := resolveTokens(syms)
	if err != nil {
		sharedErr = err
		return
	}
	elide := make([]lexer.TokenType, 0, len(elidedTokens))
	for _, name := range elidedTokens {
		tt, ok := syms[name]
		if !ok {
			sharedErr = fmt.Errorf("elided token %q is not in the rule table", name)
			return
		}
		elide = append(elide, tt)
	}
	built := &parsers{
		def:   def,
		tok:   tok,
		names: tokenNames(syms),
		elide: elide,
	}
	exprOpt := participle.ParseTypeWith(func(lx *lexer.PeekingLexer) (exprCapture, error) {
		var diags []exprDiag
		p := newExprParser(lx, &diags, tok)
		start := lx.Peek().Pos.Offset
		first := lx.MakeCheckpoint()
		e, _, err := p.parse(0)
		if err != nil {
			if p.deep != nil {
				lx.LoadCheckpoint(first)
				p.deep.reach, p.deep.ends = skipExpression(lx, tok)
			}
			return nil, err
		}
		return exprResult{E: e, Text: p.text.String(), Diags: diags, Start: start, End: p.lastEnd, NoValue: p.noValue}, nil
	})
	listOpt := participle.ParseTypeWith(func(lx *lexer.PeekingLexer) (listLevel, error) {
		return checkListLevel(lx, tok)
	})
	opts := []participle.Option{
		participle.Lexer(def),
		participle.Elide(elidedTokens...),
		exprOpt,
		listOpt,
		participle.UseLookahead(2),
	}
	if built.schemaHead, err = participle.Build[schemaHeadNode](opts...); err != nil {
		sharedErr = fmt.Errorf("build schema-header parser: %w", err)
		return
	}
	if built.imp, err = participle.Build[importNode](opts...); err != nil {
		sharedErr = fmt.Errorf("build import parser: %w", err)
		return
	}
	if built.dtDecl, err = participle.Build[dtDeclNode](opts...); err != nil {
		sharedErr = fmt.Errorf("build datatype parser: %w", err)
		return
	}
	if built.typeHead, err = participle.Build[typeHeadNode](opts...); err != nil {
		sharedErr = fmt.Errorf("build type-header parser: %w", err)
		return
	}
	if built.member, err = participle.Build[memberNode](opts...); err != nil {
		sharedErr = fmt.Errorf("build member parser: %w", err)
		return
	}
	shared = built
}
