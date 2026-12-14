package neo4j_test

import (
	"testing"
	"time"

	"github.com/simon-lentz/yammm/internal/schematest"

	"github.com/simon-lentz/yammm/neo4j"
	"github.com/simon-lentz/yammm/schema"
)

// driverOffsetZoneName is the location name under which the driver sends an instant as an offset.
const driverOffsetZoneName = "Offset"

func TestCoerce_OffsetOnlyInstantsCarryTheDriverZoneName(t *testing.T) {
	t.Parallel()
	c := schematest.Constraint(t, "Timestamp")

	cases := map[string]any{
		"string with a numeric offset":  "2026-08-19T12:00:00+02:00",
		"string with a negative offset": "2026-08-19T12:00:00-05:00",
		"pre-parsed time.Time":          mustParse(t, "2026-08-19T12:00:00+02:00"),
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got := coerceTime(t, c, in)
			zone, offset := got.Zone()
			if zone != driverOffsetZoneName {
				t.Errorf("zone name = %q, want %q", zone, driverOffsetZoneName)
			}
			if want := 2 * 60 * 60; name == "string with a negative offset" {
				if offset != -5*60*60 {
					t.Errorf("offset = %d, want %d", offset, -5*60*60)
				}
			} else if offset != want {
				t.Errorf("offset = %d, want %d", offset, want)
			}
		})
	}
}

// The server holds an instant under the name UTC unequal to its own reading of the same RFC 3339 text.
func TestCoerce_AUTCInstantGoesAsOffsetZero(t *testing.T) {
	t.Parallel()
	c := schematest.Constraint(t, "Timestamp")
	want := time.Date(2026, 8, 19, 12, 0, 0, 0, time.UTC)
	for _, in := range []any{"2026-08-19T12:00:00Z", "2026-08-19T12:00:00+00:00", want} {
		got := coerceTime(t, c, in)
		if zone, offset := got.Zone(); zone != driverOffsetZoneName || offset != 0 || got.Location().String() != driverOffsetZoneName {
			t.Errorf("%#v went as zone %q at %d in %q, want %q at 0", in, zone, offset, got.Location(), driverOffsetZoneName)
		}
		if !got.Equal(want) {
			t.Errorf("%#v went as %s, want the same instant as %s", in, got, want)
		}
	}
}

// The common instant must cost no location of its own. An instant at another offset is the control.
func TestCoerce_UTCInstantsShareOneLocation(t *testing.T) {
	t.Parallel()
	c := schematest.Constraint(t, "Timestamp")
	first := coerceTime(t, c, "2026-08-19T12:00:00Z").Location()
	for _, text := range []string{
		"2026-08-19T12:00:00Z",
		"2001-01-01T00:00:00.5+00:00",
		"2026-08-19T12:00:00-00:00",
	} {
		if got := coerceTime(t, c, text).Location(); got != first {
			t.Errorf("%s went in a location of its own, %p beside %p", text, got, first)
		}
	}
	if got := coerceTime(t, c, "2026-08-19T12:00:00+02:00").Location(); got == first {
		t.Error("control: an instant at +02:00 went in the UTC instants' location")
	}
}

func TestCoerce_OffsetRepairPreservesTheInstant(t *testing.T) {
	t.Parallel()
	in := mustParse(t, "2026-08-19T12:00:00.5+02:00")
	got := coerceTime(t, schematest.Constraint(t, "Timestamp"), in)
	if !got.Equal(in) {
		t.Errorf("coerced %s, want the same instant as %s", got, in)
	}
}

func coerceTime(t *testing.T, c schema.Constraint, in any) time.Time {
	t.Helper()
	got, err := neo4j.CoerceParams(map[string]any{"v": in}, neo4j.ParamTypes{"v": c})
	if err != nil {
		t.Fatalf("CoerceParams(%#v): %v", in, err)
	}
	tt, ok := got["v"].(time.Time)
	if !ok {
		t.Fatalf("CoerceParams returned %T, want time.Time", got["v"])
	}
	return tt
}

func mustParse(t *testing.T, s string) time.Time {
	t.Helper()
	tt, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatalf("parse %q: %v", s, err)
	}
	return tt
}

// time.Parse reads text at the host's own offset into time.Local. The test sets time.Local, since such text
// parses to time.UTC on a UTC host, and so it does not run in parallel.
func TestCoerce_TextDerivedInstantNeverCarriesTheHostZone(t *testing.T) {
	restore := time.Local
	t.Cleanup(func() { time.Local = restore })
	time.Local = time.FixedZone("XYZ", -4*60*60)

	local := time.Date(2026, 8, 19, 12, 0, 0, 0, time.Local)
	text := local.Format(time.RFC3339Nano)

	parsed, err := time.Parse(time.RFC3339, text)
	if err != nil {
		t.Fatalf("parse %q: %v", text, err)
	}
	if parsed.Location() != time.Local {
		t.Fatalf("time.Parse(%q) did not resolve to time.Local; the fixture no longer reproduces the case", text)
	}

	got := coerceTime(t, schematest.Constraint(t, "Timestamp"), text)
	if got.Location() == time.Local {
		t.Errorf("coerced value still carries the host's location %q", got.Location())
	}
	if zone, _ := got.Zone(); zone != driverOffsetZoneName {
		t.Errorf("zone name = %q, want %q", zone, driverOffsetZoneName)
	}
	if !got.Equal(local) {
		t.Errorf("coerced %s, want the same instant as %s", got, local)
	}
}

