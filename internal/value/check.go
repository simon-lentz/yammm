package value

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/schema"
)

// CheckErrorKind tells a type error from a constraint violation.
type CheckErrorKind uint8

const (
	// KindTypeMismatch is a value of the wrong Go type.
	KindTypeMismatch CheckErrorKind = iota
	// KindConstraintFail is a value of the right type that breaks the constraint.
	KindConstraintFail
)

// CheckError is a value's refusal, with the kind that selects its diagnostic code.
type CheckError struct {
	Kind CheckErrorKind
	Msg  string
}

func (e *CheckError) Error() string { return e.Msg }

func typeMismatch(format string, args ...any) *CheckError {
	return &CheckError{Kind: KindTypeMismatch, Msg: fmt.Sprintf(format, args...)}
}

func notASlice(kind string, val any) *CheckError {
	return typeMismatch("expected a slice for %s, got %T", kind, val)
}

func constraintFail(format string, args ...any) *CheckError {
	return &CheckError{Kind: KindConstraintFail, Msg: fmt.Sprintf(format, args...)}
}

// textOf reads val as the text of a kind held as a string; want names what the kind accepts. A string that is
// not valid UTF-8 is a type mismatch, before any rule of the kind reads its bytes.
func textOf(val any, want string) (string, *CheckError) {
	s, ok := GetString(val)
	if !ok {
		return "", typeMismatch("expected %s, got %T", want, val)
	}
	if !utf8.ValidString(s) {
		return "", typeMismatch("expected %s, got a string that is not valid UTF-8: %s", want, diagnostic.QuoteValue(s))
	}
	return s, nil
}

// floatText renders a refused float in encoding/json's digits with a float indicator: 5.0, never 5. A float32
// in val keeps its 32-bit width, and norm is val as [Classify] reads it.
func floatText(val, norm any) string {
	f, _ := Scalar(val)
	switch f.(type) {
	case float32, float64:
	default:
		f, _ = GetFloat64(norm)
	}
	b, err := json.Marshal(f)
	if err != nil {
		g, _ := GetFloat64(f)
		return strconv.FormatFloat(g, 'g', -1, 64)
	}
	if !bytes.ContainsAny(b, ".eE") {
		b = append(b, '.', '0')
	}
	return string(b)
}

// as returns c as the Go type its Kind names.
func as[T schema.Constraint](c schema.Constraint) T {
	return c.(T) //nolint:errcheck // a Kind has one Go type, and Constraint is closed outside schema
}

// Check reports whether val conforms to c: nil if it does, or the [*CheckError] that describes the violation.
// A value that holds none ([Absent]) conforms: the required check is the caller's.
func Check(val any, c schema.Constraint) error {
	if refused := check(val, c); refused != nil {
		return refused
	}
	return nil
}

func check(val any, c schema.Constraint) *CheckError {
	if Absent(val) {
		return nil
	}

	c = schema.ResolveAlias(c)
	//exhaustive:enforce
	switch c.Kind() {
	case schema.ConstraintString:
		return checkString(val, as[schema.StringConstraint](c))
	case schema.ConstraintInteger:
		return checkInteger(val, as[schema.IntegerConstraint](c))
	case schema.ConstraintFloat:
		return checkFloat(val, as[schema.FloatConstraint](c))
	case schema.ConstraintBoolean:
		return checkBoolean(val)
	case schema.ConstraintTimestamp:
		return checkTimestamp(val)
	case schema.ConstraintDate:
		return checkDate(val)
	case schema.ConstraintUUID:
		return checkUUID(val)
	case schema.ConstraintEnum:
		return checkEnum(val, as[schema.EnumConstraint](c))
	case schema.ConstraintPattern:
		return checkPattern(val, as[schema.PatternConstraint](c))
	case schema.ConstraintVector:
		return checkVector(val, as[schema.VectorConstraint](c))
	case schema.ConstraintList:
		return checkList(val, as[schema.ListConstraint](c))
	case schema.ConstraintAlias:
	}
	panic(noRule(c))
}

