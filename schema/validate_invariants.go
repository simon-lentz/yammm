package schema

import (
	"cmp"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/expr"
	"github.com/simon-lentz/yammm/internal/parse"
)

// staticKind is what the static checker knows an expression evaluates to. The nil literal is the bottom of
// the lattice, and unknown its top.
type staticKind uint8

const (
	kindUnknown    staticKind = iota // no claim of its kind
	kindInstance                     // an instance of one of typs
	kindList                         // a list of elem
	kindScalar                       // a string, a number or a boolean
	kindNil                          // a value that is always nil, the nil literal among them
	kindMemberless                   // a scalar or a list, the check knows not which
)

// scalarKind narrows a scalar to what the operators and builtins distinguish.
type scalarKind uint8

const (
	scalarAny    scalarKind = iota // a scalar of unknown kind
	scalarString                   // a string, or a value rendered as one, a key among them
	scalarNumber                   // a number not known to be a float
	scalarFloat
	scalarBoolean
)

// String names the kind as a diagnostic reads it.
func (k scalarKind) String() string {
	switch k {
	case scalarString:
		return "a string"
	case scalarNumber, scalarFloat:
		return "a number"
	case scalarBoolean:
		return "a boolean"
	case scalarAny:
	}
	return "a scalar"
}

func (k scalarKind) isNumber() bool {
	return k == scalarNumber || k == scalarFloat
}

// staticFacts is what holds of a value on every instance, beside its kind. The zero value claims nothing.
type staticFacts struct {
	constant any // the int64 or the bool the value always is; nil claims none
	nonNil   bool
	empty    bool // an empty list, or nil
}

// and is what holds of a value that is one of two.
func (f staticFacts) and(g staticFacts) staticFacts {
	if f.constant != g.constant {
		f.constant = nil
	}
	f.nonNil = f.nonNil && g.nonNil
	f.empty = f.empty && g.empty
	return f
}

// staticType is what one expression evaluates to. An instance type holds every type the value may be, and a
// member reads through it only when each declares it.
type staticType struct {
	kind           staticKind
	scalar         scalarKind  // kindScalar
	typs           []Type      // kindInstance; in unionTypes' order, no duplicates
	elem           *staticType // kindList, and kindMemberless for the list it may be; nil names no element kind
	viaAssociation bool
	memberless     *staticType // kindUnknown and kindInstance: the join of the alternatives with no members, or nil
	staticFacts
}

// memberlessPart is what t may be that has no members: t itself for a scalar, a list or a memberless value,
// else what a join kept.
func (t staticType) memberlessPart() *staticType {
	switch t.kind {
	case kindScalar, kindList, kindMemberless:
		return &t
	case kindUnknown, kindInstance, kindNil:
	}
	return t.memberless
}

var (
	unknownType = staticType{kind: kindUnknown}
	scalarType  = staticType{kind: kindScalar}
	stringType  = staticType{kind: kindScalar, scalar: scalarString}
	numberType  = staticType{kind: kindScalar, scalar: scalarNumber}
	floatType   = staticType{kind: kindScalar, scalar: scalarFloat}
	boolType    = staticType{kind: kindScalar, scalar: scalarBoolean}
	nilType     = staticType{kind: kindNil, empty: true}
	// unsettledKeyType is an association's key the load cannot tell sole from composite: a string or a list
	// of strings.
	unsettledKeyType = staticType{kind: kindMemberless, viaAssociation: true, elem: &staticType{kind: kindScalar, scalar: scalarString, viaAssociation: true}}
	// emptyListType is the empty list literal, which takes the element of any list it is joined with.
	emptyListType = staticType{kind: kindList, nonNil: true, empty: true}
)

// constantOf is the type of the constant v, an int64 or a bool.
func constantOf(v any) staticType {
	t := numberType
	if _, ok := v.(bool); ok {
		t = boolType
	}
	t.constant, t.nonNil = v, true
	return t
}

// present is t for a value that is never nil.
func (t staticType) present() staticType {
	t.nonNil = true
	return t
}

// orNil is t for a value that may be nil instead, which is no constant.
func (t staticType) orNil() staticType {
	t.nonNil, t.constant = false, nil
	return t
}

// unfolded is t for a value that is no constant.
func (t staticType) unfolded() staticType {
	t.constant = nil
	return t
}

func listOf(elem staticType) staticType {
	e := elem.unfolded()
	return staticType{kind: kindList, elem: &e}
}

func instanceOf(t Type) staticType {
	if t.IsZero() {
		return unknownType
	}
	return staticType{kind: kindInstance, typs: []Type{t}}
}

func (c *completer) typeRef(ty Type) string {
	return c.typeIDRef(ty.ID())
}

// typeIDRef names id for the schema being completed, in the forms [TagForm] writes. It reads what completion
// holds, since the schema's imports and closure are wired after completion.
func (c *completer) typeIDRef(id TypeID) string {
	path := id.SchemaPath()
	if path == c.sourceID {
		return id.Name()
	}
	for _, imp := range c.model.Imports {
		if c.resolvedImports[imp.Alias].sourceID == path {
			return imp.Alias + "." + id.Name()
		}
	}
	if s, ok := c.loaded[path]; ok {
		return s.Name() + "#" + id.Name()
	}
	return id.Name()
}

func (c *completer) typeNames(t staticType) string {
	names := make([]string, len(t.typs))
	for i, ty := range t.typs {
		names[i] = c.typeRef(ty)
	}
	return strings.Join(names, " or ")
}

// unionTypes returns both operands' types, deduplicated and ordered by name, so a union built in either order
// is one value.
func unionTypes(a, b []Type) []Type {
	out := make([]Type, 0, len(a)+len(b))
	out = append(out, a...)
	for _, t := range b {
		if !slices.ContainsFunc(out, func(x Type) bool { return x.ID() == t.ID() }) {
			out = append(out, t)
		}
	}
	slices.SortFunc(out, func(x, y Type) int {
		return cmp.Or(
			cmp.Compare(x.SchemaName(), y.SchemaName()),
			cmp.Compare(x.Name(), y.Name()),
		)
	})
	return out
}

// untyped reports whether the check knows no kind a position can judge t by. A memberless value is a scalar
// or a list, so it may be what any position takes.
func (t staticType) untyped() bool {
	return t.kind == kindUnknown || t.kind == kindMemberless
}

