package value

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/simon-lentz/yammm/immutable"
)

// UnorderedError reports a pair of values the total order does not rank. Inside a list, Left and Right are
// the pair of elements.
type UnorderedError struct {
	Left, Right any
}

func (e *UnorderedError) Error() string {
	return fmt.Sprintf("value: unsupported type comparison between %T and %T", e.Left, e.Right)
}

// sliceAccessor returns a SliceStrata value's length and an element reader. An [immutable.Slice] is a struct,
// which reflect cannot index.
func sliceAccessor(v any) (int, func(int) any) {
	if s, ok := v.(immutable.Slice); ok {
		return s.Len(), func(i int) any { return s.At(i).Any() }
	}
	rv := reflect.ValueOf(v)
	return rv.Len(), func(i int) any { return rv.Index(i).Interface() }
}

// TypeOrder orders two values by [TypeStrata] alone, as -1, 0 or 1. A value of [InvalidStrata] gives an
// [*UnorderedError].
func TypeOrder(left, right any) (int, error) {
	leftStrata := TypeStrata(left)
	rightStrata := TypeStrata(right)

	if leftStrata == InvalidStrata || rightStrata == InvalidStrata {
		return 0, &UnorderedError{Left: left, Right: right}
	}

	switch {
	case leftStrata > rightStrata:
		return 1, nil
	case leftStrata == rightStrata:
		return 0, nil
	default:
		return -1, nil
	}
}

type floatClass int

const (
	floatClassNegInf floatClass = iota
	floatClassFinite
	floatClassPosInf
	floatClassNaN
)

func classifyFloat64(v float64) floatClass {
	switch {
	case math.IsNaN(v):
		return floatClassNaN
	case math.IsInf(v, -1):
		return floatClassNegInf
	case math.IsInf(v, 1):
		return floatClassPosInf
	default:
		return floatClassFinite
	}
}

func IsFinite(f float64) bool {
	return !math.IsNaN(f) && !math.IsInf(f, 0)
}

// Order compares two values as -1, 0 or 1: by [TypeOrder] first, then by value within a strata. Floats are
// ordered -Inf < finite < +Inf < NaN, and NaN equals NaN. A list compares element by element, and a prefix
// ranks first. A map, a struct or any other value of no strata gives an [*UnorderedError].
func Order(left, right any) (int, error) {
	return order(left, right, false)
}

// OrderStored is [Order] for the values a graph stores, which ties two values only when a snapshot writes
// them the same: a number ranks by the exact value of its written text, then by that text. A non-nil
// [immutable.Properties] ranks above every list, and two compare name by name in name order, each name before
// its value. A nil one is nil.
func OrderStored(left, right any) (int, error) {
	return order(left, right, true)
}

// order is [OrderStored] when stored holds, and [Order] otherwise.
func order(left, right any, stored bool) (int, error) {
	if stored {
		if c, ok, err := orderMaps(left, right); ok {
			return c, err
		}
	}
	if to, err := TypeOrder(left, right); err != nil {
		return 0, err
	} else if to != 0 {
		return to, nil
	}
	switch TypeStrata(left) {
	case NilStrata:
		return 0, nil
	case BoolStrata:
		lb, lbok := GetBool(left)
		rb, rbok := GetBool(right)
		if !lbok || !rbok {
			return 0, fmt.Errorf("value: expected boolean values (left %T, right %T)", left, right)
		}
		if lb == rb {
			return 0, nil
		}
		if lb {
			return 1, nil
		}
		return -1, nil
	case NumericStrata:
		if stored {
			return orderStoredNumbers(left, right)
		}
		return orderNumbers(left, right)

	case StringStrata:
		ls, _ := GetString(left)
		rs, _ := GetString(right)
		return strings.Compare(ls, rs), nil

	case SliceStrata:
		leftLen, leftAt := sliceAccessor(left)
		rightLen, rightAt := sliceAccessor(right)
		minLen := min(leftLen, rightLen)
		for i := range minLen {
			leftVal := leftAt(i)
			rightVal := rightAt(i)
			which, err := order(leftVal, rightVal, stored)
			if err != nil {
				return 0, err
			}
			if which == 0 {
				continue
			}
			return which, nil
		}
		if leftLen == rightLen {
			return 0, nil
		}
		if leftLen > rightLen {
			return 1, nil
		}
		return -1, nil
	}
	return 0, fmt.Errorf("value: unknown strata for comparison between %T and %T", left, right)
}