// noRule describes c, an alias that did not resolve or a kind with no rule. No loaded schema holds either.
func noRule(c schema.Constraint) string {
	return "value: no rule judges a constraint of kind " + c.Kind().String()
}

// Coerce returns val in the form the validator stores at c: int64, float64, bool, []float64 for a Vector,
// []any for a List, and a string for every other kind, where a Timestamp, a Date and a UUID take
// [Canonical]'s spelling. A value that holds none ([Absent]) gives nil. Call it after [Check] passes: it
// refuses a value of the wrong type, and it judges no bound, length, membership or pattern.
func Coerce(val any, c schema.Constraint) (any, error) {
	if Absent(val) {
		return nil, nil //nolint:nilnil // This is the expected behavior
	}

	c = schema.ResolveAlias(c)
	//exhaustive:enforce
	switch c.Kind() {
	case schema.ConstraintInteger:
		return coerceInteger(val)
	case schema.ConstraintFloat:
		f, err := coerceFloat(val)
		if err != nil {
			return nil, err
		}
		return f, nil
	case schema.ConstraintVector:
		return coerceVector(val)
	case schema.ConstraintList:
		return coerceList(val, as[schema.ListConstraint](c).Element())
	case schema.ConstraintTimestamp, schema.ConstraintDate, schema.ConstraintUUID:
		if err := invalidText(val); err != nil {
			return nil, err
		}
		out, err := Canonical(val, c)
		if err != nil {
			return nil, err
		}
		return out, nil
	case schema.ConstraintString, schema.ConstraintEnum, schema.ConstraintPattern:
		s, ok := GetString(val)
		if !ok {
			return nil, fmt.Errorf("cannot coerce %T to string", val)
		}
		if err := invalidText(val); err != nil {
			return nil, err
		}
		return s, nil
	case schema.ConstraintBoolean:
		if b, ok := GetBool(val); ok {
			return b, nil
		}
		return nil, fmt.Errorf("cannot coerce %T to bool", val)
	case schema.ConstraintAlias:
	}
	panic(noRule(c))
}

func invalidText(val any) error {
	if s, ok := GetString(val); ok && !utf8.ValidString(s) {
		return fmt.Errorf("cannot coerce a string that is not valid UTF-8: %s", diagnostic.QuoteValue(s))
	}
	return nil
}

func coerceInteger(val any) (any, error) {
	if i, ok := GetInt64(val); ok {
		return i, nil
	}
	kind, norm := Classify(val)
	switch kind {
	case IntKind:
		// Not rounded: its nearest float64 can be a different integer.
		if n, ok := norm.(json.Number); ok {
			return nil, fmt.Errorf("cannot coerce integer %s outside the int64 range to int64", diagnostic.CutValue(string(n)))
		}
		return nil, fmt.Errorf("cannot coerce integer %d outside the int64 range to int64", norm)
	case FloatKind:
		return nil, fmt.Errorf("cannot coerce float %s to int64", floatText(val, norm))
	}
	if n, ok := noFloat64Holds(val); ok {
		return nil, fmt.Errorf("cannot coerce %s to int64: no finite float64 holds it", diagnostic.CutValue(string(n)))
	}
	if n, ok := UnreadNumber(val); ok {
		return nil, fmt.Errorf("cannot coerce json.Number %s to int64: no JSON number literal", diagnostic.QuoteValue(string(n)))
	}
	return nil, fmt.Errorf("cannot coerce %T to int64", val)
}

// nearestFloat returns the number val holds as its nearest float64. It returns false for a value that is no
// number and for a literal no finite float64 holds.
func nearestFloat(val any) (float64, bool) {
	// Before GetInt64, which reads the literal -0 as a 0 with no sign.
	if f, ok := GetFloat64(val); ok {
		return f, true
	}
	if i, ok := GetInt64(val); ok {
		return float64(i), true
	}
	u, ok := GetUint64(val)
	return float64(u), ok
}