// iterated is the list a collection function reads t as, which is never nil: nil
// iterates as no element. It reports false for a kind that is no list.
func (t staticType) iterated() (staticType, bool) {
	switch t.kind {
	case kindList:
		return t.present(), true
	case kindNil:
		return emptyListType, true
	case kindUnknown, kindMemberless:
		return listOf(unknownType).present(), true
	case kindInstance, kindScalar:
	}
	return unknownType, false
}

func (t staticType) element() staticType {
	if t.kind == kindList && t.elem != nil {
		return *t.elem
	}
	return unknownType
}

// selfVariable is the name the checker and the evaluator both bind to the instance.
const selfVariable = expr.SelfVariable

// staticScope is the lambda bindings in force at one point of the walk.
type staticScope struct {
	vars map[string]staticType
}

func (s *staticScope) child(name string, t staticType) *staticScope {
	vars := make(map[string]staticType, len(s.vars)+1)
	maps.Copy(vars, s.vars)
	vars[name] = t.unfolded()
	return &staticScope{vars: vars}
}

func (s *staticScope) lookupVar(name string) (staticType, bool) {
	t, ok := s.vars[name]
	return t, ok
}

// staticMembers is a type's merged members keyed by their declared names.
type staticMembers map[string]staticType

// keyTypeOf is what an association to target evaluates to. A target that did not resolve or has no key makes
// no claim, since it fails the load with its own issue.
func (c *completer) keyTypeOf(target Type) staticType {
	if target.IsZero() {
		return unknownType
	}
	if c.keyShapeUnsettled(target) {
		return unsettledKeyType
	}
	pks := slices.Collect(target.PrimaryKeys())
	switch len(pks) {
	case 0:
		return unknownType
	case 1:
		k := propertyType(pks[0].Constraint())
		k.viaAssociation = true
		return k
	}
	elem := propertyType(pks[0].Constraint())
	elem.viaAssociation = true
	k := listOf(elem)
	k.viaAssociation = true
	return k
}

// membersOf returns t's member index, built once per type. An invariant runs on an instance whose properties
// passed validation, so a required one is never nil.
func (c *completer) membersOf(t Type) staticMembers {
	if m, ok := c.staticMembers[t]; ok {
		return m
	}
	if c.staticMembers == nil {
		c.staticMembers = make(map[Type]staticMembers)
	}
	m := make(staticMembers, len(t.allProperties)+len(t.allAssociations)+len(t.allCompositions))
	for _, p := range t.allProperties {
		value := propertyType(p.Constraint())
		value.nonNil = p.IsRequired()
		m[p.Name()] = value
	}
	for _, r := range t.allAssociations {
		key := c.keyTypeOf(c.resolveTypeID(r.TargetID()))
		if r.IsMany() {
			key = listOf(key)
		}
		m[r.Name()] = key
	}
	for _, r := range t.allCompositions {
		child := instanceOf(c.resolveTypeID(r.TargetID()))
		if r.IsMany() {
			child = listOf(child)
		}
		m[r.Name()] = child
	}
	c.staticMembers[t] = m
	return m
}

// propertyType is the static type of the value the validator stores for a property. It claims no value is
// present, save an element of a list, where the validator refuses nil.
func propertyType(con Constraint) staticType {
	if con == nil {
		return unknownType
	}
	switch con.Kind() {
	case KindList:
		if lc, ok := con.(ListConstraint); ok {
			list := listOf(propertyType(lc.Element()).present())
			maxLen, bounded := lc.MaxLen()
			list.empty = bounded && maxLen == 0
			return list
		}
		return listOf(scalarType.present())
	case KindVector:
		return listOf(floatType.present())
	case KindAlias:
		if a, ok := con.(AliasConstraint); ok {
			return propertyType(a.Resolved())
		}
		return unknownType
	case KindString, KindEnum, KindPattern, KindTimestamp, KindDate, KindUUID:
		// Temporal and UUID values are canonical text at evaluation time.
		return stringType
	case KindInteger:
		return numberType
	case KindFloat:
		return floatType
	case KindBoolean:
		return boolType
	}
	return unknownType
}

// invariantErrorf reports one defect once per invariant, since two occurrences of one bad name are one
// mistake.
func (c *completer) invariantErrorf(inv Invariant, code diag.Code, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	key := code.String() + "\x00" + msg
	if c.invariantSeen[key] {
		return
	}
	if c.invariantSeen == nil {
		c.invariantSeen = make(map[string]bool)
	}
	c.invariantSeen[key] = true
	c.errorf(inv.Span(), code, "%s", msg)
}

var binaryOps = map[string]bool{
	"+": true, "-": true, "*": true, "/": true, "%": true,
	">": true, ">=": true, "<": true, "<=": true,
	"in": true, "=~": true, "!~": true, "==": true, "!=": true,
	"&&": true, "||": true,
}

// operandKinds is the kind each operator takes at an operand, by the tree's operator name. For a match it is
// the left operand's, and `+`, `in`, `==` and `!=` have rules of their own.
var operandKinds = map[string]expr.ArgKind{
	"-": expr.ArgNumber, "*": expr.ArgNumber, "/": expr.ArgNumber, "-x": expr.ArgNumber,
	"%": expr.ArgInteger, "@": expr.ArgInteger,
	"!": expr.ArgBoolean, "&&": expr.ArgBoolean, "||": expr.ArgBoolean, "?": expr.ArgBoolean,
	"<": expr.ArgOrdered, "<=": expr.ArgOrdered, ">": expr.ArgOrdered, ">=": expr.ArgOrdered,
	"=~": expr.ArgString, "!~": expr.ArgString,
}

// admits reports whether a value of type t can be of kind: the one rule an argument and an operand are judged
// by. A pattern is no value, so [completer.isPattern] judges that kind from the tree.
func admits(kind expr.ArgKind, t staticType) bool {
	open := t.untyped() || (t.kind == kindScalar && t.scalar == scalarAny)
	switch kind {
	case expr.ArgString:
		return open || (t.kind == kindScalar && t.scalar == scalarString)
	case expr.ArgNumber:
		return open || (t.kind == kindScalar && t.scalar.isNumber())
	case expr.ArgInteger:
		return open || (t.kind == kindScalar && t.scalar == scalarNumber)
	case expr.ArgBoolean:
		return open || (t.kind == kindScalar && t.scalar == scalarBoolean)
	case expr.ArgOrdered:
		return orderable(t)
	case expr.ArgOrderedScalar:
		return t.kind != kindList && orderable(t)
	case expr.ArgPattern:
		return false
	case expr.ArgAny:
	}
	return true
}