// compareOverflow orders left and right when either is an [overflowLiteral], and reports false when neither
// is. Such a literal ranks beyond every finite number on its side of zero and inside the infinities.
func compareOverflow(left, right any) (int, bool) {
	ln, lok := overflowLiteral(left)
	rn, rok := overflowLiteral(right)
	switch {
	case lok && rok:
		return compareDecimal(string(ln), string(rn)), true
	case lok:
		return overflowAgainst(ln, right), true
	case rok:
		return -overflowAgainst(rn, left), true
	}
	return 0, false
}

// overflowAgainst orders the overflowing literal n against other, a number that is not one.
func overflowAgainst(n json.Number, other any) int {
	if w, ok := wideInteger(other); ok {
		return compareDecimal(string(n), string(w))
	}
	if f, ok := floatOf(other); ok {
		switch {
		case math.IsNaN(f) || math.IsInf(f, 1):
			return -1
		case math.IsInf(f, -1):
			return 1
		}
	}
	if strings.HasPrefix(string(n), "-") {
		return -1
	}
	return 1
}

// overflowLiteral returns the number literal v holds when it is no integer literal and its magnitude passes
// every finite float64.
func overflowLiteral(v any) (json.Number, bool) {
	n, ok := NumberLiteral(v)
	if !ok || IsIntegerLiteral(n) {
		return "", false
	}
	_, err := strconv.ParseFloat(string(n), 64)
	return n, errors.Is(err, strconv.ErrRange)
}

// compareDecimal orders two JSON number literals by exact value. Its cost follows the literals' length and
// not their magnitude, so 1e1000000000 is cheap.
func compareDecimal(a, b string) int {
	an, ad, ae := decimalParts(a)
	bn, bd, be := decimalParts(b)
	as, bs := decimalSign(an, ad), decimalSign(bn, bd)
	if as != bs || as == 0 {
		return cmp.Compare(as, bs)
	}
	c := ae.Cmp(be)
	if c == 0 {
		c = strings.Compare(ad, bd)
	}
	return as * c
}

func decimalSign(neg bool, digits string) int {
	switch {
	case digits == "":
		return 0
	case neg:
		return -1
	}
	return 1
}

// decimalParts reads a JSON number literal as a sign and 0.digits × 10^exp. digits holds no leading or
// trailing zero, and is empty for zero.
func decimalParts(s string) (bool, string, *big.Int) {
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	mantissa, expText, _ := strings.Cut(strings.ToLower(s), "e")
	whole, frac, _ := strings.Cut(mantissa, ".")
	digits := whole + frac
	point := int64(len(whole))
	trimmed := strings.TrimLeft(digits, "0")
	point -= int64(len(digits) - len(trimmed))
	digits = strings.TrimRight(trimmed, "0")
	exp := big.NewInt(point)
	if expText != "" {
		// A JSON number literal's exponent is decimal digits after an optional sign, so it parses.
		e, _ := new(big.Int).SetString(expText, 10)
		exp.Add(exp, e)
	}
	return neg, digits, exp
}

func floatOf(v any) (float64, bool) {
	rv := reflect.ValueOf(v)
	if k := rv.Kind(); k == reflect.Float32 || k == reflect.Float64 {
		return rv.Float(), true
	}
	return 0, false
}

// orderNumbers orders two values of [NumericStrata] by value.
func orderNumbers(left, right any) (int, error) {
	if c, ok := compareOverflow(left, right); ok {
		return c, nil
	}
	if isWideInteger(left) || isWideInteger(right) {
		return compareExact(left, right)
	}
	li, liok := GetInt64(left)
	lu, luok := GetUint64(left)
	lf, lfok := GetFloat64(left)
	ri, riok := GetInt64(right)
	ru, ruok := GetUint64(right)
	rf, rfok := GetFloat64(right)

	switch {
	case liok && riok:
		return Int64Compare(li, ri), nil

	case luok && ruok:
		return Uint64Compare(lu, ru), nil

	case liok && ruok:
		if li < 0 {
			return -1, nil
		}
		return Uint64Compare(uint64(li), ru), nil
	case luok && riok:
		if ri < 0 {
			return 1, nil
		}
		return Uint64Compare(lu, uint64(ri)), nil

	case lfok && riok:
		return -CompareInt64Float64(ri, lf), nil
	case liok && rfok:
		return CompareInt64Float64(li, rf), nil

	case lfok && ruok:
		return -CompareUint64Float64(ru, lf), nil
	case luok && rfok:
		return CompareUint64Float64(lu, rf), nil

	// Last, because GetFloat64 answers a json.Number holding an integer too, and rounds it.
	case lfok && rfok:
		return Float64Compare(lf, rf), nil
	}
	return 0, fmt.Errorf("value: expected numeric values (left %T, right %T)", left, right)
}

