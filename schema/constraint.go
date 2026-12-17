package schema

import (
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/simon-lentz/yammm/internal/parse"
)

// ConstraintKind identifies the kind of constraint. The zero ConstraintKind names no kind.
type ConstraintKind uint8

const (
	KindString ConstraintKind = iota + 1
	KindInteger
	KindFloat
	KindBoolean
	KindTimestamp
	KindDate
	KindUUID
	KindEnum
	KindPattern
	KindVector
	KindList
	KindAlias // a reference to a DataType
)

func (k ConstraintKind) String() string {
	//exhaustive:enforce
	switch k {
	case KindString:
		return "String"
	case KindInteger:
		return "Integer"
	case KindFloat:
		return "Float"
	case KindBoolean:
		return "Boolean"
	case KindTimestamp:
		return "Timestamp"
	case KindDate:
		return "Date"
	case KindUUID:
		return "UUID"
	case KindEnum:
		return "Enum"
	case KindPattern:
		return "Pattern"
	case KindVector:
		return "Vector"
	case KindList:
		return "List"
	case KindAlias:
		return "Alias"
	default:
		return fmt.Sprintf("ConstraintKind(%d)", k)
	}
}

// Constraint is a type constraint on a property value. It is immutable.
type Constraint interface {
	Kind() ConstraintKind

	String() string

	// equal compares structurally, each alias as its resolved constraint.
	equal(other Constraint) bool

	// narrowsTo reports whether child is a valid narrowing of this (parent) constraint, by SPEC's Constraint
	// Narrowing table.
	narrowsTo(child Constraint) bool

	// isResolved reports whether every datatype reference in the constraint resolved to a constraint.
	isResolved() bool

	// constraint closes the interface to other packages.
	constraint()
}

// StringConstraint constrains string values with optional min/max length, counted in runes. The load drops a
// bound at its domain's edge, a minimum of 0 or a maximum of MaxInt64.
type StringConstraint struct {
	minLen int64
	maxLen int64
	hasMin bool
	hasMax bool
	refusal
}

func newStringConstraint() StringConstraint {
	return StringConstraint{}
}

func stringMinLen(lo int64) StringConstraint {
	return StringConstraint{minLen: lo, hasMin: true}
}

func stringMaxLen(hi int64) StringConstraint {
	return StringConstraint{maxLen: hi, hasMax: true}
}

func stringLenBetween(lo, hi int64) StringConstraint {
	return StringConstraint{minLen: lo, maxLen: hi, hasMin: true, hasMax: true}
}

func (StringConstraint) Kind() ConstraintKind { return KindString }
func (StringConstraint) constraint()          {}

func (c StringConstraint) MinLen() (int64, bool) { return c.minLen, c.hasMin }
func (c StringConstraint) MaxLen() (int64, bool) { return c.maxLen, c.hasMax }

func (c StringConstraint) String() string {
	if !c.hasMin && !c.hasMax {
		return "String"
	}
	minStr := "_"
	maxStr := "_"
	if c.hasMin {
		minStr = strconv.FormatInt(c.minLen, 10)
	}
	if c.hasMax {
		maxStr = strconv.FormatInt(c.maxLen, 10)
	}
	return "String[" + minStr + ", " + maxStr + "]"
}

func (c StringConstraint) equal(other Constraint) bool {
	o, ok := ResolveAlias(other).(StringConstraint)
	return ok && c == o
}

func (c StringConstraint) narrowsTo(child Constraint) bool {
	o, ok := ResolveAlias(child).(StringConstraint)
	if !ok {
		return false
	}
	if c.hasMin && (!o.hasMin || o.minLen < c.minLen) {
		return false
	}
	if c.hasMax && (!o.hasMax || o.maxLen > c.maxLen) {
		return false
	}
	return true
}

func (StringConstraint) isResolved() bool { return true }

// IntegerConstraint constrains integer values with optional min/max bounds. The load drops a bound at its
// domain's edge, a minimum of MinInt64 or a maximum of MaxInt64.
type IntegerConstraint struct {
	min    int64
	max    int64
	hasMin bool
	hasMax bool
	refusal
}

