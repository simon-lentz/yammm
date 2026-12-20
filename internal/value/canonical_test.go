package value_test

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/internal/raceskip"
	"github.com/simon-lentz/yammm/internal/value"
	"github.com/simon-lentz/yammm/schema"
)

// assertCanonical checks that Canonical renders v as want at c, or returns v beside the error refused.
func assertCanonical(t *testing.T, c schema.Constraint, v, want any, refused string) {
	t.Helper()
	got, err := value.Canonical(v, c)
	if refused != "" {
		require.EqualError(t, err, refused)
		assert.Equal(t, v, got, "beside the refusal of %#v", v)
		return
	}
	require.NoError(t, err, "%#v at %s", v, c)
	assert.Equal(t, want, got, "%#v at %s", v, c)
}

func TestCanonical(t *testing.T) {
	t.Parallel()
	for constraint, verdicts := range rendered {
		c := constraintOf(t, constraint)
		for _, row := range verdicts {
			assertCanonical(t, c, row.v, row.stored, row.coerce)
			if row.coerce == "" {
				assertCanonical(t, c, row.stored, row.stored, "")
			}
		}
	}
}

func TestCanonical_ReadsAListElementwise(t *testing.T) {
	t.Parallel()
	const stored = "2024-01-02T03:04:05Z"
	notAList := "value: cannot canonicalize %T as a list (want a slice)"
	for _, row := range []struct {
		constraint string
		v, want    any
		refused    string
	}{
		{"List<Timestamp>", []any{someTime, "2024-01-02T03:04:05+00:00"}, []any{stored, stored}, ""},
		{"List<Timestamp>", immutable.WrapSlice([]any{someTime}), []any{stored}, ""},
		{"List<Timestamp>", []time.Time{someTime}, []any{stored}, ""},
		{"List<EventTime>", []any{someTime}, []any{stored}, ""},
		{"List<List<Timestamp>>", []any{[]any{someTime}}, []any{[]any{stored}}, ""},
		{"List<Timestamp>", []any{nil, someTime}, []any{nil, stored}, ""},
		{"List<Timestamp>", []any{someTime, "x"}, nil, `element [1]: value: "x" is not an RFC 3339 timestamp`},
		{"List<List<Date>>", []any{[]any{"2024-01-02", 5}}, nil, "element [0]: element [1]: value: cannot canonicalize int as a Date (want a string or time.Time)"},
		{"List<Timestamp>", stored, nil, fmt.Sprintf(notAList, stored)},
		{"List<UUID>", someUUID, nil, fmt.Sprintf(notAList, someUUID)},
		{"List<Timestamp>", [1]string{stored}, nil, fmt.Sprintf(notAList, [1]string{})},
		{"List<String>", []string{"a", "b"}, []string{"a", "b"}, ""},
	} {
		assertCanonical(t, constraintOf(t, row.constraint), row.v, row.want, row.refused)
	}
}

func TestCanonical_PassesThroughWhatHasNoOtherForm(t *testing.T) {
	t.Parallel()
	for _, row := range []struct {
		constraint string
		v          any
	}{
		{"String", namedString("x")},
		{"Integer", int32(3)},
		{"Float", float32(2.5)},
		{"Boolean", namedBool(true)},
		{`Enum["a", "b"]`, "a"},
		{`Pattern["^a"]`, "ab"},
		{"Vector[2]", []float64{1, 2}},
		{"Name", namedString("x")},
	} {
		assertCanonical(t, constraintOf(t, row.constraint), row.v, row.v, "")
	}
	for _, constraint := range []string{"Timestamp", "Date", "UUID", "List<Timestamp>"} {
		for name, r := range readings() {
			if r.strata == value.NilStrata {
				got, err := value.Canonical(r.v, constraintOf(t, constraint))
				require.NoError(t, err)
				assert.Equal(t, r.v, got, "%s at %s", name, constraint)
			}
		}
	}
}