func TestCoerce_IsHostIndependent(t *testing.T) {
	t.Parallel()
	c := schematest.Constraint(t, "Timestamp")

	for _, text := range []string{
		"2026-08-19T12:00:00Z",
		"2026-08-19T12:00:00+02:00",
		"2026-08-19T12:00:00-05:00",
		time.Date(2026, 8, 19, 12, 0, 0, 0, time.Local).Format(time.RFC3339Nano),
	} {
		got := coerceTime(t, c, text)
		zone, offset := got.Zone()

		if zone != driverOffsetZoneName {
			t.Errorf("%q coerced to zone %q; want %q", text, zone, driverOffsetZoneName)
		}

		want, err := time.Parse(time.RFC3339, text)
		if err != nil {
			t.Fatalf("parse %q: %v", text, err)
		}
		if _, wantOffset := want.Zone(); offset != wantOffset {
			t.Errorf("%q coerced to offset %d, want %d", text, offset, wantOffset)
		}
	}
}

// The text the validator stores carries an offset and no zone name.
func TestCoerce_ACallersLocationIsSentAsItsOffset(t *testing.T) {
	t.Parallel()
	c := schematest.Constraint(t, "Timestamp")

	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skipf("no tzdata: %v", err)
	}
	for name, tc := range map[string]struct {
		loc    *time.Location
		offset int
	}{
		"an IANA location":         {berlin, 2 * 60 * 60},
		"a resolvable legacy name": {time.FixedZone("EST", -5*60*60), -5 * 60 * 60},
		"the offset sentinel":      {time.FixedZone(driverOffsetZoneName, 2*60*60), 2 * 60 * 60},
	} {
		in := time.Date(2026, 8, 19, 12, 0, 0, 0, tc.loc)
		got := coerceTime(t, c, in)
		if zone, offset := got.Zone(); zone != driverOffsetZoneName || offset != tc.offset || got.Location().String() != driverOffsetZoneName {
			t.Errorf("%s: zone = %q/%d in %q, want %q/%d", name, zone, offset, got.Location(), driverOffsetZoneName, tc.offset)
		}
		if !got.Equal(in) {
			t.Errorf("%s: coerced %s, want the same instant as %s", name, got, in)
		}
		if text := coerceTime(t, c, in.Format(time.RFC3339Nano)); !text.Equal(got) || text.Location().String() != got.Location().String() {
			t.Errorf("%s: its stored text sends %s in %q, the time.Time %s in %q", name, text, text.Location(), got, got.Location())
		}
	}
}

// withLocal substitutes time.Local for the test's duration, since Go reads TZ only once. The caller must not
// run in parallel.
func withLocal(t *testing.T, loc *time.Location) {
	t.Helper()
	restore := time.Local
	t.Cleanup(func() { time.Local = restore })
	time.Local = loc
}

// time.Now builds its value in time.Local. The test sets time.Local, so it does not run in parallel.
func TestCoerce_HostLocalTimeValueIsSentAsOffset(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skipf("no tzdata: %v", err)
	}
	cases := map[string]*time.Location{
		"a name no database holds":     time.FixedZone("XYZ", -4*60*60),
		"the literal name Local":       time.FixedZone("Local", -4*60*60),
		"UTC, which always resolves":   time.UTC,
		"an IANA name, which resolves": berlin,
	}
	for name, loc := range cases {
		t.Run(name, func(t *testing.T) {
			withLocal(t, loc)
			in := time.Date(2026, 8, 19, 12, 0, 0, 0, time.Local)
			_, wantOffset := in.Zone()

			got := coerceTime(t, schematest.Constraint(t, "Timestamp"), in)
			if got.Location() == time.Local {
				t.Errorf("coerced value still carries time.Local (%q)", got.Location())
			}
			if zone, offset := got.Zone(); zone != driverOffsetZoneName || offset != wantOffset {
				t.Errorf("zone = %q/%d, want %q/%d", zone, offset, driverOffsetZoneName, wantOffset)
			}
			if !got.Equal(in) {
				t.Errorf("coerced %s, want the same instant as %s", got, in)
			}
		})
	}
}

func TestCoerce_UnresolvableZoneNameIsSentAsOffset(t *testing.T) {
	t.Parallel()
	for name, loc := range map[string]*time.Location{
		"unknown region": time.FixedZone("Mars/Olympus", 3600),
		"named Local":    time.FixedZone("Local", 3600),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			in := time.Date(2026, 8, 19, 12, 0, 0, 0, loc)
			got := coerceTime(t, schematest.Constraint(t, "Timestamp"), in)
			if zone, offset := got.Zone(); zone != driverOffsetZoneName || offset != 3600 {
				t.Errorf("zone = %q/%d, want %q/3600", zone, offset, driverOffsetZoneName)
			}
			if !got.Equal(in) {
				t.Errorf("coerced %s, want the same instant as %s", got, in)
			}
		})
	}
}