func newIntegerConstraint() IntegerConstraint {
	return IntegerConstraint{}
}

func integerMin(lo int64) IntegerConstraint {
	return IntegerConstraint{min: lo, hasMin: true}
}

func integerMax(hi int64) IntegerConstraint {
	return IntegerConstraint{max: hi, hasMax: true}
}

func integerBetween(lo, hi int64) IntegerConstraint {
	return IntegerConstraint{min: lo, max: hi, hasMin: true, hasMax: true}
}

func (IntegerConstraint) Kind() ConstraintKind { return KindInteger }
func (IntegerConstraint) constraint()          {}

func (c IntegerConstraint) Min() (int64, bool) { return c.min, c.hasMin }
func (c IntegerConstraint) Max() (int64, bool) { return c.max, c.hasMax }

func (c IntegerConstraint) String() string {
	if !c.hasMin && !c.hasMax {
		return "Integer"
	}
	minStr := "_"
	maxStr := "_"
	if c.hasMin {
		minStr = strconv.FormatInt(c.min, 10)
	}
	if c.hasMax {
		maxStr = strconv.FormatInt(c.max, 10)
	}
	return "Integer[" + minStr + ", " + maxStr + "]"
}

func (c IntegerConstraint) equal(other Constraint) bool {
	o, ok := ResolveAlias(other).(IntegerConstraint)
	return ok && c == o
}

func (c IntegerConstraint) narrowsTo(child Constraint) bool {
	o, ok := ResolveAlias(child).(IntegerConstraint)
	if !ok {
		return false
	}
	if c.hasMin && (!o.hasMin || o.min < c.min) {
		return false
	}
	if c.hasMax && (!o.hasMax || o.max > c.max) {
		return false
	}
	return true
}

func (IntegerConstraint) isResolved() bool { return true }

// FloatConstraint constrains float values with optional min/max bounds. The load drops a bound at its
// domain's edge, a minimum of -MaxFloat64 or a maximum of MaxFloat64, and reads -0 as 0.
type FloatConstraint struct {
	min    float64
	max    float64
	hasMin bool
	hasMax bool
	refusal
}

func newFloatConstraint() FloatConstraint {
	return FloatConstraint{}
}

func floatMin(lo float64) FloatConstraint {
	return FloatConstraint{min: lo, hasMin: true}
}

func floatMax(hi float64) FloatConstraint {
	return FloatConstraint{max: hi, hasMax: true}
}

func floatBetween(lo, hi float64) FloatConstraint {
	return FloatConstraint{min: lo, max: hi, hasMin: true, hasMax: true}
}

func (FloatConstraint) Kind() ConstraintKind { return KindFloat }
func (FloatConstraint) constraint()          {}

func (c FloatConstraint) Min() (float64, bool) { return c.min, c.hasMin }
func (c FloatConstraint) Max() (float64, bool) { return c.max, c.hasMax }

func (c FloatConstraint) String() string {
	if !c.hasMin && !c.hasMax {
		return "Float"
	}
	minStr := "_"
	maxStr := "_"
	if c.hasMin {
		minStr = strconv.FormatFloat(c.min, 'f', -1, 64)
	}
	if c.hasMax {
		maxStr = strconv.FormatFloat(c.max, 'f', -1, 64)
	}
	return "Float[" + minStr + ", " + maxStr + "]"
}

func (c FloatConstraint) equal(other Constraint) bool {
	o, ok := ResolveAlias(other).(FloatConstraint)
	return ok && c == o
}

func (c FloatConstraint) narrowsTo(child Constraint) bool {
	o, ok := ResolveAlias(child).(FloatConstraint)
	if !ok {
		return false
	}
	if c.hasMin && (!o.hasMin || o.min < c.min) {
		return false
	}
	if c.hasMax && (!o.hasMax || o.max > c.max) {
		return false
	}
	return true
}

func (FloatConstraint) isResolved() bool { return true }

