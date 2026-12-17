package value_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/simon-lentz/yammm/internal/schematest"

	"github.com/google/uuid"
	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/internal/value"
	"github.com/simon-lentz/yammm/schema"
)

// canon runs Canonical and fails the test on error.
func canon(t *testing.T, in any, c schema.Constraint) any {
	t.Helper()
	got, err := value.Canonical(in, c)
	if err != nil {
		t.Fatalf("Canonical(%#v): %v", in, err)
	}
	return got
}

func TestCanonical_TimestampReachesOneSpelling(t *testing.T) {
	t.Parallel()
	bare := schematest.Constraint(t, "Timestamp")

	cases := []struct {
		name string
		in   any
		want string
	}{
		{"go native, whole second", time.Date(2026, 8, 19, 12, 0, 0, 0, time.UTC), "2026-08-19T12:00:00Z"},
		{"go native, sub-second", time.Date(2026, 8, 19, 12, 0, 0, 500000000, time.UTC), "2026-08-19T12:00:00.5Z"},
		{"go native, offset", time.Date(2026, 8, 19, 12, 0, 0, 0, time.FixedZone("", 2*60*60)), "2026-08-19T12:00:00+02:00"},
		{"string, already canonical", "2026-08-19T12:00:00Z", "2026-08-19T12:00:00Z"},
		{"string, offset survives", "2026-08-19T12:00:00+02:00", "2026-08-19T12:00:00+02:00"},
		{"string, zero offset renders Z", "2026-08-19T12:00:00+00:00", "2026-08-19T12:00:00Z"},
		{"string, trailing fraction zeros trimmed", "2026-08-19T12:00:00.500Z", "2026-08-19T12:00:00.5Z"},
		{"string, all-zero fraction dropped", "2026-08-19T12:00:00.000Z", "2026-08-19T12:00:00Z"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := canon(t, tc.in, bare); got != tc.want {
				t.Errorf("Canonical = %#v, want %q", got, tc.want)
			}
		})
	}
}

// A key is rendered through encoding/json, so the canonical text has to be what json.Marshal writes for the
// same time.Time.
func TestCanonical_TimestampMovesNoKey(t *testing.T) {
	t.Parallel()
	bare := schematest.Constraint(t, "Timestamp")

	for _, ts := range []time.Time{
		time.Date(2026, 8, 19, 12, 0, 0, 0, time.UTC),
		time.Date(2026, 8, 19, 12, 0, 0, 500000000, time.UTC),
		time.Date(2026, 8, 19, 12, 0, 0, 123456789, time.UTC),
		time.Date(2026, 8, 19, 12, 0, 0, 1, time.UTC),
		time.Date(2026, 8, 19, 12, 0, 0, 0, time.FixedZone("", -5*60*60)),
	} {
		marshalled, err := json.Marshal(ts)
		if err != nil {
			t.Fatalf("json.Marshal(%v): %v", ts, err)
		}
		var want string
		if err := json.Unmarshal(marshalled, &want); err != nil {
			t.Fatalf("unmarshal %s: %v", marshalled, err)
		}
		if got := canon(t, ts, bare); got != want {
			t.Errorf("Canonical(%v) = %#v, want %q — the key would move", ts, got, want)
		}
	}
}

// A second spelling of one UUID would be a second primary key.
func TestCanonical_UUIDCollapsesEverySpelling(t *testing.T) {
	t.Parallel()
	c := schematest.Constraint(t, "UUID")
	const want = "0a35ef0f-9d40-4b6b-a0a1-0d1a5a0e1f2b"

	for _, in := range []any{
		uuid.MustParse(want),
		want,
		"0A35EF0F-9D40-4B6B-A0A1-0D1A5A0E1F2B",
		"{0a35ef0f-9d40-4b6b-a0a1-0d1a5a0e1f2b}",
		"urn:uuid:0a35ef0f-9d40-4b6b-a0a1-0d1a5a0e1f2b",
		"0a35ef0f9d404b6ba0a10d1a5a0e1f2b",
	} {
		if got := canon(t, in, c); got != want {
			t.Errorf("Canonical(%#v) = %#v, want %q", in, got, want)
		}
	}

	if _, err := value.Canonical("not-a-uuid", c); err == nil {
		t.Error("a non-UUID string canonicalized; want an error")
	}
}