// orderable reports whether the total order ranks every value t may be, as far as the checker knows t.
func orderable(t staticType) bool {
	switch t.kind {
	case kindInstance:
		return false
	case kindList:
		return orderable(t.element())
	case kindUnknown, kindScalar, kindNil, kindMemberless:
	}
	return true
}

// checkOperand refuses an operand of a kind op refuses. what names the operand as the message reads it, such
// as "its left operand".
func (c *completer) checkOperand(op, what string, t staticType, owner Type, inv Invariant) {
	kind := operandKinds[op]
	if admits(kind, t) {
		return
	}
	name := op
	switch op {
	case "-x":
		name = "unary -"
	case "?":
		name = "a conditional"
	case "@":
		name = "indexing"
	}
	c.invariantErrorf(inv, diag.E_INVALID_INVARIANT,
		"%s takes %s as %s, and it is not one in invariant %q on type %q", name, kind, what, inv.Name(), c.typeRef(owner))
}

// arithmeticType is the kind of number an arithmetic operator yields: a float when either operand is one, as
// the evaluator promotes.
func arithmeticType(l, r staticType) staticType {
	isFloat := func(t staticType) bool { return t.kind == kindScalar && t.scalar == scalarFloat }
	if isFloat(l) || isFloat(r) {
		return floatType.present()
	}
	return numberType.present()
}

// join is the static type of a value that is one of two expressions, and whether the two are disjoint. Every
// position where two expressions meet reads it, so no two of them can disagree.
func join(a, b staticType) (staticType, bool) {
	t, disjoint := joinKinds(a, b)
	t.staticFacts = a.and(b.staticFacts)
	// The parts join only below an unknown or an instance, so the recursion ends.
	if t.kind == kindUnknown || t.kind == kindInstance {
		t.memberless = joinElements(a.memberlessPart(), b.memberlessPart())
	}
	return t, disjoint
}

// joinKinds joins two kinds, in any order and grouping. Nil yields the other side, and unknown yields
// unknown.
func joinKinds(a, b staticType) (staticType, bool) {
	via := a.viaAssociation || b.viaAssociation
	switch {
	case a.kind == kindNil:
		return b, false
	case b.kind == kindNil:
		return a, false
	case a.kind == kindUnknown || b.kind == kindUnknown:
		return unknownType, false
	case a.kind != b.kind && (a.kind == kindInstance || b.kind == kindInstance):
		return unknownType, true
	case a.kind != b.kind || a.kind == kindMemberless:
		disjoint := a.kind != kindMemberless && b.kind != kindMemberless
		return staticType{kind: kindMemberless, viaAssociation: via, elem: joinElements(a.elem, b.elem)}, disjoint
	}
	switch a.kind {
	case kindInstance:
		return staticType{kind: kindInstance, typs: unionTypes(a.typs, b.typs)}, false
	case kindList:
		switch {
		case a.elem == nil:
			return b, false
		case b.elem == nil:
			return a, false
		}
		elem, disjoint := join(*a.elem, *b.elem)
		t := listOf(elem)
		t.viaAssociation = via
		return t, disjoint
	case kindScalar:
		t := staticType{kind: kindScalar, scalar: a.scalar, viaAssociation: via}
		switch {
		case a.scalar == b.scalar:
			return t, false
		case a.scalar == scalarAny || b.scalar == scalarAny:
			t.scalar = scalarAny
			return t, false
		case a.scalar.isNumber() && b.scalar.isNumber():
			t.scalar = scalarNumber
			return t, false
		}
		t.scalar = scalarAny
		return t, true
	case kindUnknown, kindNil, kindMemberless:
	}
	return unknownType, false
}

// joinElements joins what two lists hold, each nil where it names no element.
func joinElements(a, b *staticType) *staticType {
	if a == nil || b == nil {
		return cmp.Or(a, b)
	}
	t := mergeType(*a, *b)
	return &t
}

// mergeType is join for a position that admits disjoint alternatives: a conditional, a list literal,
// concatenation.
func mergeType(a, b staticType) staticType {
	t, _ := join(a, b)
	return t
}

func (c *completer) typeBinary(op string, children []expr.Expression, sc *staticScope, owner Type, inv Invariant) staticType {
	l := c.typeExpr(children[0], sc, owner, inv)
	if op == "=~" || op == "!~" {
		c.checkOperand(op, "its left operand", l, owner, inv)
		if !c.isPattern(children[1]) && !c.hasNoValue(children[1]) {
			c.typeAtPatternPosition(children[1], sc, owner, inv)
			c.invariantErrorf(inv, diag.E_INVALID_INVARIANT,
				"%s takes a pattern literal as its right operand, and it is not one in invariant %q on type %q", op, inv.Name(), c.typeRef(owner))
		}
		return boolType.present()
	}
	r := c.typeExpr(children[1], sc, owner, inv)
	if folded, ok := c.foldIntegers(op, l, r, owner, inv); ok {
		return folded
	}
	switch op {
	case "+":
		return c.typePlus(l, r, owner, inv)
	case "==", "!=":
		return boolType.present()
	case "in":
		// The evaluator answers false for a nil right operand, so nil is admitted.
		if r.kind == kindScalar || r.kind == kindInstance {
			c.invariantErrorf(inv, diag.E_INVALID_INVARIANT,
				"in takes a list as its right operand, and it is not one in invariant %q on type %q", inv.Name(), c.typeRef(owner))
		}
		return boolType.present()
	}
	c.checkOperand(op, "its left operand", l, owner, inv)
	c.checkOperand(op, "its right operand", r, owner, inv)
	switch op {
	case "-", "*", "/":
		return arithmeticType(l, r)
	case "%":
		// A left operand % refuses, or a literal with its own issue, is the one break.
		if d, ok := r.constant.(int64); ok && admits(operandKinds[op], l) && !c.isPattern(children[0]) && !c.hasNoValue(children[0]) {
			_, err := expr.ModInt64(0, d)
			c.refuseFold(err, owner, inv)
		}
		return numberType.present()
	}
	return boolType.present()
}