// BooleanConstraint constrains boolean values.
type BooleanConstraint struct{}

func newBooleanConstraint() BooleanConstraint {
	return BooleanConstraint{}
}

func (BooleanConstraint) Kind() ConstraintKind { return KindBoolean }
func (BooleanConstraint) constraint()          {}
func (BooleanConstraint) String() string       { return "Boolean" }

func (c BooleanConstraint) equal(other Constraint) bool {
	_, ok := ResolveAlias(other).(BooleanConstraint)
	return ok
}

func (c BooleanConstraint) narrowsTo(child Constraint) bool { return c.equal(child) }

func (BooleanConstraint) isResolved() bool { return true }

// TimestampConstraint constrains timestamp values.
type TimestampConstraint struct{}

func newTimestampConstraint() TimestampConstraint {
	return TimestampConstraint{}
}

func (TimestampConstraint) Kind() ConstraintKind { return KindTimestamp }
func (TimestampConstraint) constraint()          {}

func (TimestampConstraint) String() string { return "Timestamp" }

func (TimestampConstraint) equal(other Constraint) bool {
	_, ok := ResolveAlias(other).(TimestampConstraint)
	return ok
}

func (c TimestampConstraint) narrowsTo(child Constraint) bool { return c.equal(child) }

func (TimestampConstraint) isResolved() bool { return true }

// DateConstraint constrains date values.
type DateConstraint struct{}

func newDateConstraint() DateConstraint {
	return DateConstraint{}
}

func (DateConstraint) Kind() ConstraintKind { return KindDate }
func (DateConstraint) constraint()          {}
func (DateConstraint) String() string       { return "Date" }

func (c DateConstraint) equal(other Constraint) bool {
	_, ok := ResolveAlias(other).(DateConstraint)
	return ok
}

func (c DateConstraint) narrowsTo(child Constraint) bool { return c.equal(child) }

func (DateConstraint) isResolved() bool { return true }

// UUIDConstraint constrains UUID values.
type UUIDConstraint struct{}

func newUUIDConstraint() UUIDConstraint {
	return UUIDConstraint{}
}

func (UUIDConstraint) Kind() ConstraintKind { return KindUUID }
func (UUIDConstraint) constraint()          {}
func (UUIDConstraint) String() string       { return "UUID" }

func (c UUIDConstraint) equal(other Constraint) bool {
	_, ok := ResolveAlias(other).(UUIDConstraint)
	return ok
}

func (c UUIDConstraint) narrowsTo(child Constraint) bool { return c.equal(child) }

func (UUIDConstraint) isResolved() bool { return true }

// EnumConstraint constrains string values to a fixed set of allowed values.
type EnumConstraint struct {
	values []string
	// lost counts the values the parser refused, which values does not hold.
	lost int
}

// parsedEnumConstraint takes the slice as its own. internal/parse kept values non-empty, distinct and valid
// UTF-8.
func parsedEnumConstraint(values []string, lost int) EnumConstraint {
	return EnumConstraint{values: values, lost: lost}
}

func (EnumConstraint) Kind() ConstraintKind { return KindEnum }
func (EnumConstraint) constraint()          {}

// Values returns a copy of the allowed enum values.
func (c EnumConstraint) Values() []string {
	return slices.Clone(c.values)
}

func (c EnumConstraint) String() string {
	quoted := make([]string, len(c.values))
	for i, v := range c.values {
		quoted[i] = parse.Quote(v)
	}
	return fmt.Sprintf("Enum[%s]", strings.Join(quoted, ", "))
}

func (c EnumConstraint) equal(other Constraint) bool {
	o, ok := ResolveAlias(other).(EnumConstraint)
	if !ok || len(c.values) != len(o.values) || c.lost != o.lost {
		return false
	}
	// The order of the values does not matter.
	set := make(map[string]struct{}, len(c.values))
	for _, v := range c.values {
		set[v] = struct{}{}
	}
	for _, v := range o.values {
		if _, exists := set[v]; !exists {
			return false
		}
	}
	return true
}