func TestCanonical_RefusesAPointer(t *testing.T) {
	t.Parallel()
	text, list := "2024-01-02", []any{"2024-01-02"}
	for constraint, refused := range map[string]string{
		"Timestamp":  "value: cannot canonicalize %T as a Timestamp (want a string or time.Time)",
		"Date":       "value: cannot canonicalize %T as a Date (want a string or time.Time)",
		"UUID":       "value: cannot canonicalize %T as a UUID (want a string or uuid.UUID)",
		"List<Date>": "value: cannot canonicalize %T as a list (want a slice)",
	} {
		for _, p := range []any{&text, &someTime, &someUUID, &list, (*string)(nil)} {
			got, err := value.Canonical(p, constraintOf(t, constraint))
			require.EqualError(t, err, fmt.Sprintf(refused, p))
			assert.Same(t, p, got)
		}
	}
}

// A key is compared as text, so every form of one value must reach one text: the one [time.Time.MarshalText] or
// [uuid.UUID.MarshalText] writes.
func TestCanonical_EveryFormReachesOneText(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(3, 9)) //nolint:gosec // a fixed seed makes the values reproducible
	timestamp, date, id := constraintOf(t, "Timestamp"), constraintOf(t, "Date"), constraintOf(t, "UUID")
	stored, refused := 0, 0
	for range 20000 {
		// The year and the offset run past both ends of what RFC 3339 text holds.
		offset := r.IntN(2*26*3600) - 26*3600
		in := func(offset int) time.Time {
			return time.Date(0, 1, 1, 0, 0, 0, 0, time.FixedZone("", offset))
		}
		year, month, day := r.IntN(10030)-15, time.Month(1+r.IntN(12)), 1+r.IntN(28)
		hour, minute, second, nanosecond := r.IntN(24), r.IntN(60), r.IntN(60), r.IntN(3)*r.IntN(1_000_000_000)
		at := time.Date(year, month, day, hour, minute, second, nanosecond, in(offset).Location())
		// The stored text keeps the wall clock and drops an offset's seconds.
		written, err := time.Date(year, month, day, hour, minute, second, nanosecond, in(offset/60*60).Location()).MarshalText()
		forms := []any{at, at.Format(time.RFC3339Nano), at.Format("2006-01-02T15:04:05.000000000Z07:00")}
		if err != nil {
			refused++
			for _, v := range forms {
				require.Error(t, value.Check(v, timestamp), "%v", v)
				_, err := value.Canonical(v, timestamp)
				require.Error(t, err, "%v", v)
			}
			continue
		}
		stored++
		for _, v := range append(forms, string(written)) {
			require.NoError(t, value.Check(v, timestamp), "%v", v)
			assertCanonical(t, timestamp, v, string(written), "")
		}
		assertCanonical(t, date, at, string(written[:len(time.DateOnly)]), "")

		var u uuid.UUID
		binary.LittleEndian.PutUint64(u[:8], r.Uint64())
		binary.LittleEndian.PutUint64(u[8:], r.Uint64())
		text, err := u.MarshalText()
		require.NoError(t, err)
		for _, v := range []any{u, strings.ToUpper(u.String()), "{" + u.String() + "}", strings.ReplaceAll(u.String(), "-", "")} {
			assertCanonical(t, id, v, string(text), "")
		}
	}
	assert.Greater(t, stored, 15000)
	assert.Greater(t, refused, 100)
}