// foldIntegers folds an operator over two integer constants, and reports whether it did. A fold that errs is
// refused where it is written, whether or not an evaluation reads it.
func (c *completer) foldIntegers(op string, l, r staticType, owner Type, inv Invariant) (staticType, bool) {
	a, aOK := l.constant.(int64)
	b, bOK := r.constant.(int64)
	if !aOK || !bOK {
		return unknownType, false
	}
	var (
		n   int64
		err error
	)
	switch op {
	case "+":
		n, err = expr.AddInt64(a, b)
	case "-":
		n, err = expr.SubInt64(a, b)
	case "*":
		n, err = expr.MulInt64(a, b)
	case "/":
		n, err = expr.DivInt64(a, b)
	case "%":
		n, err = expr.ModInt64(a, b)
	case "==":
		return constantOf(a == b), true
	case "!=":
		return constantOf(a != b), true
	case "<":
		return constantOf(a < b), true
	case "<=":
		return constantOf(a <= b), true
	case ">":
		return constantOf(a > b), true
	case ">=":
		return constantOf(a >= b), true
	default:
		return unknownType, false
	}
	if c.refuseFold(err, owner, inv) {
		return numberType, true
	}
	return constantOf(n), true
}

// refuseFold reports err, the fault an integer operator meets on every evaluation, and whether there was one.
func (c *completer) refuseFold(err error, owner Type, inv Invariant) bool {
	if err == nil {
		return false
	}
	c.invariantErrorf(inv, diag.E_INVALID_INVARIANT,
		"%v in invariant %q on type %q", err, inv.Name(), c.typeRef(owner))
	return true
}

// typeAtPatternPosition types e, written where a pattern literal goes. The position's issue is the break, so
// a pattern literal inside e draws none.
func (c *completer) typeAtPatternPosition(e expr.Expression, sc *staticScope, owner Type, inv Invariant) staticType {
	c.patternPosition++
	defer func() { c.patternPosition-- }()
	return c.typeExpr(e, sc, owner, inv)
}

// hasNoValue reports whether e is a literal with no value, whose own issue is the one break wherever it
// stands.
func (c *completer) hasNoValue(e expr.Expression) bool {
	lit, ok := e.(*expr.Literal)
	if !ok {
		return false
	}
	_, noValue := c.noValue[lit]
	return noValue
}

// isPattern reports whether e is a pattern literal, one with no value among them. A pattern is no value, so a
// position that takes one reads it here and never types it.
func (c *completer) isPattern(e expr.Expression) bool {
	lit, ok := e.(*expr.Literal)
	if !ok {
		return false
	}
	if kind, noValue := c.noValue[lit]; noValue {
		return kind == parse.RegexLiteral
	}
	_, ok = lit.Val.(*regexp.Regexp)
	return ok
}

// typePlus types `+`. A pair that holds an operand of unknown kind is admitted, and its result is unknown.
func (c *completer) typePlus(l, r staticType, owner Type, inv Invariant) staticType {
	refuse := func() staticType {
		c.invariantErrorf(inv, diag.E_INVALID_INVARIANT,
			"+ takes two numbers, two strings or two lists in invariant %q on type %q", inv.Name(), c.typeRef(owner))
		return unknownType
	}
	for _, t := range []staticType{l, r} {
		// An instance and a boolean have no + arm, and the nil literal is an error on every input.
		if t.kind == kindInstance || t.kind == kindNil || (t.kind == kindScalar && t.scalar == scalarBoolean) {
			return refuse()
		}
	}
	if l.untyped() || r.untyped() {
		return unknownType.present()
	}
	if l.kind == kindList && r.kind == kindList {
		// A concatenation is a new list, whatever either operand was read through.
		t := mergeType(l, r).present()
		t.viaAssociation = false
		return t
	}
	if l.kind == kindList || r.kind == kindList {
		return refuse()
	}
	if l.scalar == scalarAny || r.scalar == scalarAny {
		return scalarType.present()
	}
	switch {
	case l.scalar == scalarString && r.scalar == scalarString:
		return stringType.present()
	case l.scalar.isNumber() && r.scalar.isNumber():
		return arithmeticType(l, r)
	}
	return refuse()
}

// validateInvariantExpressions checks own invariants alone. An inherited one was checked when its declaring
// type completed, and a subtype's members are a superset of its ancestor's.
func (c *completer) validateInvariantExpressions() {
	for _, t := range c.schema.types {
		if len(t.invariants) == 0 {
			continue
		}
		// The evaluator's PropertyScopeOf binds self as a variable, so a parameter named self shadows it here
		// too.
		scope := (&staticScope{}).child(selfVariable, instanceOf(t).present())
		for inv := range t.Invariants() {
			c.invariantSeen = nil
			c.checkResult(c.typeExpr(inv.expr, scope, t, inv), t, inv)
		}
	}
}

// checkResult refuses an expression of a known kind that is no boolean. The nil literal stands, because the
// evaluator reads nil as false.
func (c *completer) checkResult(result staticType, owner Type, inv Invariant) {
	var what string
	switch result.kind {
	case kindList:
		what = "a list"
	case kindInstance:
		what = "an instance"
	case kindScalar:
		if result.scalar == scalarAny || result.scalar == scalarBoolean {
			return
		}
		what = result.scalar.String()
	case kindUnknown, kindNil, kindMemberless:
		return
	}
	c.invariantErrorf(inv, diag.E_INVALID_INVARIANT,
		"invariant %q on type %q evaluates to %s, and an invariant evaluates to a boolean", inv.Name(), c.typeRef(owner), what)
}

// typeExpr walks e, reports its defects, and returns what it evaluates to.
func (c *completer) typeExpr(e expr.Expression, sc *staticScope, owner Type, inv Invariant) staticType {
	switch ex := e.(type) {
	case nil:
		return unknownType
	case *expr.Literal:
		if c.isPattern(ex) {
			// A pattern literal with no value has its own issue, the one break.
			if _, noValue := c.noValue[ex]; !noValue && c.patternPosition == 0 {
				c.invariantErrorf(inv, diag.E_INVALID_INVARIANT,
					"a pattern literal stands only on the right of =~ or !~ and as the argument of Match in invariant %q on type %q", inv.Name(), c.typeRef(owner))
			}
			return unknownType
		}
		// A literal with no value has its own issue, so no position judges it.
		if _, ok := c.noValue[ex]; ok {
			return unknownType
		}
		switch ex.Val.(type) {
		case []expr.Expression, []string:
			return unknownType
		case string:
			return stringType.present()
		case int64, bool:
			return constantOf(ex.Val)
		case float64:
			return floatType.present()
		case nil:
			return nilType
		}
		return scalarType
	case expr.Op:
		return unknownType
	case expr.SExpr:
		return c.typeSExpr(ex, sc, owner, inv)
	}
	return unknownType
}