func (c EnumConstraint) narrowsTo(child Constraint) bool {
	o, ok := ResolveAlias(child).(EnumConstraint)
	if !ok {
		return false
	}
	parentSet := make(map[string]struct{}, len(c.values))
	for _, v := range c.values {
		parentSet[v] = struct{}{}
	}
	for _, v := range o.values {
		if _, exists := parentSet[v]; !exists {
			return false
		}
	}
	return true
}

func (EnumConstraint) isResolved() bool { return true }

// PatternConstraint constrains string values to those its one regex pattern matches. The pattern matches
// anywhere in the value unless it is anchored. The zero PatternConstraint holds no pattern, and
// [CheckConstraint] refuses it.
type PatternConstraint struct {
	pattern  string
	compiled *regexp.Regexp // nil when the constraint holds no pattern
}

// parsedPatternConstraint keeps compiled, which is nil when internal/parse refused the source's pattern.
func parsedPatternConstraint(compiled *regexp.Regexp) PatternConstraint {
	if compiled == nil {
		return PatternConstraint{}
	}
	return PatternConstraint{pattern: compiled.String(), compiled: compiled}
}

func (PatternConstraint) Kind() ConstraintKind { return KindPattern }
func (PatternConstraint) constraint()          {}

// Pattern returns the regex pattern's source text, or "" when the constraint holds no pattern.
func (c PatternConstraint) Pattern() string { return c.pattern }

func (c PatternConstraint) String() string {
	if c.compiled == nil {
		return "Pattern[]"
	}
	return "Pattern[" + parse.Quote(c.pattern) + "]"
}

func (c PatternConstraint) equal(other Constraint) bool {
	o, ok := ResolveAlias(other).(PatternConstraint)
	return ok && (c.compiled == nil) == (o.compiled == nil) && c.pattern == o.pattern
}

func (c PatternConstraint) narrowsTo(child Constraint) bool { return c.equal(child) }

func (PatternConstraint) isResolved() bool { return true }

// VectorConstraint constrains vector values to a fixed dimension.
type VectorConstraint struct {
	dimension int
	// refused reports that the parser refused the dimension, so dimension is 0 and not known.
	refused bool
}

func newVectorConstraint(dimension int) VectorConstraint {
	return VectorConstraint{dimension: dimension}
}

func (VectorConstraint) Kind() ConstraintKind { return KindVector }
func (VectorConstraint) constraint()          {}

func (c VectorConstraint) Dimension() int { return c.dimension }

func (c VectorConstraint) String() string {
	return fmt.Sprintf("Vector[%d]", c.dimension)
}

func (c VectorConstraint) equal(other Constraint) bool {
	o, ok := ResolveAlias(other).(VectorConstraint)
	return ok && c == o
}

func (c VectorConstraint) narrowsTo(child Constraint) bool { return c.equal(child) }

func (VectorConstraint) isResolved() bool { return true }

// ListConstraint constrains list values with an element type and optional min/max length. The load drops a
// bound at its domain's edge, a minimum of 0 or a maximum of MaxInt64.
type ListConstraint struct {
	element Constraint
	minLen  int64
	maxLen  int64
	hasMin  bool
	hasMax  bool
	refusal
}

func newListConstraint(element Constraint) ListConstraint {
	return ListConstraint{element: held(element)}
}

func listMinLen(element Constraint, lo int64) ListConstraint {
	return ListConstraint{element: held(element), minLen: lo, hasMin: true}
}

func listMaxLen(element Constraint, hi int64) ListConstraint {
	return ListConstraint{element: held(element), maxLen: hi, hasMax: true}
}

func listLenBetween(element Constraint, lo, hi int64) ListConstraint {
	return ListConstraint{element: held(element), minLen: lo, maxLen: hi, hasMin: true, hasMax: true}
}

func (ListConstraint) Kind() ConstraintKind { return KindList }
func (ListConstraint) constraint()          {}

func (c ListConstraint) Element() Constraint { return c.element }

func (c ListConstraint) MinLen() (int64, bool) { return c.minLen, c.hasMin }