// [time.Parse] reads an offset the host's zone holds into [time.Local]. Not parallel: it writes that variable.
func TestParseTimestamp_TheHostsZoneDecidesNothing(t *testing.T) {
	restore := time.Local
	t.Cleanup(func() { time.Local = restore })
	for _, text := range []string{
		"2026-08-19T12:00:00Z", "2026-08-19T12:00:00-04:00", "2026-08-19T12:00:00+02:00", "2026-08-19T12:00:00.5+02:00",
	} {
		var first time.Time
		for i, host := range []*time.Location{time.UTC, time.FixedZone("EDT", -4*3600), time.FixedZone("CEST", 2*3600)} {
			time.Local = host
			at, ok := value.ParseTimestamp(text)
			require.True(t, ok, "%s on a host in %s", text, host)
			if i == 0 {
				first = at
			}
			assert.True(t, at.Equal(first), "%s on a host in %s", text, host)
			assert.Equal(t, first.Location().String(), at.Location().String(), "%s on a host in %s", text, host)
			wantZone, wantOffset := first.Zone()
			zone, offset := at.Zone()
			assert.Equal(t, wantZone, zone, "%s on a host in %s", text, host)
			assert.Equal(t, wantOffset, offset, "%s on a host in %s", text, host)
			assertCanonical(t, constraintOf(t, "Timestamp"), text, text, "")
		}
	}
}

func TestParseUUID(t *testing.T) {
	t.Parallel()
	for _, row := range rendered["UUID"] {
		if text, ok := row.v.(string); ok {
			u, ok := value.ParseUUID(text)
			assert.Equal(t, row.coerce == "", ok, text)
			if ok {
				assert.Equal(t, row.stored, u.String(), text)
			}
		}
	}
}

func TestCanonicalizes(t *testing.T) {
	t.Parallel()
	for constraint, want := range map[string]bool{
		"Timestamp": true, "Date": true, "UUID": true, "EventTime": true,
		"List<UUID>": true, "List<List<EventTime>>": true,
		"String": false, "Integer": false, "Float": false, "Boolean": false, "Name": false, "Vector[2]": false,
		`Enum["a", "b"]`: false, `Pattern["a"]`: false, "List<String>": false, "List<List<Name>>": false,
	} {
		assert.Equal(t, want, value.Canonicalizes(constraintOf(t, constraint)), constraint)
	}
}

func TestListElems(t *testing.T) {
	t.Parallel()
	for name, r := range readings() {
		_, ok := value.ListElems(r.v)
		assert.Equal(t, r.strata == value.SliceStrata, ok, name)
	}
	for _, row := range []struct {
		v    any
		want []any
	}{
		{[]any{}, []any{}},
		{[]string{"a", "b"}, []any{"a", "b"}},
		{[]json.Number{"1"}, []any{lit("1")}},
		{
			immutable.WrapSlice([]any{int64(1), "a", []any{int64(2)}}),
			[]any{int64(1), "a", immutable.WrapSlice([]any{int64(2)})},
		},
	} {
		got, _ := value.ListElems(row.v)
		assert.Equal(t, row.want, got)
	}
	// A []any is returned as it is, not copied.
	in := []any{"a"}
	got, _ := value.ListElems(in)
	assert.Same(t, &in[0], &got[0])
}

// The measure is one read of the text. A time.Time adds its rendering, and the stored form the box of its text.
func TestCheckAndCanonical_ATimestampAllocatesWhatOneReadDoes(t *testing.T) {
	raceskip.Skip(t)
	c := constraintOf(t, "Timestamp")
	for _, text := range []string{
		"2024-01-02T03:04:05.12Z", "2024-01-02T03:04:05.12+05:30", "2024-01-02T03:04:05.123456789-23:59",
	} {
		at, err := time.ParseInLocation(time.RFC3339Nano, text, time.UTC)
		require.NoError(t, err)
		read := testing.AllocsPerRun(100, func() { _, _ = time.ParseInLocation(time.RFC3339Nano, text, time.UTC) })
		for rendering, v := range []any{text, at} {
			assertCanonical(t, c, v, text, "")
			check := testing.AllocsPerRun(100, func() { _ = value.Check(v, c) })
			assert.InDelta(t, read+float64(rendering), check, 0, "Check of %#v", v)
			canonical := testing.AllocsPerRun(100, func() { _, _ = value.Canonical(v, c) })
			assert.InDelta(t, read+float64(rendering)+1, canonical, 0, "Canonical of %#v", v)
		}
	}
}