func coerceFloat(val any) (float64, error) {
	f, ok := nearestFloat(val)
	if !ok {
		if n, ok := NumberLiteral(val); ok {
			return 0, fmt.Errorf("cannot coerce %s to float64: no finite float64 holds it", diagnostic.CutValue(string(n)))
		}
		if n, ok := UnreadNumber(val); ok {
			return 0, fmt.Errorf("cannot coerce json.Number %s to float64: no JSON number literal", diagnostic.QuoteValue(string(n)))
		}
		return 0, fmt.Errorf("cannot coerce %T to float64", val)
	}
	if !isFinite(f) {
		return 0, errors.New("cannot coerce non-finite float (NaN or Inf)")
	}
	return f, nil
}

// noFloat64Holds returns val as a number literal when it spells a number no finite float64 holds.
func noFloat64Holds(val any) (json.Number, bool) {
	n, ok := NumberLiteral(val)
	if !ok {
		return "", false
	}
	_, err := n.Float64()
	return n, errors.Is(err, strconv.ErrRange)
}

// coerceVector copies a []float64, the stored form, without boxing its elements.
func coerceVector(val any) (any, error) {
	if stored, ok := val.([]float64); ok {
		for i, f := range stored {
			if !isFinite(f) {
				_, err := coerceFloat(f)
				return nil, fmt.Errorf("vector element [%d]: %w", i, err)
			}
		}
		return slices.Clone(stored), nil
	}
	slice, ok := toSlice(val)
	if !ok {
		return nil, fmt.Errorf("cannot coerce %T to []float64", val)
	}

	result := make([]float64, len(slice))
	for i, elem := range slice {
		if Absent(elem) {
			return nil, fmt.Errorf("vector element [%d]: expected float, got null", i)
		}
		f, err := coerceFloat(elem)
		if err != nil {
			return nil, fmt.Errorf("vector element [%d]: %w", i, err)
		}
		result[i] = f
	}
	return result, nil
}

func checkString(val any, c schema.StringConstraint) *CheckError {
	s, refused := textOf(val, "string")
	if refused != nil {
		return refused
	}

	runes := int64(utf8.RuneCountInString(s))
	if minLen, hasMin := c.MinLen(); hasMin && runes < minLen {
		return constraintFail("string length %d is less than minimum %d", runes, minLen)
	}
	if maxLen, hasMax := c.MaxLen(); hasMax && runes > maxLen {
		return constraintFail("string length %d exceeds maximum %d", runes, maxLen)
	}
	return nil
}

// checkInteger refuses a float whatever it holds, a whole 5.0 or 1e2 included.
func checkInteger(val any, c schema.IntegerConstraint) *CheckError {
	i, ok := GetInt64(val)
	if !ok {
		return notAnInteger(val)
	}
	if lo, hasMin := c.Min(); hasMin && i < lo {
		return constraintFail("integer %d is less than minimum %d", i, lo)
	}
	if hi, hasMax := c.Max(); hasMax && i > hi {
		return constraintFail("integer %d exceeds maximum %d", i, hi)
	}
	return nil
}

// notAnInteger refuses val, a value that holds no int64.
func notAnInteger(val any) *CheckError {
	kind, norm := Classify(val)
	switch kind {
	case IntKind:
		if n, ok := norm.(json.Number); ok {
			return typeMismatch("expected integer, got an integer outside the int64 range: %s", diagnostic.CutValue(string(n)))
		}
		return typeMismatch("expected integer, got an integer outside the int64 range: %d", norm)
	case FloatKind:
		return typeMismatch("expected integer, got float %s", floatText(val, norm))
	}
	if n, ok := noFloat64Holds(val); ok {
		return typeMismatch("expected integer, got a number no float64 holds: %s", diagnostic.CutValue(string(n)))
	}
	if n, ok := UnreadNumber(val); ok {
		return typeMismatch("expected integer, got a json.Number that is no JSON number literal: %s", diagnostic.QuoteValue(string(n)))
	}
	return typeMismatch("expected integer, got %T", val)
}