func (c ListConstraint) MaxLen() (int64, bool) { return c.maxLen, c.hasMax }

// String renders a List nested n deep in time and space linear in n.
func (c ListConstraint) String() string {
	var sb strings.Builder
	lists := []ListConstraint{c}
	for {
		inner, ok := lists[len(lists)-1].element.(ListConstraint)
		if !ok {
			break
		}
		lists = append(lists, inner)
	}
	for range lists {
		sb.WriteString("List<")
	}
	if elem := lists[len(lists)-1].element; elem != nil {
		sb.WriteString(elem.String())
	}
	for _, l := range slices.Backward(lists) {
		l.writeBounds(&sb)
	}
	return sb.String()
}

func (c ListConstraint) writeBounds(sb *strings.Builder) {
	sb.WriteString(">")
	if !c.hasMin && !c.hasMax {
		return
	}
	var num [20]byte
	sb.WriteString("[")
	if c.hasMin {
		sb.Write(strconv.AppendInt(num[:0], c.minLen, 10))
	} else {
		sb.WriteString("_")
	}
	sb.WriteString(", ")
	if c.hasMax {
		sb.Write(strconv.AppendInt(num[:0], c.maxLen, 10))
	} else {
		sb.WriteString("_")
	}
	sb.WriteString("]")
}

func (c ListConstraint) equal(other Constraint) bool {
	o, ok := ResolveAlias(other).(ListConstraint)
	if !ok {
		return false
	}
	if c.hasMin != o.hasMin || c.hasMax != o.hasMax || c.minLen != o.minLen || c.maxLen != o.maxLen || c.refusal != o.refusal {
		return false
	}
	if c.element == nil || o.element == nil {
		return c.element == nil && o.element == nil
	}
	return c.element.equal(o.element)
}

func (c ListConstraint) narrowsTo(child Constraint) bool {
	o, ok := ResolveAlias(child).(ListConstraint)
	if !ok {
		return false
	}
	// A List with no element judges nothing, so it narrows to nothing.
	if c.element == nil || o.element == nil || !c.element.narrowsTo(o.element) {
		return false
	}
	return c.lengthNarrows(o)
}

func (c ListConstraint) lengthNarrows(child ListConstraint) bool {
	if c.hasMin && (!child.hasMin || child.minLen < c.minLen) {
		return false
	}
	return !c.hasMax || (child.hasMax && child.maxLen <= c.maxLen)
}

func (c ListConstraint) isResolved() bool {
	return c.element != nil && c.element.isResolved()
}

// verdict is a judgment between two definitions that an unknown part can leave open.
type verdict uint8

const (
	// undecided: a part not known, or an argument the parser refused, decides the judgment.
	undecided verdict = iota
	holds
	fails
)

// shapeRulesOut reports whether child cannot narrow parent for its kind or its List length bounds, at any
// List depth. A part not known rules nothing out.
func shapeRulesOut(parent, child Constraint) bool {
	parent, child = ResolveAlias(parent), ResolveAlias(child)
	if !known(parent) || !known(child) {
		return false
	}
	if parent.Kind() != child.Kind() {
		return true
	}
	pl, parentList := parent.(ListConstraint)
	cl, childList := child.(ListConstraint)
	if !parentList || !childList {
		return false
	}
	return cl.lengths().outside(pl.lengths()) || shapeRulesOut(pl.element, cl.element)
}

// shapesDisjoint reports whether no constraint can narrow both a and b. An argument the parser refused
// decides nothing.
func shapesDisjoint(a, b Constraint) bool {
	a, b = ResolveAlias(a), ResolveAlias(b)
	if !known(a) || !known(b) {
		return false
	}
	if a.Kind() != b.Kind() {
		return true
	}
	x, aList := a.(ListConstraint)
	y, bList := b.(ListConstraint)
	if aList && bList {
		return x.lengths().apart(y.lengths()) || shapesDisjoint(x.element, y.element)
	}
	return eachArgument(a, b, argumentTest{
		bounds[int64].apart, bounds[float64].apart, EnumConstraint.apart, VectorConstraint.apart,
	})
}