func TestCanonical_UUIDMovesNoKey(t *testing.T) {
	t.Parallel()
	u := uuid.MustParse("0a35ef0f-9d40-4b6b-a0a1-0d1a5a0e1f2b")
	text, err := u.MarshalText()
	if err != nil {
		t.Fatalf("MarshalText: %v", err)
	}
	if got := canon(t, u, schematest.Constraint(t, "UUID")); got != string(text) {
		t.Errorf("Canonical = %#v, want %q", got, text)
	}
}

func TestCanonical_DateAcceptsATimeTime(t *testing.T) {
	t.Parallel()
	c := schematest.Constraint(t, "Date")

	if got := canon(t, time.Date(2026, 8, 19, 12, 0, 0, 0, time.UTC), c); got != "2026-08-19" {
		t.Errorf("Canonical of a UTC time.Time = %#v", got)
	}
	// The same instant is the 18th at 22:30Z.
	east := time.Date(2026, 8, 19, 0, 30, 0, 0, time.FixedZone("", 2*60*60))
	if got := canon(t, east, c); got != "2026-08-19" {
		t.Errorf("Canonical of a +02:00 time.Time = %#v, want the local day", got)
	}
	if got := canon(t, east.UTC(), c); got != "2026-08-18" {
		t.Errorf("Canonical of the same instant in UTC = %#v, want the UTC day", got)
	}

	if got := canon(t, "2026-08-19", c); got != "2026-08-19" {
		t.Errorf("Canonical of a date string = %#v", got)
	}
	for _, bad := range []string{"2026-8-19", "2026-08-9", "26-08-19", "2026-08-19T12:00:00Z"} {
		if _, err := value.Canonical(bad, c); err == nil {
			t.Errorf("Canonical(%q) succeeded; time.DateOnly admits one spelling", bad)
		}
	}
}

func TestCanonical_IsIdempotent(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		in   any
		c    schema.Constraint
	}{
		{"timestamp go native", time.Date(2026, 8, 19, 12, 0, 0, 500000000, time.UTC), schematest.Constraint(t, "Timestamp")},
		{"timestamp non-canonical string", "2026-08-19T12:00:00.000+00:00", schematest.Constraint(t, "Timestamp")},
		{"uuid go native", uuid.MustParse("0a35ef0f-9d40-4b6b-a0a1-0d1a5a0e1f2b"), schematest.Constraint(t, "UUID")},
		{"uuid uppercase string", "0A35EF0F-9D40-4B6B-A0A1-0D1A5A0E1F2B", schematest.Constraint(t, "UUID")},
		{"date go native", time.Date(2026, 8, 19, 12, 0, 0, 0, time.UTC), schematest.Constraint(t, "Date")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			once := canon(t, tc.in, tc.c)
			twice := canon(t, once, tc.c)
			if once != twice {
				t.Errorf("not idempotent: first pass %#v, second %#v", once, twice)
			}
		})
	}
}

func TestCanonical_ListsCanonicalizeElementwise(t *testing.T) {
	t.Parallel()
	ts := schematest.Constraint(t, "List<Timestamp>")

	got := canon(t, []any{
		time.Date(2026, 8, 19, 12, 0, 0, 0, time.UTC),
		"2026-08-19T13:00:00+00:00",
	}, ts)
	want := []any{"2026-08-19T12:00:00Z", "2026-08-19T13:00:00Z"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("List<Timestamp> = %#v, want %#v", got, want)
	}

	nested := schematest.Constraint(t, "List<List<Timestamp>>")
	gotNested := canon(t, []any{[]any{time.Date(2026, 8, 19, 12, 0, 0, 0, time.UTC)}}, nested)
	wantNested := []any{[]any{"2026-08-19T12:00:00Z"}}
	if !reflect.DeepEqual(gotNested, wantNested) {
		t.Errorf("List<List<Timestamp>> = %#v, want %#v", gotNested, wantNested)
	}

	// A list of a pass-through kind keeps its concrete slice type.
	strs := []string{"a", "b"}
	if got := canon(t, strs, schematest.Constraint(t, "List<String>")); !reflect.DeepEqual(got, strs) {
		t.Errorf("List<String> = %#v, want the input slice untouched", got)
	}
}

func TestCanonical_ResolvesThroughAnAlias(t *testing.T) {
	t.Parallel()
	alias := schematest.Constraint(t, "EventTime", "type EventTime = Timestamp")
	if got := canon(t, time.Date(2026, 8, 19, 12, 0, 0, 0, time.FixedZone("", 2*3600)), alias); got != "2026-08-19T12:00:00+02:00" {
		t.Errorf("Canonical through an alias = %#v", got)
	}
}

