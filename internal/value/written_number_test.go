package value_test

import (
	"bytes"
	"encoding/json"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/value"
)

func TestAppendWrittenFloat_MatchesEncodingJSONWithAFloatIndicator(t *testing.T) {
	t.Parallel()
	vals := []float64{
		0, 1, -1, 2.5, 0.1, 1860000, math.Pi,
		math.SmallestNonzeroFloat64, math.MaxFloat64,
		1e-6, 9.999999e-7, 1e-7, 1e-9, 1e-10, 1e20, 1e21, 1.0000001e21,
	}
	for e := -320; e <= 308; e++ {
		p := math.Pow(10, float64(e))
		vals = append(vals, p, -p, p*3, p/7)
	}
	for i := range 20000 {
		vals = append(vals, float64(i), float64(i)/7, -float64(i)*1e-8)
	}

	// Without these the comparison can pass vacuously.
	var sawExponent, sawTrim, sawSuffix bool
	for _, v := range vals {
		if math.IsInf(v, 0) {
			continue
		}
		want, err := json.Marshal(v)
		require.NoError(t, err)
		if !bytes.ContainsAny(want, ".eE") {
			want = append(want, '.', '0')
			sawSuffix = true
		}
		got := value.AppendWrittenFloat([]byte("[1.5,"), v)
		require.Equal(t, "[1.5,"+string(want), string(got), "%v", v)
		sawExponent = sawExponent || bytes.ContainsAny(got, "eE")
		// The trim fires only on a zero-padded negative exponent.
		sawTrim = sawTrim || bytes.Contains(got, []byte("e-9"))
	}
	assert.True(t, sawExponent, "no value reached the exponent form")
	assert.True(t, sawTrim, "no value reached a single-digit exponent")
	assert.True(t, sawSuffix, "no value reached a whole float")
}