// argumentsRuleOut reports whether child cannot narrow parent by the arguments both kept, whatever an
// argument the parser refused resolves to.
func argumentsRuleOut(parent, child Constraint) bool {
	return eachArgument(child, parent, argumentTest{
		bounds[int64].outside, bounds[float64].outside, EnumConstraint.outside, VectorConstraint.apart,
	})
}

// argumentsDiffer reports whether a and b differ in an argument both kept, so no restored argument makes them
// equal.
func argumentsDiffer(a, b Constraint) bool {
	return eachArgument(a, b, argumentTest{
		bounds[int64].differs, bounds[float64].differs, EnumConstraint.differs, VectorConstraint.apart,
	})
}

// refused reports whether the parser refused an argument c's source wrote, at any List depth or in a datatype
// c names.
func refused(c Constraint) bool {
	switch x := ResolveAlias(c).(type) {
	case StringConstraint:
		return x.any()
	case IntegerConstraint:
		return x.any()
	case FloatConstraint:
		return x.any()
	case EnumConstraint:
		return x.lost > 0
	case PatternConstraint:
		return x.compiled == nil
	case VectorConstraint:
		return x.refused
	case ListConstraint:
		return x.any() || refused(x.element)
	}
	return false
}

// argumentTest is a judgement of two arguments at one place, one function for each kind of argument.
type argumentTest struct {
	ints    func(x, y bounds[int64]) bool
	floats  func(x, y bounds[float64]) bool
	enums   func(x, y EnumConstraint) bool
	vectors func(x, y VectorConstraint) bool
}

// eachArgument reports whether t holds for an argument of a and the argument of b at the same place, at any
// List depth.
func eachArgument(a, b Constraint, t argumentTest) bool {
	a, b = ResolveAlias(a), ResolveAlias(b)
	switch x := a.(type) {
	case StringConstraint:
		y, ok := b.(StringConstraint)
		return ok && t.ints(x.lengths(), y.lengths())
	case IntegerConstraint:
		y, ok := b.(IntegerConstraint)
		return ok && t.ints(x.values(), y.values())
	case FloatConstraint:
		y, ok := b.(FloatConstraint)
		return ok && t.floats(x.values(), y.values())
	case EnumConstraint:
		y, ok := b.(EnumConstraint)
		return ok && t.enums(x, y)
	case VectorConstraint:
		y, ok := b.(VectorConstraint)
		return ok && t.vectors(x, y)
	case ListConstraint:
		y, ok := b.(ListConstraint)
		return ok && (t.ints(x.lengths(), y.lengths()) || eachArgument(x.element, y.element, t))
	}
	return false
}

// refusal marks the ends of a range whose bound the parser refused. The range holds no bound there, and the
// bound is not known.
type refusal struct {
	minRefused, maxRefused bool
}

func (r refusal) any() bool { return r.minRefused || r.maxRefused }

// bounds is the range of values or lengths one constraint admits.
type bounds[T int64 | float64] struct {
	lo, hi       T
	hasLo, hasHi bool
	refusal
}

// empty reports an inverted range, which is reported already and decides no verdict.
func (r bounds[T]) empty() bool { return r.hasLo && r.hasHi && r.hi < r.lo }

// apart reports whether no value lies in both ranges. A refused end reads as unbounded.
func (r bounds[T]) apart(o bounds[T]) bool {
	if r.empty() || o.empty() {
		return false
	}
	return r.hasHi && o.hasLo && r.hi < o.lo || o.hasHi && r.hasLo && o.hi < r.lo
}

// outside reports whether r cannot lie inside p whatever a refused bound resolves to.
func (r bounds[T]) outside(p bounds[T]) bool {
	if r.empty() || p.empty() {
		return false
	}
	below := !r.minRefused && !p.minRefused && p.hasLo && (!r.hasLo || r.lo < p.lo)
	above := !r.maxRefused && !p.maxRefused && p.hasHi && (!r.hasHi || r.hi > p.hi)
	return below || above || r.apart(p)
}