func TestCanonical_PassesEveryOtherKindThrough(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		in   any
		c    schema.Constraint
	}{
		{"string", "x", schematest.Constraint(t, "String")},
		{"integer", int64(3), schematest.Constraint(t, "Integer")},
		{"float", 2.5, schematest.Constraint(t, "Float")},
		{"boolean", true, schematest.Constraint(t, "Boolean")},
		{"enum", "a", schematest.Constraint(t, `Enum["a", "b"]`)},
		{"pattern", "ab", schematest.Constraint(t, `Pattern["^a"]`)},
		{"vector", []float64{1, 2}, schematest.Constraint(t, "Vector[2]")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := canon(t, tc.in, tc.c); !reflect.DeepEqual(got, tc.in) {
				t.Errorf("Canonical = %#v, want the input untouched", got)
			}
		})
	}
}

func TestCanonical_ReturnsTheInputOnFailure(t *testing.T) {
	t.Parallel()
	type carrier string
	cases := []struct {
		name string
		in   any
		c    schema.Constraint
		want string // the refusal, where the row holds it
	}{
		{"timestamp, wrong type", 42, schematest.Constraint(t, "Timestamp"), "value: cannot canonicalize int as a Timestamp (want a string or time.Time)"},
		{"timestamp, unparseable text", "not-a-timestamp", schematest.Constraint(t, "Timestamp"), `value: "not-a-timestamp" is not an RFC 3339 timestamp`},
		{"timestamp, unparseable text in a named string", carrier("not-a-timestamp"), schematest.Constraint(t, "Timestamp"), `value: "not-a-timestamp" is not an RFC 3339 timestamp`},
		{"timestamp, a date alone", "2026-08-19", schematest.Constraint(t, "Timestamp"), `value: "2026-08-19" is not an RFC 3339 timestamp`},
		{"uuid, wrong type", 42, schematest.Constraint(t, "UUID"), ""},
		{"date, wrong type", 42, schematest.Constraint(t, "Date"), ""},
		{"list element fails", []any{"not-a-timestamp"}, schematest.Constraint(t, "List<Timestamp>"), ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := value.Canonical(tc.in, tc.c)
			if err == nil {
				t.Fatal("want an error")
			}
			if tc.want != "" && err.Error() != tc.want {
				t.Errorf("Canonical refuses with %q, want %q", err, tc.want)
			}
			if !reflect.DeepEqual(got, tc.in) {
				t.Errorf("on failure Canonical returned %#v, want the input unchanged", got)
			}
		})
	}
}

func TestCanonical_NilInputsPassThrough(t *testing.T) {
	t.Parallel()
	if got := canon(t, nil, schematest.Constraint(t, "Timestamp")); got != nil {
		t.Errorf("Canonical(nil) = %#v, want nil", got)
	}
	if got := canon(t, "x", nil); got != "x" {
		t.Errorf("Canonical with a nil constraint = %#v, want the input", got)
	}
}

// The check accepts a named string, schema/gogen's shape for a DataType, so the coercion must.
func TestCanonical_UUIDReadsANamedString(t *testing.T) {
	t.Parallel()
	type userID string
	const spelled = "{123E4567-E89B-12D3-A456-426614174000}"
	const want = "123e4567-e89b-12d3-a456-426614174000"
	if got := canon(t, userID(spelled), schematest.Constraint(t, "UUID")); got != want {
		t.Errorf("Canonical(a named string) = %#v, want %q", got, want)
	}
}

func TestCanonical_RefusesAPointer(t *testing.T) {
	t.Parallel()
	text := "2026-08-19"
	at := time.Date(2026, 8, 19, 12, 0, 0, 0, time.UTC)
	id := uuid.MustParse("123e4567-e89b-12d3-a456-426614174000")
	list := []any{text}
	var nilText *string
	for _, c := range []schema.Constraint{
		schematest.Constraint(t, "Timestamp"), schematest.Constraint(t, "Date"), schematest.Constraint(t, "UUID"),
		schematest.Constraint(t, "List<Date>"),
	} {
		for _, p := range []any{&text, &at, &id, &list, nilText} {
			got, err := value.Canonical(p, c)
			if err == nil {
				t.Errorf("Canonical(%T, %s) = %#v, want a refusal", p, c, got)
			}
			if got != p {
				t.Errorf("Canonical(%T, %s) returned %#v beside its error, want the pointer as given", p, c, got)
			}
		}
	}
}