// checkFloat widens an integer: one above math.MaxInt64 and a literal no int64 holds are read as their
// nearest float64.
func checkFloat(val any, c schema.FloatConstraint) *CheckError {
	f, ok := nearestFloat(val)
	if !ok {
		if n, ok := NumberLiteral(val); ok {
			return typeMismatch("expected float, got a number no float64 holds: %s", diagnostic.CutValue(string(n)))
		}
		if n, ok := UnreadNumber(val); ok {
			return typeMismatch("expected float, got a json.Number that is no JSON number literal: %s", diagnostic.QuoteValue(string(n)))
		}
		return typeMismatch("expected float, got %T", val)
	}
	if !isFinite(f) {
		return constraintFail("float value is not finite (NaN or Inf)")
	}

	if lo, hasMin := c.Min(); hasMin && f < lo {
		return constraintFail("float %v is less than minimum %v", f, lo)
	}
	if hi, hasMax := c.Max(); hasMax && f > hi {
		return constraintFail("float %v exceeds maximum %v", f, hi)
	}
	return nil
}

func checkBoolean(val any) *CheckError {
	if _, ok := GetBool(val); ok {
		return nil
	}
	return typeMismatch("expected boolean, got %T", val)
}

// checkTimestamp accepts a time.Time, or a string, that [Canonical] stores.
func checkTimestamp(val any) *CheckError {
	// A time.Time is judged as the text it renders as, so the Go path and the text path refuse the same
	// values.
	var s string
	if t, ok := val.(time.Time); ok {
		s = t.Format(timestampLayout)
	} else {
		if wrapsTime(val) {
			return wrappedTimeRefusal("timestamp", val)
		}
		var refused *CheckError
		if s, refused = textOf(val, "timestamp string or time.Time"); refused != nil {
			return refused
		}
	}

	var buf [timestampTextSize]byte
	if _, ok := storedTimestamp(buf[:0], s); ok {
		return nil
	}
	return constraintFail("invalid timestamp format: %s", diagnostic.QuoteValue(s))
}

// wrappedTimeRefusal refuses val, a generated time type's value ([wrapsTime]), at a position of kind Date or
// Timestamp, and tells the caller to pass its .Time.
func wrappedTimeRefusal(kind string, val any) *CheckError {
	return typeMismatch("expected %s string or time.Time (pass a generated type's .Time), got %T", kind, val)
}