// differs reports whether r and o differ at an end neither refused.
func (r bounds[T]) differs(o bounds[T]) bool {
	if r.empty() || o.empty() {
		return false
	}
	lo := !r.minRefused && !o.minRefused && (r.hasLo != o.hasLo || r.hasLo && r.lo != o.lo)
	hi := !r.maxRefused && !o.maxRefused && (r.hasHi != o.hasHi || r.hasHi && r.hi != o.hi)
	return lo || hi
}

func (c StringConstraint) lengths() bounds[int64] {
	return bounds[int64]{c.minLen, c.maxLen, c.hasMin, c.hasMax, c.refusal}
}

func (c IntegerConstraint) values() bounds[int64] {
	return bounds[int64]{c.min, c.max, c.hasMin, c.hasMax, c.refusal}
}

func (c FloatConstraint) values() bounds[float64] {
	return bounds[float64]{c.min, c.max, c.hasMin, c.hasMax, c.refusal}
}

func (c ListConstraint) lengths() bounds[int64] {
	return bounds[int64]{c.minLen, c.maxLen, c.hasMin, c.hasMax, c.refusal}
}

// outside reports whether c cannot narrow o whatever the values the parser refused resolve to. A value c lost
// only widens c.
func (c EnumConstraint) outside(o EnumConstraint) bool { return c.missing(o) > o.lost }

// differs reports whether no restored values make c and o one set.
func (c EnumConstraint) differs(o EnumConstraint) bool { return c.outside(o) || o.outside(c) }

// apart reports whether c and o share no value, when neither lost one.
func (c EnumConstraint) apart(o EnumConstraint) bool {
	return c.lost == 0 && o.lost == 0 && c.missing(o) == len(c.values)
}

// missing counts the values of c that o does not hold.
func (c EnumConstraint) missing(o EnumConstraint) int {
	n := 0
	for _, v := range c.values {
		if !slices.Contains(o.values, v) {
			n++
		}
	}
	return n
}

func (c VectorConstraint) apart(o VectorConstraint) bool {
	return !c.refused && !o.refused && c.dimension != o.dimension
}

// known reports whether c, a constraint [ResolveAlias] returned, has a kind.
func known(c Constraint) bool {
	_, open := c.(AliasConstraint)
	return c != nil && !open
}

// AliasConstraint is a reference to a named DataType. [ResolveAlias] returns the constraint it stands for.
type AliasConstraint struct {
	dataTypeName string
	resolved     Constraint
}

func newAliasConstraint(dataTypeName string, resolved Constraint) AliasConstraint {
	return AliasConstraint{dataTypeName: dataTypeName, resolved: held(resolved)}
}

// held returns c, or nil for a nil pointer, whose methods would panic.
func held(c Constraint) Constraint {
	if v := reflect.ValueOf(c); v.Kind() == reflect.Pointer && v.IsNil() {
		return nil
	}
	return c
}

func (AliasConstraint) Kind() ConstraintKind { return KindAlias }
func (AliasConstraint) constraint()          {}

func (c AliasConstraint) DataTypeName() string { return c.dataTypeName }

func (c AliasConstraint) Resolved() Constraint { return c.resolved }

func (c AliasConstraint) String() string {
	return c.dataTypeName
}

// equal compares the terminal constraints the chains resolve to. Two chains that resolve to none are equal
// only when they name one datatype, which keeps equal reflexive for inheritance merging.
func (c AliasConstraint) equal(other Constraint) bool {
	if _, undecidable := ResolveAlias(c).(AliasConstraint); undecidable {
		o, ok := other.(AliasConstraint)
		if !ok {
			return false
		}
		if _, alsoUndecidable := ResolveAlias(o).(AliasConstraint); !alsoUndecidable {
			return false
		}
		return c.dataTypeName == o.dataTypeName
	}
	return ResolveAlias(c).equal(other)
}