func (c *completer) typeSExpr(sexpr expr.SExpr, sc *staticScope, owner Type, inv Invariant) staticType {
	op := sexpr.Op()
	children := sexpr.Children()

	switch op {
	case "p":
		// A call named p shares this op and holds its operand and call parts.
		if len(children) == 1 {
			return c.typeProperty(children, sc, owner, inv)
		}
	case "$":
		return c.typeVariable(children, sc, owner, inv)
	case ".":
		return c.typeMember(children, sc, owner, inv)
	case "@":
		return c.typeIndexExpr(children, sc, owner, inv)
	case "[]":
		if len(children) == 0 {
			return emptyListType
		}
		elem := c.typeExpr(children[0], sc, owner, inv)
		for _, child := range children[1:] {
			elem = mergeType(elem, c.typeExpr(child, sc, owner, inv))
		}
		return listOf(elem).present()
	case "?":
		c.checkOperand(op, "its condition", c.typeExpr(children[0], sc, owner, inv), owner, inv)
		then := c.typeExpr(children[1], sc, owner, inv)
		otherwise := c.typeExpr(children[2], sc, owner, inv)
		return mergeType(then, otherwise)
	case "-x":
		operand := c.typeExpr(children[0], sc, owner, inv)
		c.checkOperand(op, "its operand", operand, owner, inv)
		if n, ok := operand.constant.(int64); ok {
			negated, err := expr.NegInt64(n)
			if !c.refuseFold(err, owner, inv) {
				return constantOf(negated)
			}
		}
		if operand.kind == kindScalar && operand.scalar.isNumber() {
			return staticType{kind: kindScalar, scalar: operand.scalar}.present()
		}
		return numberType.present()
	case "!":
		c.checkOperand(op, "its operand", c.typeExpr(children[0], sc, owner, inv), owner, inv)
		return boolType.present()
	}

	// A call named in shares that operator's name and holds four parts.
	if binaryOps[op] && len(children) == 2 {
		return c.typeBinary(op, children, sc, owner, inv)
	}

	if spec, ok := expr.LookupBuiltin(op); ok {
		return c.typeCall(spec, children, sc, owner, inv)
	}

	c.invariantErrorf(inv, diag.E_INVALID_INVARIANT,
		"unknown function %q in invariant %q on type %q", op, inv.Name(), c.typeRef(owner))
	c.walkCallParts(children, sc, owner, inv)
	return unknownType
}

// walkCallParts types the operands of a call whose name is unknown, so their own defects are still reported.
func (c *completer) walkCallParts(children []expr.Expression, sc *staticScope, owner Type, inv Invariant) {
	var (
		params []string
		body   expr.Expression
	)
	for i, ch := range children {
		if args, ok := expr.ArgsLiteral(ch); ok {
			for _, a := range args {
				c.typeExpr(a, sc, owner, inv)
			}
			continue
		}
		if p, ok := expr.ParamsLiteral(ch); ok {
			params = p
			continue
		}
		if i == 0 {
			c.typeExpr(ch, sc, owner, inv)
			continue
		}
		if ch != nil {
			body = ch
		}
	}
	c.typeStrayBody(params, body, sc, owner, inv)
}

// typeStrayBody types a body no builtin binds, with each parameter it declares, and each implicit one, of no
// known kind.
func (c *completer) typeStrayBody(params []string, body expr.Expression, sc *staticScope, owner Type, inv Invariant) {
	if body == nil {
		return
	}
	child := sc
	for _, p := range append([]string{"0", "1"}, params...) {
		child = child.child(p, unknownType)
	}
	c.typeExpr(body, child, owner, inv)
}

// typeProperty resolves a bare name as the evaluator's scope does: a lambda variable, else a member of the
// owner. An unknown name is silent on a type whose merged view may lack the member.
func (c *completer) typeProperty(children []expr.Expression, sc *staticScope, owner Type, inv Invariant) staticType {
	name, _ := expr.StringLiteral(children[0])
	if t, found := sc.lookupVar(name); found {
		return t
	}
	if t, found := c.membersOf(owner)[name]; found {
		return t
	}
	if c.relationMiscased(owner, owner, name, inv) || c.chainIncomplete(owner) {
		return unknownType
	}
	c.invariantErrorf(inv, diag.E_UNKNOWN_PROPERTY,
		"unknown property %q in invariant %q on type %q", name, inv.Name(), c.typeRef(owner))
	return unknownType
}

// relationMiscased reports whether name, which names no member of t, spells a relation of t in another
// casing. It reports that read in an invariant on owner.
func (c *completer) relationMiscased(owner, t Type, name string, inv Invariant) bool {
	rel, ok := t.RelationByField(strings.ToLower(name))
	if !ok {
		return false
	}
	c.invariantErrorf(inv, diag.E_INVALID_NAME,
		"relation %s on type %q is read as %q in invariant %q on type %q: a relation is read by its declared name %s",
		rel.Name(), c.typeRef(t), name, inv.Name(), c.typeRef(owner), rel.Name())
	return true
}

// typeVariable resolves a lambda parameter, a member of the owner, or a numeric variable, in the evaluator's
// order. A numeric variable no lambda binds is nil.
func (c *completer) typeVariable(children []expr.Expression, sc *staticScope, owner Type, inv Invariant) staticType {
	name, _ := expr.StringLiteral(children[0])
	if t, found := sc.lookupVar(name); found {
		return t
	}
	if t, found := c.membersOf(owner)[name]; found {
		return t
	}
	if isNumericVar(name) {
		return nilType
	}
	if c.relationMiscased(owner, owner, name, inv) || c.chainIncomplete(owner) {
		return unknownType
	}
	c.invariantErrorf(inv, diag.E_INVALID_INVARIANT,
		"undefined variable $%s in invariant %q on type %q", name, inv.Name(), c.typeRef(owner))
	return unknownType
}

