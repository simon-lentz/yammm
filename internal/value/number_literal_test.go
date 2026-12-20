package value_test

import (
	"encoding/json"
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/internal/value"
)

func TestNumberLiteral_IsReadFromAJSONNumberAlone(t *testing.T) {
	t.Parallel()
	for name, r := range readings() {
		n, isNumber := r.v.(json.Number)
		read, ok := value.NumberLiteral(r.v)
		assert.Equal(t, isNumber && r.strata == value.NumericStrata, ok, name)
		assert.Equal(t, n, read, name)
		unread, ok := value.UnreadNumber(r.v)
		assert.Equal(t, isNumber && r.strata == value.InvalidStrata, ok, name)
		assert.Equal(t, n, unread, name)
	}
}

// The oracle is encoding/json, over strings of up to six bytes drawn from the bytes a literal and its near misses hold.
func TestNumberLiteral(t *testing.T) {
	t.Parallel()
	const alphabet = "-+0123456789.eE x"
	rng := rand.New(rand.NewPCG(8259, 6)) //nolint:gosec // a fixed seed makes the strings reproducible
	accepted := map[value.Kind]int{}
	for range 200000 {
		var b strings.Builder
		for range 1 + rng.IntN(6) {
			b.WriteByte(alphabet[rng.IntN(len(alphabet))])
		}
		s := b.String()
		var n json.Number
		literal := json.Unmarshal([]byte(s), &n) == nil && strings.TrimSpace(s) == s
		integer := !strings.ContainsAny(s, ".eE")
		_, err := strconv.ParseFloat(s, 64)

		kind := value.UnspecifiedKind
		switch {
		case literal && integer:
			kind = value.IntKind
		case literal && err == nil:
			kind = value.FloatKind
		}
		got, _ := value.Classify(json.Number(s))
		_, read := value.NumberLiteral(json.Number(s))
		_, unread := value.UnreadNumber(json.Number(s))
		if read != literal || unread == literal || literal && value.IsIntegerLiteral(json.Number(s)) != integer || got != kind {
			assert.Fail(t, "misread", "%q is read as a literal: %t, and as a %s", s, read, got)
		}
		if literal {
			accepted[kind]++
		}
	}
	for _, kind := range []value.Kind{value.IntKind, value.FloatKind, value.UnspecifiedKind} {
		assert.Greater(t, accepted[kind], 100, "literals drawn that read as %s", kind)
	}
}