func (c AliasConstraint) narrowsTo(child Constraint) bool {
	if c.resolved == nil {
		return false
	}
	term := ResolveAlias(c.resolved)
	if _, ok := term.(AliasConstraint); ok {
		return false // cycle or unresolved alias chain
	}
	return term.narrowsTo(child)
}

func (c AliasConstraint) isResolved() bool {
	if c.resolved == nil {
		return false
	}
	term := ResolveAlias(c.resolved)
	if _, ok := term.(AliasConstraint); ok {
		return false // cycle or unresolved alias chain
	}
	return term.isResolved()
}

// ResolveAlias returns the terminal constraint of an alias chain, and any other constraint unchanged. For a
// chain that is cyclic or ends unresolved it returns an [AliasConstraint].
func ResolveAlias(c Constraint) Constraint {
	ac, ok := c.(AliasConstraint)
	if !ok || ac.resolved == nil {
		return c
	}

	seen := map[string]struct{}{ac.dataTypeName: {}}
	c = ac.resolved

	for {
		next, ok := c.(AliasConstraint)
		if !ok || next.resolved == nil {
			return c
		}
		if _, dup := seen[next.dataTypeName]; dup {
			return c
		}
		seen[next.dataTypeName] = struct{}{}
		c = next.resolved
	}
}

// CheckConstraint returns why c cannot judge a value, or nil when it can. It refuses nil, the zero value of a
// kind that needs an argument, and a Go type this package does not construct, such as a pointer to a
// constraint, at any List depth. It also refuses a DataType reference that resolves to another reference
// alone or to no constraint.
func CheckConstraint(c Constraint) error {
	if c == nil {
		return errors.New("schema: no constraint")
	}
	if fault, found := constraintFault(c); found {
		return fmt.Errorf("schema: %s", fault)
	}
	// constraintFault judged every List level, so only the innermost element is left to resolve. Judging each
	// level again costs the depth squared.
	for {
		list, isList := c.(ListConstraint)
		if !isList {
			break
		}
		c = list.Element()
	}
	held, isAlias := c.(AliasConstraint)
	if !isAlias {
		return nil
	}
	if inner, isAlias := held.resolved.(AliasConstraint); isAlias {
		return fmt.Errorf("schema: datatype %q resolves to datatype %q alone; a datatype declares a built-in type or a List", held.DataTypeName(), inner.DataTypeName())
	}
	terminal := ResolveAlias(c)
	if open, isOpen := terminal.(AliasConstraint); isOpen {
		return fmt.Errorf("schema: datatype %q resolves to no constraint", open.DataTypeName())
	}
	return CheckConstraint(terminal)
}

// constraintFault describes the first fault of c, or of a List element at any depth.
func constraintFault(c Constraint) (string, bool) {
	switch c := c.(type) {
	case BooleanConstraint, TimestampConstraint, DateConstraint, UUIDConstraint,
		IntegerConstraint, FloatConstraint, StringConstraint:
		// Each value of these kinds is one the DSL states.
	case AliasConstraint:
		if c.dataTypeName == "" {
			return fmt.Sprintf("datatype reference %q is not one a .yammm source can write; a reference is a datatype name, or an import alias, a dot and a datatype name", c.dataTypeName), true
		}
	case ListConstraint:
		if c.Element() == nil {
			return "list has no element constraint", true
		}
		return constraintFault(c.Element())
	case EnumConstraint:
		if n := len(c.values); n < 2 {
			return fmt.Sprintf("enum must have at least two values (got %d)", n), true
		}
	case PatternConstraint:
		if c.compiled == nil {
			return "pattern constraint needs a pattern", true
		}
	case VectorConstraint:
		if d := c.Dimension(); d < parse.MinVectorDimensions || d > parse.MaxVectorDimensions {
			return fmt.Sprintf("vector dimensions must be between %d and %d (got %d)",
				parse.MinVectorDimensions, parse.MaxVectorDimensions, d), true
		}
	default:
		return fmt.Sprintf("a constraint of Go type %T is none this package constructs", c), true
	}
	return "", false
}