func isNumericVar(name string) bool {
	if name == "" {
		return false
	}
	for _, r := range name {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func (c *completer) typeMember(children []expr.Expression, sc *staticScope, owner Type, inv Invariant) staticType {
	recv := c.typeExpr(children[0], sc, owner, inv)
	name, _ := expr.StringLiteral(children[1])

	memberless := recv.kind != kindUnknown && recv.kind != kindInstance
	switch part := recv.memberlessPart(); {
	case memberless && recv.viaAssociation:
		c.invariantErrorf(inv, diag.E_INVALID_INVARIANT,
			"%q is read through an association in invariant %q on type %q: an association evaluates to the target key, and the target's properties are not in this instance",
			name, inv.Name(), c.typeRef(owner))
	case recv.kind == kindList:
		c.invariantErrorf(inv, diag.E_INVALID_INVARIANT,
			"%q is read from a list in invariant %q on type %q: index or pipe the list first",
			name, inv.Name(), c.typeRef(owner))
	case memberless:
		c.invariantErrorf(inv, diag.E_INVALID_INVARIANT,
			"%q is read from a value that has no members in invariant %q on type %q",
			name, inv.Name(), c.typeRef(owner))
	case part != nil && part.viaAssociation:
		c.invariantErrorf(inv, diag.E_INVALID_INVARIANT,
			"%q is read from a value that may be an association's key in invariant %q on type %q: an association evaluates to the target key, and the target's properties are not in this instance",
			name, inv.Name(), c.typeRef(owner))
	case part != nil:
		c.invariantErrorf(inv, diag.E_INVALID_INVARIANT,
			"%q is read from a value that may be a scalar or a list in invariant %q on type %q",
			name, inv.Name(), c.typeRef(owner))
	case recv.kind == kindInstance:
		return c.typeInstanceMember(recv, name, owner, inv)
	}
	return unknownType
}

// typeInstanceMember resolves name to the join of what each type the receiver may be declares. An alternative
// that lacks it is an error, since the evaluator reads nil there on the input that selects it.
func (c *completer) typeInstanceMember(recv staticType, name string, owner Type, inv Invariant) staticType {
	declared := make([]staticType, 0, len(recv.typs))
	incomplete := false
	for _, ty := range recv.typs {
		t, found := c.membersOf(ty)[name]
		if !found {
			if c.relationMiscased(owner, ty, name, inv) {
				return unknownType
			}
			if c.chainIncomplete(ty) {
				incomplete = true
				continue
			}
			if len(recv.typs) == 1 {
				c.invariantErrorf(inv, diag.E_UNKNOWN_PROPERTY,
					"unknown property %q on type %q in invariant %q on type %q",
					name, c.typeRef(ty), inv.Name(), c.typeRef(owner))
			} else {
				c.invariantErrorf(inv, diag.E_UNKNOWN_PROPERTY,
					"unknown property %q on type %q, one of the types the value may be (%s), in invariant %q on type %q",
					name, c.typeRef(ty), c.typeNames(recv), inv.Name(), c.typeRef(owner))
			}
			return unknownType
		}
		declared = append(declared, t)
	}
	for i, a := range declared {
		for _, b := range declared[i+1:] {
			if _, disjoint := join(a, b); disjoint {
				c.invariantErrorf(inv, diag.E_INVALID_INVARIANT,
					"the types the value may be (%s) declare %q with disjoint kinds in invariant %q on type %q",
					c.typeNames(recv), name, inv.Name(), c.typeRef(owner))
				return unknownType
			}
		}
	}
	if incomplete {
		return unknownType
	}
	member := declared[0]
	for _, t := range declared[1:] {
		member = mergeType(member, t)
	}
	if !recv.nonNil {
		return member.orNil()
	}
	return member
}

// typeIndexExpr resolves receiver[index], which may be nil, as an index out of range is.
func (c *completer) typeIndexExpr(children []expr.Expression, sc *staticScope, owner Type, inv Invariant) staticType {
	recv := c.typeExpr(children[0], sc, owner, inv)
	c.checkOperand("@", "its index", c.typeExpr(children[1], sc, owner, inv), owner, inv)
	if recv.empty && recv.kind != kindNil {
		return nilType
	}
	switch recv.kind {
	case kindList:
		return recv.element().orNil()
	case kindScalar:
		switch recv.scalar {
		case scalarString:
			return stringType
		case scalarNumber, scalarFloat, scalarBoolean:
			c.invariantErrorf(inv, diag.E_INVALID_INVARIANT,
				"%s cannot be indexed in invariant %q on type %q", recv.scalar, inv.Name(), c.typeRef(owner))
			return unknownType
		case scalarAny:
		}
		return scalarType
	case kindInstance:
		if len(recv.typs) == 1 {
			c.invariantErrorf(inv, diag.E_INVALID_INVARIANT,
				"type %q cannot be indexed in invariant %q on type %q", c.typeRef(recv.typs[0]), inv.Name(), c.typeRef(owner))
		} else {
			c.invariantErrorf(inv, diag.E_INVALID_INVARIANT,
				"the types the value may be (%s) cannot be indexed in invariant %q on type %q", c.typeNames(recv), inv.Name(), c.typeRef(owner))
		}
	case kindNil:
		c.invariantErrorf(inv, diag.E_INVALID_INVARIANT,
			"nil cannot be indexed in invariant %q on type %q", inv.Name(), c.typeRef(owner))
	case kindUnknown, kindMemberless:
	}
	return unknownType
}

func (c *completer) typeCall(spec expr.BuiltinSpec, children []expr.Expression, sc *staticScope, owner Type, inv Invariant) staticType {
	recv := unknownType
	if len(children) > 0 {
		recv = c.typeExpr(children[0], sc, owner, inv)
	}

	var (
		args   []expr.Expression
		params []string
		body   expr.Expression
	)
	if len(children) > 1 {
		for _, child := range children[1:] {
			if a, ok := expr.ArgsLiteral(child); ok {
				args = a
				continue
			}
			if p, ok := expr.ParamsLiteral(child); ok {
				params = p
				continue
			}
			if child != nil {
				body = child
			}
		}
	}
	argTypes := make([]staticType, len(args))
	for i, a := range args {
		// checkArgs reads a pattern in the position that takes one.
		if kind, _ := spec.ArgAt(i); kind == expr.ArgPattern {
			if !c.isPattern(a) {
				argTypes[i] = c.typeAtPatternPosition(a, sc, owner, inv)
			}
			continue
		}
		argTypes[i] = c.typeExpr(a, sc, owner, inv)
	}

	// One mistake is one diagnostic: a wrong arity is not also judged on the receiver shape it implies.
	switch {
	case len(args) < spec.MinArgs:
		c.invariantErrorf(inv, diag.E_INVALID_INVARIANT,
			"%s requires at least %d argument(s) in invariant %q on type %q", spec.Name, spec.MinArgs, inv.Name(), c.typeRef(owner))
	case spec.MaxArgs >= 0 && len(args) > spec.MaxArgs:
		c.invariantErrorf(inv, diag.E_INVALID_INVARIANT,
			"%s accepts at most %d argument(s) in invariant %q on type %q", spec.Name, spec.MaxArgs, inv.Name(), c.typeRef(owner))
	default:
		c.checkReceiver(spec, recv, len(args), owner, inv)
		c.checkArgs(spec, args, argTypes, owner, inv)
	}
	// One mistake in the lambda's shape is one diagnostic, so no parameter of its body is judged.
	misshapen := body != nil
	switch {
	case body != nil && !spec.AcceptBody:
		c.invariantErrorf(inv, diag.E_INVALID_INVARIANT,
			"%s does not accept a lambda in invariant %q on type %q", spec.Name, inv.Name(), c.typeRef(owner))
	case body == nil && spec.AcceptBody:
		c.invariantErrorf(inv, diag.E_INVALID_INVARIANT,
			"%s requires a lambda in invariant %q on type %q", spec.Name, inv.Name(), c.typeRef(owner))
	case len(params) > spec.MaxParams:
		c.invariantErrorf(inv, diag.E_INVALID_INVARIANT,
			"%s accepts at most %d lambda parameter(s) in invariant %q on type %q", spec.Name, spec.MaxParams, inv.Name(), c.typeRef(owner))
	case spec.Params == expr.BindAccumulatorElement && paramOr(params, 0, "0") == paramOr(params, 1, "1"):
		// The evaluator binds the element over the accumulator, so the body would read the element for both.
		c.invariantErrorf(inv, diag.E_INVALID_INVARIANT,
			"%s binds $%s twice in invariant %q on type %q", spec.Name, paramOr(params, 0, "0"), inv.Name(), c.typeRef(owner))
	default:
		misshapen = false
	}
	if misshapen {
		c.typeStrayBody(params, body, sc, owner, inv)
		body = nil
	}

	bodyType := unknownType
	if body != nil {
		child := sc
		switch spec.Params {
		case expr.BindElement:
			child = sc.child(paramOr(params, 0, "0"), recv.element())
		case expr.BindReceiver:
			child = sc.child(paramOr(params, 0, "0"), recv)
		case expr.BindPresentReceiver:
			// The body does not run on a receiver that is always nil.
			bound := recv
			if recv.kind == kindNil {
				bound = unknownType
			}
			child = sc.child(paramOr(params, 0, "0"), bound.present())
		case expr.BindAccumulatorElement:
			child = sc.child(paramOr(params, 0, "0"), unknownType).child(paramOr(params, 1, "1"), recv.element())
		case expr.BindNone:
		}
		bodyType = c.typeExpr(body, child, owner, inv)
		if !admits(spec.Body, bodyType) {
			c.invariantErrorf(inv, diag.E_INVALID_INVARIANT,
				"%s takes %s as its body, and it is not one in invariant %q on type %q", spec.Name, spec.Body, inv.Name(), c.typeRef(owner))
		}
	}

	switch spec.Result {
	case expr.ResultNumber:
		return numberType.present()
	case expr.ResultReceiverNumber:
		if recv.kind == kindScalar && recv.scalar == scalarFloat {
			return floatType.present()
		}
		return numberType.present()
	case expr.ResultString:
		return stringType.present()
	case expr.ResultBoolean:
		return boolType.present()
	case expr.ResultReceiver, expr.ResultFiltered, expr.ResultCompacted, expr.ResultFlattened:
		return collected(spec.Result, recv, bodyType)
	case expr.ResultElement:
		if recv.empty {
			return nilType
		}
		return recv.element().orNil()
	case expr.ResultBodyList:
		if recv.empty {
			return emptyListType
		}
		return listOf(bodyType).present()
	case expr.ResultBody:
		return bodyType
	case expr.ResultPresentBody:
		switch {
		case recv.kind == kindNil:
			return nilType
		case recv.nonNil:
			return bodyType
		}
		return bodyType.orNil()
	case expr.ResultList:
		return listOf(stringType.present()).present()
	case expr.ResultElementOrArg:
		if len(args) == 0 {
			return recv.element()
		}
		return rankedResult(spec, recv, argTypes[0])
	case expr.ResultReceiverOrArg:
		if len(argTypes) == 0 {
			return unknownType
		}
		return c.typeGuard(spec, "a fallback", append([]staticType{recv}, argTypes...), owner, inv)
	case expr.ResultReceiverOrBody:
		if body == nil {
			return unknownType
		}
		return c.typeGuard(spec, "a body", []staticType{recv, bodyType}, owner, inv)
	case expr.ResultReduced:
		// With no element the builtin runs no body and answers the seed.
		if recv.empty && len(argTypes) > 0 {
			return argTypes[0]
		}
	}
	return unknownType
}

// collected types the list a collection function builds from its receiver's elements. It is empty where the
// receiver is, and keeps its element's kind there.
func collected(result expr.BuiltinResult, recv, body staticType) staticType {
	list, ok := recv.iterated()
	if !ok {
		return unknownType
	}
	if list.elem == nil {
		return list
	}
	elem := *list.elem
	switch result {
	case expr.ResultFiltered:
		if body.constant == false {
			list.empty = true
		}
	case expr.ResultCompacted:
		if elem.kind == kindNil {
			return emptyListType
		}
		elem = elem.present()
		list.elem = &elem
	case expr.ResultFlattened:
		list.empty = list.empty || (elem.empty && elem.nonNil)
		inner, ok := flattened(elem)
		if !ok {
			return emptyListType
		}
		list.elem = &inner
	}
	return list
}

// flattened types what one element of a list leaves when the list is flattened. It reports false for the
// empty list literal, which leaves nothing.
func flattened(elem staticType) (staticType, bool) {
	inner := elem
	switch elem.kind {
	case kindUnknown:
		// A list among its alternatives leaves its elements, and a scalar leaves itself.
		if elem.memberless == nil {
			return unknownType, true
		}
		part, ok := flattened(*elem.memberless)
		if !ok {
			return unknownType, true
		}
		return mergeType(unknownType, part), true
	case kindMemberless:
		inner = staticType{kind: kindScalar, viaAssociation: elem.viaAssociation}.present()
		if elem.elem != nil {
			inner = mergeType(inner, *elem.elem)
		}
	case kindList:
		if elem.elem == nil {
			return nilType, !elem.nonNil
		}
		inner = *elem.elem
	case kindInstance, kindScalar, kindNil:
	}
	if !elem.nonNil {
		inner = inner.orNil()
	}
	return inner, true
}

// typeGuard types a nil guard as the join of every alternative it can yield. Every pair is compared, so the
// order the alternatives are written in does not decide the verdict.
func (c *completer) typeGuard(spec expr.BuiltinSpec, what string, alts []staticType, owner Type, inv Invariant) staticType {
	for i, a := range alts {
		for _, b := range alts[i+1:] {
			if _, disjoint := join(a, b); disjoint {
				c.invariantErrorf(inv, diag.E_INVALID_INVARIANT,
					"%s takes %s of its receiver's kind in invariant %q on type %q", spec.Name, what, inv.Name(), c.typeRef(owner))
				return unknownType
			}
		}
	}
	return firstPresent(alts)
}

// firstPresent types the first of alts that is not nil, or nil when none is. None after one that is never nil
// is read.
func firstPresent(alts []staticType) staticType {
	t := nilType
	for _, alt := range alts {
		if t.kind == kindNil {
			t = alt
		} else {
			t = mergeType(t, alt)
		}
		if alt.nonNil {
			return t.present()
		}
	}
	return t
}

// scalarRank places a scalar subkind in the total order internal/value.Order implements. Any other type
// reports false.
func scalarRank(t staticType) (int, bool) {
	if t.kind != kindScalar {
		return 0, false
	}
	switch t.scalar {
	case scalarBoolean:
		return 1, true
	case scalarNumber, scalarFloat:
		return 2, true
	case scalarString:
		return 3, true
	case scalarAny:
	}
	return 0, false
}

// rankedResult types Min or Max with an argument by the total order, which ranks nil lowest. Min yields nil
// when either side is absent, and Max yields the lower side when the higher is absent.
func rankedResult(spec expr.BuiltinSpec, recv, arg staticType) staticType {
	isMin := spec.Name == "Min"
	recv, arg = recv.unfolded(), arg.unfolded()
	if isMin && (recv.kind == kindNil || arg.kind == kindNil) {
		return nilType
	}
	recvRank, recvOK := scalarRank(recv)
	argRank, argOK := scalarRank(arg)
	if !isMin || !recvOK || !argOK || recvRank == argRank {
		t := mergeType(recv, arg)
		if !isMin {
			t.nonNil = recv.nonNil || arg.nonNil
		}
		return t
	}
	lower := recv
	if recvRank > argRank {
		lower = arg
	}
	if !recv.nonNil || !arg.nonNil {
		return lower.orNil()
	}
	return lower
}

// paramOr returns the i-th declared parameter name, or the implicit numeric variable the evaluator binds.
func paramOr(params []string, i int, implicit string) string {
	if i < len(params) {
		return params[i]
	}
	return implicit
}

// checkArgs refuses an argument of a kind the builtin refuses, by the rule [admits] states.
func (c *completer) checkArgs(spec expr.BuiltinSpec, args []expr.Expression, argTypes []staticType, owner Type, inv Invariant) {
	for i, at := range argTypes {
		kind, ok := spec.ArgAt(i)
		if !ok {
			return
		}
		if admits(kind, at) || (kind == expr.ArgPattern && (c.isPattern(args[i]) || c.hasNoValue(args[i]))) {
			continue
		}
		c.invariantErrorf(inv, diag.E_INVALID_INVARIANT,
			"%s takes %s as its argument, and argument %d is not one in invariant %q on type %q",
			spec.Name, kind, i+1, inv.Name(), c.typeRef(owner))
	}
}

// checkReceiver refuses a receiver the builtin refuses, by the catalogue's [expr.ReceiverKind]. It admits
// what it does not know, and refuses nil only where the builtin errors on it.
func (c *completer) checkReceiver(spec expr.BuiltinSpec, recv staticType, nargs int, owner Type, inv Invariant) {
	refuse := func(what string) {
		c.invariantErrorf(inv, diag.E_INVALID_INVARIANT,
			"%s takes %s, and its receiver is not one in invariant %q on type %q", spec.Name, what, inv.Name(), c.typeRef(owner))
	}
	isNil := recv.kind == kindNil
	open := recv.untyped() || isNil
	isList := recv.kind == kindList
	scalarOf := func(t staticType, is func(scalarKind) bool) bool {
		if t.untyped() || t.kind == kindNil || (t.kind == kindScalar && t.scalar == scalarAny) {
			return true
		}
		return t.kind == kindScalar && is(t.scalar)
	}
	isString := func(k scalarKind) bool { return k == scalarString }
	elem := recv.element()
	switch spec.Receiver {
	case expr.RecvAny:
	case expr.RecvList:
		if !open && !isList {
			refuse("a list")
		}
	case expr.RecvSeededList:
		switch {
		case nargs == 0 && recv.empty:
			refuse("a list that holds an element")
		case !open && !isList:
			refuse("a list")
		}
	case expr.RecvOrderedList:
		switch {
		case open:
		case !isList:
			refuse("a list")
		case !orderable(elem):
			refuse("a list of values the total order ranks")
		}
	case expr.RecvStringList:
		switch {
		case open:
		case !isList:
			refuse("a list")
		case !scalarOf(elem, isString):
			refuse("a list of strings")
		}
	case expr.RecvNumericList:
		switch {
		case open:
		case !isList:
			refuse("a list")
		case !scalarOf(elem, scalarKind.isNumber):
			refuse("a list of numbers")
		}
	case expr.RecvOrdered:
		if !orderable(recv) {
			refuse("a value the total order ranks")
		}
	case expr.RecvString:
		if isNil || !scalarOf(recv, isString) {
			refuse("a string")
		}
	case expr.RecvNumeric:
		if isNil || !scalarOf(recv, scalarKind.isNumber) {
			refuse("a number")
		}
	case expr.RecvSized:
		if !open && !isList && recv.kind != kindInstance && !scalarOf(recv, isString) {
			refuse("a string, a list or a map")
		}
	case expr.RecvListOrArg:
		switch {
		case nargs == 0 && recv.empty:
			refuse("a list that holds an element")
		case open:
		case nargs == 0 && !isList:
			refuse("a list")
		case nargs == 0 && !orderable(elem):
			refuse("a list of values the total order ranks")
		case nargs > 0 && recv.kind == kindInstance:
			c.invariantErrorf(inv, diag.E_INVALID_INVARIANT,
				"%s ranks its receiver against its argument, and an instance cannot be ordered in invariant %q on type %q", spec.Name, inv.Name(), c.typeRef(owner))
		case nargs > 0 && isList:
			c.invariantErrorf(inv, diag.E_INVALID_INVARIANT,
				"%s takes a scalar when it has an argument, and its receiver is a list in invariant %q on type %q", spec.Name, inv.Name(), c.typeRef(owner))
		}
	}
}
