package expr_test

import (
	"math"
	"math/big"
	"testing"

	"github.com/simon-lentz/yammm/internal/expr"
)

// Each integer operator answers the exact result where int64 holds it and errs
// everywhere else, as arbitrary-precision arithmetic decides it.
func TestInt64Arithmetic_IsExactOrAnError(t *testing.T) {
	t.Parallel()
	operands := []int64{
		math.MinInt64, math.MinInt64 + 1, math.MinInt64 / 2, math.MinInt32, -3, -2, -1,
		0, 1, 2, 3, math.MaxInt32, 3037000500, math.MaxInt64/2 + 1, math.MaxInt64 - 1, math.MaxInt64,
	}
	binary := map[string]struct {
		apply func(a, b int64) (int64, error)
		exact func(z, a, b *big.Int) *big.Int
		zero  string // the error for a zero right operand, where there is one
	}{
		"+": {expr.AddInt64, (*big.Int).Add, ""},
		"-": {expr.SubInt64, (*big.Int).Sub, ""},
		"*": {expr.MulInt64, (*big.Int).Mul, ""},
		"/": {expr.DivInt64, (*big.Int).Quo, "integer division by zero"},
		"%": {expr.ModInt64, (*big.Int).Rem, "modulo by zero"},
	}
	for op, o := range binary {
		for _, a := range operands {
			for _, b := range operands {
				got, err := o.apply(a, b)
				if b == 0 && o.zero != "" {
					if err == nil || err.Error() != o.zero {
						t.Errorf("%d %s 0: got %d, %v; want the error %q", a, op, got, err, o.zero)
					}
					continue
				}
				wantExact(t, op, got, err, o.exact(new(big.Int), big.NewInt(a), big.NewInt(b)), "integer overflow in "+op)
			}
		}
	}
	for _, a := range operands {
		got, err := expr.NegInt64(a)
		wantExact(t, "unary -", got, err, new(big.Int).Neg(big.NewInt(a)), "integer overflow in unary -")
	}
}

func wantExact(t *testing.T, op string, got int64, err error, exact *big.Int, overflow string) {
	t.Helper()
	switch {
	case exact.IsInt64() && (err != nil || got != exact.Int64()):
		t.Errorf("%s: got %d, %v; want %s", op, got, err, exact)
	case !exact.IsInt64() && (err == nil || err.Error() != overflow):
		t.Errorf("%s: got %d, %v; want the error %q over %s", op, got, err, overflow, exact)
	}
}