// A uuid.UUID is [16]byte, so it must not read as a list of sixteen bytes.
func TestCanonical_ListRefusesANonList(t *testing.T) {
	t.Parallel()
	lc := schematest.Constraint(t, "List<Timestamp>")
	for name, in := range map[string]any{"string": "2026-08-19T12:00:00Z", "int": 7, "uuid under a list of timestamps": uuid.MustParse("123e4567-e89b-12d3-a456-426614174000")} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got, err := value.Canonical(in, lc)
			if err == nil {
				t.Fatalf("Canonical(%T) under List<Timestamp> returned nil error", in)
			}
			if !reflect.DeepEqual(got, in) {
				t.Errorf("on failure Canonical returned %#v, want the input unchanged", got)
			}
		})
	}
}

// A stored List property unwraps to an immutable.Slice.
func TestCanonical_ListReadsAnImmutableSlice(t *testing.T) {
	t.Parallel()
	lc := schematest.Constraint(t, "List<Timestamp>")
	in := immutable.Wrap([]any{time.Date(2026, 8, 19, 12, 0, 0, 0, time.UTC), "2026-08-19T13:00:00+00:00"}).Any()
	if _, ok := in.(immutable.Slice); !ok {
		t.Fatalf("fixture: Wrap([]any).Any() is %T, want immutable.Slice", in)
	}
	got := canon(t, in, lc)
	want := []any{"2026-08-19T12:00:00Z", "2026-08-19T13:00:00Z"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Canonical(immutable.Slice) = %#v, want %#v", got, want)
	}
}

func TestCanonical_ListRefusesAnArray(t *testing.T) {
	t.Parallel()
	lc := schematest.Constraint(t, "List<Timestamp>")
	if got, err := value.Canonical([1]string{"2026-08-19T12:00:00+00:00"}, lc); err == nil {
		t.Errorf("Canonical([1]string) = %#v, want an error: an array is not a list", got)
	}
}

// A year past 9999 with nanoseconds and a half-hour zone renders as 36 bytes.
func TestCanonical_AnUnreadTimeIsCutToItsHead(t *testing.T) {
	t.Parallel()
	_, err := value.Canonical(time.Date(10000, 1, 1, 0, 0, 0, 123456789, time.FixedZone("", 5*3600+1800)), schematest.Constraint(t, "Timestamp"))
	want := `value: a time.Time renders as "10000-01-01T00:00:00.123456789+0"… (36 bytes), which is no RFC 3339 timestamp`
	if err == nil || err.Error() != want {
		t.Errorf("err = %v, want %s", err, want)
	}
}

func TestCanonical_ARefusedLongStringIsCut(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("x", 100)
	cut := `"` + long[:32] + `"… (100 bytes)`
	for _, c := range []struct {
		c    schema.Constraint
		want string
	}{
		{schematest.Constraint(t, "Timestamp"), "value: " + cut + " is not an RFC 3339 timestamp"},
		{schematest.Constraint(t, "UUID"), "value: " + cut + " is not a UUID"},
		{schematest.Constraint(t, "Date"), "value: " + cut + " is not a YYYY-MM-DD date"},
	} {
		if _, err := value.Canonical(long, c.c); err == nil || err.Error() != c.want {
			t.Errorf("at %s: err = %v, want %s", c.c.Kind(), err, c.want)
		}
	}
}

// A nil slice must not become an empty list: a writer writes [] for that one and null for the nil.
func TestCanonical_AValueThatHoldsNonePassesThrough(t *testing.T) {
	t.Parallel()
	for _, c := range []schema.Constraint{
		schematest.Constraint(t, "List<Timestamp>"),
		schematest.Constraint(t, "List<UUID>"),
		schematest.Constraint(t, "Timestamp"),
	} {
		for _, v := range []any{nil, []any(nil), []string(nil), map[string]any(nil)} {
			out, err := value.Canonical(v, c)
			if err != nil || !reflect.DeepEqual(out, v) || reflect.TypeOf(out) != reflect.TypeOf(v) {
				t.Errorf("Canonical(%#v, %s) = %#v, %v; want it unchanged", v, c, out, err)
			}
		}
	}
}
