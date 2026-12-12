package expr

import (
	"errors"
	"math"
)

// AddInt64 is a + b, or an error when int64 does not hold it.
//
// The integer operators are exact within int64. The evaluator applies these
// functions to values and the static checker folds constants by them, so the
// two agree on which operands err.
func AddInt64(a, b int64) (int64, error) {
	if (b > 0 && a > math.MaxInt64-b) || (b < 0 && a < math.MinInt64-b) {
		return 0, errors.New("integer overflow in +")
	}
	return a + b, nil
}

// SubInt64 is a - b, or an error when int64 does not hold it.
func SubInt64(a, b int64) (int64, error) {
	if (b < 0 && a > math.MaxInt64+b) || (b > 0 && a < math.MinInt64+b) {
		return 0, errors.New("integer overflow in -")
	}
	return a - b, nil
}

// MulInt64 is a * b, or an error when int64 does not hold it.
func MulInt64(a, b int64) (int64, error) {
	if b == 0 {
		return 0, nil
	}
	// p/b undoes the product, save for MinInt64 * -1, which wraps both ways.
	p := a * b
	if p/b != a || (a == math.MinInt64 && b == -1) {
		return 0, errors.New("integer overflow in *")
	}
	return p, nil
}

// DivInt64 is a / b truncated toward zero, or an error when b is zero or int64
// does not hold the quotient.
func DivInt64(a, b int64) (int64, error) {
	if b == 0 {
		return 0, errors.New("integer division by zero")
	}
	if a == math.MinInt64 && b == -1 {
		return 0, errors.New("integer overflow in /")
	}
	return a / b, nil
}

// ModInt64 is the remainder of a / b, or an error when b is zero.
func ModInt64(a, b int64) (int64, error) {
	if b == 0 {
		return 0, errors.New("modulo by zero")
	}
	return a % b, nil
}

// NegInt64 is -a, or an error when int64 does not hold it.
func NegInt64(a int64) (int64, error) {
	if a == math.MinInt64 {
		return 0, errors.New("integer overflow in unary -")
	}
	return -a, nil
}
