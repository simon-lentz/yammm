package temporal

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"
	"time"
)

// A JSON null leaves the value as it is, as time.Time's own codec does. A Timestamp datatype reads RFC 3339
// and no date.
func TestDate_ReadsItsOwnTextAndKeepsItsValueAtANull(t *testing.T) {
	day := time.Date(2026, 8, 21, 0, 0, 0, 0, time.UTC)
	for name, dst := range map[string]interface {
		json.Unmarshaler
		json.Marshaler
		Equal(time.Time) bool
	}{
		"Date":            &Date{Time: day},
		"a Date datatype": &Day{Time: day},
	} {
		if err := json.Unmarshal([]byte("null"), dst); err != nil || !dst.Equal(day) {
			t.Errorf("%s: a null gives %v, %v", name, dst, err)
		}
		for _, text := range []string{`"2026-08-22T00:00:00Z"`, `"2026-02-30"`, `"10000-01-01"`, `""`, `20260822`} {
			if err := json.Unmarshal([]byte(text), dst); err == nil || !dst.Equal(day) {
				t.Errorf("%s: %s gives %v, %v", name, text, dst, err)
			}
		}
		if err := json.Unmarshal([]byte(`"2026-08-22"`), dst); err != nil || !dst.Equal(day.AddDate(0, 0, 1)) {
			t.Errorf("%s: a date gives %v, %v, want the day after", name, dst, err)
		}
		if out, err := json.Marshal(dst); err != nil || string(out) != `"2026-08-22"` {
			t.Errorf("%s: encodes as %s, %v", name, out, err)
		}
	}

	stamp := Stamp{Time: day}
	if err := json.Unmarshal([]byte(`"2026-08-22"`), &stamp); err == nil {
		t.Error("a Timestamp datatype reads a date alone")
	}
	if err := json.Unmarshal([]byte(`"2026-08-22T01:02:03.5+02:00"`), &stamp); err != nil {
		t.Fatal(err)
	}
	if out, err := json.Marshal(stamp); err != nil || string(out) != `"2026-08-22T01:02:03.5+02:00"` {
		t.Errorf("a Timestamp datatype encodes as %s, %v", out, err)
	}
}

// A year outside 0 to 9999 is refused at the encode.
func TestDate_WritesNoDateItCannotRead(t *testing.T) {
	for _, year := range []int{-1, 10000} {
		at := time.Date(year, 1, 2, 0, 0, 0, 0, time.UTC)
		for name, v := range map[string]json.Marshaler{"Date": Date{Time: at}, "a Date datatype": Day{Time: at}} {
			if _, err := json.Marshal(v); err == nil {
				t.Errorf("%s of year %d encodes", name, year)
			}
			if out, err := v.MarshalJSON(); err == nil || out != nil {
				t.Errorf("%s of year %d gives %s, %v", name, year, out, err)
			}
		}
	}
	for _, year := range []int{0, 9999} {
		at := time.Date(year, 12, 31, 0, 0, 0, 0, time.UTC)
		out, err := json.Marshal(Date{Time: at})
		if err != nil {
			t.Fatalf("year %d: %v", year, err)
		}
		var back Date
		if err := json.Unmarshal(out, &back); err != nil || !back.Equal(at) {
			t.Errorf("year %d encodes as %s, which reads back as %v, %v", year, out, back, err)
		}
	}
}

// document.json decodes into the Graph with no key left over. The test writes what the Graph encodes to
// again.json, for the generator's test to read as the CLI does.
func TestGraph_DecodesTheDocument(t *testing.T) {
	doc, err := os.ReadFile("document.json")
	if err != nil {
		t.Fatal(err)
	}
	var got Graph
	dec := json.NewDecoder(bytes.NewReader(doc))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&got); err != nil {
		t.Fatal(err)
	}
	if len(got.Sensor) != 2 {
		t.Fatalf("%d sensors: the Graph key does not pair with the document", len(got.Sensor))
	}
	sn := got.Sensor[0]
	utc := func(y, mo, d, h, mi, sec, ns int) time.Time {
		return time.Date(y, time.Month(mo), d, h, mi, sec, ns, time.UTC)
	}
	for name, tc := range map[string]struct{ got, want time.Time }{
		"installed":      {sn.Installed.Time, utc(2026, 8, 21, 0, 0, 0, 0)},
		"decommissioned": {sn.Decommissioned.Time, utc(2026, 8, 22, 0, 0, 0, 0)},
		"created_at":     {sn.CreatedAt, utc(2026, 8, 21, 9, 30, 0, 500_000_000)},
		"seen_at":        {*sn.SeenAt, utc(2026, 8, 21, 9, 30, 0, 250_000_000)},
		"day":            {sn.Day.Time, utc(2026, 8, 21, 0, 0, 0, 0)},
		"stamp":          {sn.Stamp.Time, utc(2026, 8, 21, 9, 30, 0, 0)},
		"reading.at":     {sn.HasReading[0].At, utc(2026, 8, 21, 10, 0, 0, 0)},
		"reading.on":     {sn.HasReading[0].On.Time, utc(2026, 8, 21, 0, 0, 0, 0)},
		"feeds.since":    {*sn.Feeds.Since, utc(2026, 8, 21, 11, 0, 0, 0)},
	} {
		if !tc.got.Equal(tc.want) {
			t.Errorf("%s decoded as %s, want %s", name, tc.got, tc.want)
		}
	}
	if len(sn.Days) != 2 || len(sn.Stamps) != 1 {
		t.Errorf("%d days and %d stamps, want 2 and 1", len(sn.Days), len(sn.Stamps))
	}
	if len(sn.InCasing) != 1 || sn.InCasing[0].Serial != "c1" {
		t.Errorf("in_casing decoded as %+v", sn.InCasing)
	}
	if sn.Feeds.TargetID != "s1" {
		t.Errorf("feeds decoded as %+v", sn.Feeds)
	}
	if len(sn.Neighbours) != 1 || sn.Neighbours[0].TargetID != "s2" {
		t.Errorf("neighbours decoded as %+v", sn.Neighbours)
	}
	if sn.Labels == nil || len(sn.Labels) != 0 {
		t.Errorf("labels decoded as %#v, want an empty list", sn.Labels)
	}

	again, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("again.json", again, 0o600); err != nil {
		t.Fatal(err)
	}
}
