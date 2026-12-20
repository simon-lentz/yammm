package temporal_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/temporal"
)

// A JSON null leaves the value as it is, as time.Time's own codec does. A generated Timestamp reads RFC 3339
// and no date.
func TestGeneratedTemporal_ReadsItsOwnTextAndKeepsItsValueAtANull(t *testing.T) {
	t.Parallel()
	day := time.Date(2026, 8, 21, 0, 0, 0, 0, time.UTC)
	for name, dst := range map[string]interface {
		json.Unmarshaler
		json.Marshaler
		Equal(time.Time) bool
	}{
		"Date":            &temporal.Date{Time: day},
		"a Date datatype": &temporal.Day{Time: day},
	} {
		require.NoError(t, json.Unmarshal([]byte("null"), dst), name)
		assert.True(t, dst.Equal(day), "%s: a null changed the value to %v", name, dst)
		for _, text := range []string{`"2026-08-22T00:00:00Z"`, `"2026-02-30"`, `"10000-01-01"`, `""`, `20260822`} {
			require.Error(t, json.Unmarshal([]byte(text), dst), "%s: %s", name, text)
			assert.True(t, dst.Equal(day), "%s: %s changed the value to %v", name, text, dst)
		}
		require.NoError(t, json.Unmarshal([]byte(`"2026-08-22"`), dst), name)
		assert.True(t, dst.Equal(day.AddDate(0, 0, 1)), "%s: a date gives %v, want the day after", name, dst)
		out, err := json.Marshal(dst)
		require.NoError(t, err, name)
		assert.Equal(t, `"2026-08-22"`, string(out), name)
	}

	stamp := temporal.Stamp{Time: day}
	require.Error(t, json.Unmarshal([]byte(`"2026-08-22"`), &stamp), "a Timestamp datatype reads a date alone")
	require.NoError(t, json.Unmarshal([]byte(`"2026-08-22T01:02:03.5+02:00"`), &stamp))
	out, err := json.Marshal(stamp)
	require.NoError(t, err)
	assert.Equal(t, `"2026-08-22T01:02:03.5+02:00"`, string(out))
}

// A year outside 0 to 9999 is refused at the encode.
func TestGeneratedTemporal_WritesNoDateItCannotRead(t *testing.T) {
	t.Parallel()
	for _, year := range []int{-1, 10000} {
		at := time.Date(year, 1, 2, 0, 0, 0, 0, time.UTC)
		for name, v := range map[string]json.Marshaler{
			"Date":            temporal.Date{Time: at},
			"a Date datatype": temporal.Day{Time: at},
		} {
			_, err := json.Marshal(v)
			require.Error(t, err, "%s of year %d", name, year)
			out, err := v.MarshalJSON()
			require.Error(t, err, "%s of year %d", name, year)
			assert.Nil(t, out, "%s of year %d", name, year)
		}
	}
	for _, year := range []int{0, 9999} {
		at := time.Date(year, 12, 31, 0, 0, 0, 0, time.UTC)
		out, err := json.Marshal(temporal.Date{Time: at})
		require.NoError(t, err, "year %d", year)
		var back temporal.Date
		require.NoError(t, json.Unmarshal(out, &back), "year %d", year)
		assert.True(t, back.Equal(at), "year %d encodes as %s, which reads back as %v", year, out, back)
	}
}