// orderMaps orders left and right when either is a non-nil [immutable.Properties], and reports false when
// neither is.
func orderMaps(left, right any) (int, bool, error) {
	lm, lok := left.(immutable.Properties)
	rm, rok := right.(immutable.Properties)
	lok = lok && !immutable.IsNilContainer(lm)
	rok = rok && !immutable.IsNilContainer(rm)
	switch {
	case !lok && !rok:
		return 0, false, nil
	case !rok:
		if TypeStrata(right) == InvalidStrata {
			return 0, true, &UnorderedError{Left: left, Right: right}
		}
		return 1, true, nil
	case !lok:
		if TypeStrata(left) == InvalidStrata {
			return 0, true, &UnorderedError{Left: left, Right: right}
		}
		return -1, true, nil
	}
	ln := slices.Collect(lm.Keys())
	rn := slices.Collect(rm.Keys())
	for i := range min(len(ln), len(rn)) {
		if c := strings.Compare(ln[i], rn[i]); c != 0 {
			return c, true, nil
		}
		lv, _ := lm.Get(ln[i])
		rv, _ := rm.Get(rn[i])
		c, err := order(lv.Any(), rv.Any(), true)
		if err != nil || c != 0 {
			return c, true, err
		}
	}
	return cmp.Compare(len(ln), len(rn)), true, nil
}

// isWideInteger reports whether v is a json.Number integer literal that neither int64 nor uint64 holds.
func isWideInteger(v any) bool {
	_, ok := wideInteger(v)
	return ok
}

func wideInteger(v any) (json.Number, bool) {
	n, ok := NumberLiteral(v)
	if !ok || !IsIntegerLiteral(n) {
		return "", false
	}
	_, err := strconv.ParseInt(string(n), 10, 64)
	if !errors.Is(err, strconv.ErrRange) {
		return "", false
	}
	_, err = strconv.ParseUint(string(n), 10, 64)
	return n, err != nil
}

// compareExact orders two numbers of which one is a wide integer, as rationals.
func compareExact(left, right any) (int, error) {
	l, lrank, err := exactOf(left)
	if err != nil {
		return 0, err
	}
	r, rrank, err := exactOf(right)
	if err != nil {
		return 0, err
	}
	// One operand is wide and ranks 0, so equal ranks mean two rationals.
	if lrank != rrank {
		return cmp.Compare(lrank, rrank), nil
	}
	return l.Cmp(r), nil
}

// exactOf returns v as a rational of rank 0, or nil with a rank for a non-finite float: -1 for -Inf, 1 for
// +Inf and 2 for NaN.
func exactOf(v any) (*big.Rat, int, error) {
	if n, ok := wideInteger(v); ok {
		// A JSON integer literal is one SetString reads.
		r, _ := new(big.Rat).SetString(string(n))
		return r, 0, nil
	}
	if i, ok := GetInt64(v); ok {
		return new(big.Rat).SetInt64(i), 0, nil
	}
	if u, ok := GetUint64(v); ok {
		return new(big.Rat).SetUint64(u), 0, nil
	}
	if f, ok := GetFloat64(v); ok {
		switch {
		case math.IsNaN(f):
			return nil, 2, nil
		case math.IsInf(f, -1):
			return nil, -1, nil
		case math.IsInf(f, 1):
			return nil, 1, nil
		}
		return new(big.Rat).SetFloat64(f), 0, nil
	}
	return nil, 0, fmt.Errorf("value: expected numeric value, got %T", v)
}

// GetInt64 returns the integer val holds, from any integer type or a json.Number integer literal. It returns
// false for any other value and for an integer no int64 holds.
func GetInt64(val any) (int64, bool) {
	switch x := val.(type) {
	case int:
		return int64(x), true
	case int8:
		return int64(x), true
	case int16:
		return int64(x), true
	case int32:
		return int64(x), true
	case int64:
		return x, true
	case uint:
		n64 := uint64(x)
		if n64 > uint64(math.MaxInt64) {
			return 0, false
		}
		return int64(n64), true
	case uint8:
		return int64(x), true
	case uint16:
		return int64(x), true
	case uint32:
		return int64(x), true
	case uint64:
		if x > math.MaxInt64 {
			return 0, false
		}
		return int64(x), true
	case uintptr:
		if uint64(x) > uint64(math.MaxInt64) {
			return 0, false
		}
		return int64(x), true
	}
	rv := reflect.ValueOf(val)
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return rv.Int(), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		if u := rv.Uint(); u <= math.MaxInt64 {
			return int64(u), true
		}
		return 0, false
	}
	if n, ok := literal(rv); ok {
		i, err := n.Int64()
		return i, err == nil
	}
	return 0, false
}