// wrapsTime reports whether val is a struct whose one field is an embedded time.Time named Time, the shape of
// a generated Date or Timestamp data type, or a non-nil pointer to one.
func wrapsTime(val any) bool {
	t := reflect.TypeOf(val)
	if t.Kind() == reflect.Pointer {
		if reflect.ValueOf(val).IsNil() {
			return false
		}
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct || t.NumField() != 1 {
		return false
	}
	f := t.Field(0)
	return f.Anonymous && f.Name == "Time" && f.Type == reflect.TypeFor[time.Time]()
}

// checkDate accepts a time.Time whose stored text reads back, or a string read as YYYY-MM-DD.
func checkDate(val any) *CheckError {
	if t, ok := val.(time.Time); ok {
		s, readsBack := DateText(t)
		if readsBack {
			return nil
		}
		val = s
	}

	if wrapsTime(val) {
		return wrappedTimeRefusal("date", val)
	}
	s, refused := textOf(val, "date string or time.Time")
	if refused != nil {
		return refused
	}
	if _, err := time.Parse(time.DateOnly, s); err != nil {
		return constraintFail("invalid date format: %s (expected YYYY-MM-DD)", diagnostic.QuoteValue(s))
	}
	return nil
}

func checkUUID(val any) *CheckError {
	if _, ok := val.(uuid.UUID); ok {
		return nil
	}

	s, refused := textOf(val, "UUID string or uuid.UUID")
	if refused != nil {
		return refused
	}
	if _, ok := ParseUUID(s); !ok {
		return constraintFail("invalid UUID: %s", diagnostic.QuoteValue(s))
	}
	return nil
}

// checkEnum quotes each member whole, since a member is schema text; the refused value is data and is cut.
func checkEnum(val any, c schema.EnumConstraint) *CheckError {
	s, refused := textOf(val, "string for enum")
	if refused != nil {
		return refused
	}

	allowed := c.Values()
	if slices.Contains(allowed, s) {
		return nil
	}
	members := make([]string, len(allowed))
	for i, m := range allowed {
		members[i] = strconv.Quote(m)
	}
	return constraintFail("value %s not in enum [%s]", diagnostic.QuoteValue(s), strings.Join(members, " "))
}

func checkPattern(val any, c schema.PatternConstraint) *CheckError {
	s, refused := textOf(val, "string for pattern")
	if refused != nil {
		return refused
	}

	pattern := c.Regexp()
	if !pattern.MatchString(s) {
		// Schema text, so quoted whole; the value is cut.
		return constraintFail("value %s does not match pattern %s", diagnostic.QuoteValue(s), strconv.Quote(pattern.String()))
	}
	return nil
}

// checkVector judges a []float64, the stored form, in place: [ListElems] boxes each element.
func checkVector(val any, c schema.VectorConstraint) *CheckError {
	stored, isStored := val.([]float64)
	var slice []any
	if !isStored {
		var ok bool
		if slice, ok = toSlice(val); !ok {
			return notASlice("vector", val)
		}
	}

	expected := c.Dimension()
	if n := len(stored) + len(slice); n != expected {
		return constraintFail("vector has %d elements, expected %d", n, expected)
	}

	for i, f := range stored {
		if !isFinite(f) {
			return refusedAt("vector element", i, checkFloat(f, schema.FloatConstraint{}))
		}
	}
	for i, elem := range slice {
		if Absent(elem) {
			return typeMismatch("vector element [%d]: expected float, got null", i)
		}
		if refused := checkFloat(elem, schema.FloatConstraint{}); refused != nil {
			return refusedAt("vector element", i, refused)
		}
	}
	return nil
}

// refusedAt returns the refusal of element i, naming what the element is and i.
func refusedAt(what string, i int, refused *CheckError) *CheckError {
	return &CheckError{Kind: refused.Kind, Msg: fmt.Sprintf("%s [%d]: %s", what, i, refused.Msg)}
}

// elementKindName renders an element constraint's kind for a diagnostic, an alias as the kind it resolves to.
func elementKindName(c schema.Constraint) string {
	return strings.ToLower(schema.ResolveAlias(c).Kind().String())
}

func checkList(val any, c schema.ListConstraint) *CheckError {
	slice, ok := toSlice(val)
	if !ok {
		return notASlice("list", val)
	}

	length := int64(len(slice))
	if minLen, hasMin := c.MinLen(); hasMin && length < minLen {
		return constraintFail("list length %d is less than minimum %d", length, minLen)
	}
	if maxLen, hasMax := c.MaxLen(); hasMax && length > maxLen {
		return constraintFail("list length %d exceeds maximum %d", length, maxLen)
	}

	elemConstraint := c.Element()
	for i, elem := range slice {
		// [Check] passes an absent value, for an optional property. No element position is optional.
		if Absent(elem) {
			return typeMismatch("element [%d]: expected %s, got null", i, elementKindName(elemConstraint))
		}
		if refused := check(elem, elemConstraint); refused != nil {
			return refusedAt("element", i, refused)
		}
	}

	return nil
}

func coerceList(val any, elemConstraint schema.Constraint) (any, error) {
	slice, ok := toSlice(val)
	if !ok {
		return nil, notASlice("list", val)
	}

	result := make([]any, len(slice))
	for i, elem := range slice {
		if Absent(elem) {
			return nil, fmt.Errorf("element [%d]: expected %s, got null", i, elementKindName(elemConstraint))
		}
		coerced, err := Coerce(elem, elemConstraint)
		if err != nil {
			return nil, fmt.Errorf("element [%d]: %w", i, err)
		}
		result[i] = coerced
	}

	return result, nil
}

func toSlice(val any) ([]any, bool) {
	return ListElems(val)
}