// GetFloat64 returns the float val holds, from any float type, or the nearest one to a json.Number literal,
// integer literals included. It returns false for any other value and for a literal no finite float64 holds.
func GetFloat64(val any) (float64, bool) {
	switch x := val.(type) {
	case float32:
		return float64(x), true
	case float64:
		return x, true
	}
	rv := reflect.ValueOf(val)
	if k := rv.Kind(); k == reflect.Float32 || k == reflect.Float64 {
		return rv.Float(), true
	}
	if n, ok := literal(rv); ok {
		f, err := n.Float64()
		return f, err == nil
	}
	return 0, false
}

// GetBool returns the bool val holds, from bool or a named type over it.
func GetBool(val any) (bool, bool) {
	if b, ok := val.(bool); ok {
		return b, true
	}
	rv := reflect.ValueOf(val)
	if rv.Kind() != reflect.Bool {
		return false, false
	}
	return rv.Bool(), true
}

// GetString returns the string val holds, from string or a named type over it. A json.Number is a number, so
// it returns false.
func GetString(val any) (string, bool) {
	if s, ok := val.(string); ok {
		return s, true
	}
	rv := reflect.ValueOf(val)
	if rv.Kind() != reflect.String || rv.Type() == numberType {
		return "", false
	}
	return rv.String(), true
}

// GetUint64 returns the integer val holds, from any unsigned integer type or a json.Number literal that
// spells a non-negative integer. It returns false for any other value, a signed integer among them, and for a
// literal no uint64 holds.
func GetUint64(val any) (uint64, bool) {
	switch x := val.(type) {
	case uint:
		return uint64(x), true
	case uint8:
		return uint64(x), true
	case uint16:
		return uint64(x), true
	case uint32:
		return uint64(x), true
	case uint64:
		return x, true
	case uintptr:
		return uint64(x), true
	}
	rv := reflect.ValueOf(val)
	switch rv.Kind() {
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return rv.Uint(), true
	}
	if n, ok := literal(rv); ok {
		u, err := strconv.ParseUint(string(n), 10, 64)
		return u, err == nil
	}
	return 0, false
}

// Int64Compare returns -1, 0 or 1.
func Int64Compare(left, right int64) int {
	return cmp.Compare(left, right)
}

// Uint64Compare returns -1, 0 or 1.
func Uint64Compare(left, right uint64) int {
	return cmp.Compare(left, right)
}

// Float64Compare returns -1, 0 or 1, with -Inf < finite < +Inf < NaN and NaN equal to NaN.
func Float64Compare(left, right float64) int {
	leftClass := classifyFloat64(left)
	rightClass := classifyFloat64(right)

	if leftClass != floatClassFinite || rightClass != floatClassFinite {
		return cmp.Compare(leftClass, rightClass)
	}
	return cmp.Compare(left, right)
}

// CompareInt64Float64 compares i with f exactly, as -1, 0 or 1. It converts f to an integer and never i to a
// float, which is exact only up to 2^53. NaN ranks above every integer.
func CompareInt64Float64(i int64, f float64) int {
	switch classifyFloat64(f) {
	case floatClassNegInf:
		return 1
	case floatClassPosInf:
		return -1
	case floatClassNaN:
		return -1
	}

	trunc, frac := math.Modf(f)

	if frac != 0 {
		// A float64 with a fractional part has magnitude below 2^52, so trunc is within int64.
		fi := int64(trunc)
		if i < fi {
			return -1
		}
		if i > fi {
			return 1
		}
		if frac > 0 {
			return -1
		}
		return 1
	}

	// float64(MaxInt64) rounds up to 2^63, and float64(MinInt64) is exactly -2^63.
	const maxInt64AsFloat = float64(1 << 63)  // 2^63
	const minInt64AsFloat = -float64(1 << 63) // -2^63

	if f >= maxInt64AsFloat {
		return -1
	}
	if f < minInt64AsFloat {
		return 1
	}

	fi := int64(f)
	return Int64Compare(i, fi)
}

// CompareUint64Float64 compares u with f exactly, as [CompareInt64Float64] compares an int64.
func CompareUint64Float64(u uint64, f float64) int {
	switch classifyFloat64(f) {
	case floatClassNegInf:
		return 1
	case floatClassPosInf:
		return -1
	case floatClassNaN:
		return -1
	}

	if f < 0 {
		return 1
	}

	trunc, frac := math.Modf(f)

	// 2^64, which a float64 holds exactly.
	const maxUint64AsFloat = float64(1<<63) * 2

	if frac != 0 {
		if trunc >= maxUint64AsFloat {
			return -1
		}

		fu := uint64(trunc)
		if u < fu {
			return -1
		}
		if u > fu {
			return 1
		}
		return -1
	}

	if f >= maxUint64AsFloat {
		return -1
	}

	fu := uint64(f)
	return Uint64Compare(u, fu)
}
