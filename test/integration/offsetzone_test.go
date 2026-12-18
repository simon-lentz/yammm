//go:build neo4j_integration

package integration

import (
	"context"
	"testing"
	"time"

	neo4jdriver "github.com/neo4j/neo4j-go-driver/v6/neo4j"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/schematest"
	n4j "github.com/simon-lentz/yammm/neo4j"
)

// The driver sends an instant under its location's name when that name loads as a zone of the same offset,
// and as its offset otherwise. These tests hold that a coerced instant keeps its instant and offset.
func TestCoerce_OffsetBearingTimestampReachesTheServer(t *testing.T) {
	ctx := context.Background()
	driver(t)

	const text = "2026-08-19T12:00:00+02:00"
	want, err := time.Parse(time.RFC3339, text)
	require.NoError(t, err)

	coerced := coerceTimestamp(t, text)

	echoed := echoParam(t, ctx, coerced)
	got, ok := echoed.(time.Time)
	require.True(t, ok, "server returned %T, want time.Time", echoed)
	assert.True(t, got.Equal(want), "round trip returned %s, want the same instant as %s", got, want)
	_, offset := got.Zone()
	assert.Equal(t, 2*60*60, offset)
}

// echoParam sends v to the server as a parameter and returns it as the server echoes it back.
func echoParam(t *testing.T, ctx context.Context, v any) any {
	t.Helper()
	const cypher = "RETURN $v AS v"
	res, err := neo4jdriver.ExecuteQuery(ctx, driver(t), cypher, map[string]any{"v": v},
		neo4jdriver.EagerResultTransformer)
	require.NoError(t, err)
	require.Len(t, res.Records, 1)
	return res.Records[0].AsMap()["v"]
}

// time.Parse reads text at the host's own offset into time.Local. The test sets time.Local, since a host in
// UTC cannot reproduce the case.
func TestCoerce_TextDerivedInstantIsAcceptedWhateverTheHostZone(t *testing.T) {
	ctx := context.Background()
	driver(t)
	withLocal(t, time.FixedZone("XYZ", -4*60*60))

	want := time.Date(2026, 8, 19, 12, 0, 0, 0, time.Local)
	coerced := coerceTimestamp(t, want.Format(time.RFC3339Nano))

	echoed := echoParam(t, ctx, coerced)
	got, ok := echoed.(time.Time)
	require.True(t, ok, "server returned %T, want time.Time", echoed)
	assert.True(t, got.Equal(want), "round trip returned %s, want the same instant as %s", got, want)
	_, offset := got.Zone()
	assert.Equal(t, -4*60*60, offset)
}

// withLocal substitutes time.Local for the test's duration; the caller must not run in parallel.
func withLocal(t *testing.T, loc *time.Location) {
	t.Helper()
	restore := time.Local
	t.Cleanup(func() { time.Local = restore })
	time.Local = loc
}

func TestCoerce_HostLocalTimeValueIsAcceptedWhateverTheHostZone(t *testing.T) {
	ctx := context.Background()
	driver(t)
	withLocal(t, time.FixedZone("XYZ", -4*60*60))

	want := time.Date(2026, 8, 19, 12, 0, 0, 0, time.Local)
	coerced := coerceTimestamp(t, want)
	echoed := echoParam(t, ctx, coerced)
	got, ok := echoed.(time.Time)
	require.True(t, ok, "server returned %T, want time.Time", echoed)
	assert.True(t, got.Equal(want), "round trip returned %s, want the same instant as %s", got, want)
	_, offset := got.Zone()
	assert.Equal(t, -4*60*60, offset)
}

func TestCoerce_UnresolvableZoneNameIsAcceptedAsOffset(t *testing.T) {
	ctx := context.Background()
	driver(t)

	want := time.Date(2026, 8, 19, 12, 0, 0, 0, time.FixedZone("Mars/Olympus", 3600))
	coerced := coerceTimestamp(t, want)
	echoed := echoParam(t, ctx, coerced)
	got, ok := echoed.(time.Time)
	require.True(t, ok, "server returned %T, want time.Time", echoed)
	assert.True(t, got.Equal(want), "round trip returned %s, want the same instant as %s", got, want)
	_, offset := got.Zone()
	assert.Equal(t, 3600, offset)
}

func TestCoerce_ACallersZoneNameReachesTheServerAsItsOffset(t *testing.T) {
	ctx := context.Background()
	driver(t)
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skipf("no tzdata: %v", err)
	}

	want := time.Date(2026, 8, 19, 12, 0, 0, 0, berlin)
	echoed := echoParam(t, ctx, coerceTimestamp(t, want))
	got, ok := echoed.(time.Time)
	require.True(t, ok, "server returned %T, want time.Time", echoed)
	assert.True(t, got.Equal(want), "round trip returned %s, want the same instant as %s", got, want)
	name, offset := got.Zone()
	assert.Equal(t, "Offset", name)
	assert.Equal(t, 2*60*60, offset)
}

// The server holds one instant under a zone name and under that zone's offset as unequal values, and a MERGE
// on each makes two nodes.
func TestZoneNameAgainstOffset_ServerResponse(t *testing.T) {
	ctx := context.Background()
	driver(t)
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skipf("no tzdata: %v", err)
	}
	const label = "ZoneNameAgainstOffset"
	clear := func() { run(t, ctx, "MATCH (n:"+label+") DETACH DELETE n") }
	clear()
	t.Cleanup(clear)

	named := time.Date(2026, 8, 19, 12, 0, 0, 0, berlin)
	byOffset := named.In(time.FixedZone("Offset", 2*60*60))
	res, err := neo4jdriver.ExecuteQuery(ctx, driver(t), "RETURN $a = $b AS equal",
		map[string]any{"a": named, "b": byOffset}, neo4jdriver.EagerResultTransformer)
	require.NoError(t, err)
	assert.Equal(t, false, res.Records[0].AsMap()["equal"])
	for _, v := range []any{named, byOffset} {
		execWithParams(t, ctx, "MERGE (n:"+label+" {at: $v})", map[string]any{"v": v})
	}
	assert.Equal(t, int64(2), countNodes(t, ctx, label))

	clear()
	for _, raw := range []any{named, "2026-08-19T12:00:00+02:00"} {
		execWithParams(t, ctx, "MERGE (n:"+label+" {at: $v})", map[string]any{"v": coerceTimestamp(t, raw)})
	}
	assert.Equal(t, int64(1), countNodes(t, ctx, label))
}

// An instant and Cypher's datetime() of its RFC 3339 text are equal, and a MERGE on each finds one node. The
// same instant under the zone name UTC is the control, which the server holds unequal.
func TestCoerce_AnInstantIsTheValueCypherReadsFromItsText(t *testing.T) {
	ctx := context.Background()
	driver(t)
	const label = "InstantAgainstCypherText"
	clear := func() { run(t, ctx, "MATCH (n:"+label+") DETACH DELETE n") }
	clear()
	t.Cleanup(clear)

	utc := time.Date(2026, 8, 19, 12, 0, 0, 0, time.UTC)
	const utcText = "2026-08-19T12:00:00Z"
	equalsText := func(v any, text string) (equal, zone any) {
		res, err := neo4jdriver.ExecuteQuery(ctx, driver(t), "RETURN $v = datetime($text) AS equal, $v.timezone AS zone",
			map[string]any{"v": v, "text": text}, neo4jdriver.EagerResultTransformer)
		require.NoError(t, err, "%v %q", v, text)
		row := res.Records[0].AsMap()
		return row["equal"], row["zone"]
	}
	for _, row := range []struct {
		raw        any
		text, zone string
	}{
		{utcText, utcText, "Z"},
		{"2026-08-19T12:00:00+00:00", utcText, "Z"},
		{utc, utcText, "Z"},
		{"2026-08-19T12:00:00+02:00", "2026-08-19T12:00:00+02:00", "+02:00"},
		{"2026-08-19T12:00:00.123456789-05:30", "2026-08-19T12:00:00.123456789-05:30", "-05:30"},
	} {
		coerced := coerceTimestamp(t, row.raw)
		equal, zone := equalsText(coerced, row.text)
		assert.Equal(t, true, equal, "%v %q", row.raw, row.text)
		assert.Equal(t, row.zone, zone, "%v %q", row.raw, row.text)
		clear()
		execWithParams(t, ctx, "MERGE (n:"+label+" {at: $v})", map[string]any{"v": coerced})
		execWithParams(t, ctx, "MERGE (n:"+label+" {at: datetime($text)})", map[string]any{"text": row.text})
		assert.Equal(t, int64(1), countNodes(t, ctx, label), "%v %q", row.raw, row.text)
	}
	equal, zone := equalsText(utc, utcText)
	assert.Equal(t, false, equal)
	assert.Equal(t, "UTC", zone)
}

func TestCoerce_TheServerHoldsAnOffsetOfEighteenHoursAtMost(t *testing.T) {
	ctx := context.Background()
	driver(t)

	const bound = 18 * 60 * 60
	for text, offset := range map[string]int{"2026-08-19T12:00:00+18:00": bound, "2026-08-19T12:00:00-18:00": -bound} {
		want, err := time.Parse(time.RFC3339, text)
		require.NoError(t, err, text)
		got, ok := echoParam(t, ctx, coerceTimestamp(t, text)).(time.Time)
		assert.True(t, ok, "%s: the round trip returned %v, want the same instant", text, got)
		assert.True(t, got.Equal(want), "%s: the round trip returned %v, want the same instant", text, got)
		_, held := got.Zone()
		assert.Equal(t, offset, held, text)
	}

	// The server refuses an offset past the bound, by a second too.
	for _, offset := range []int{bound + 60, -bound - 60, bound + 1, -bound - 1} {
		at := time.Date(2026, 8, 19, 12, 0, 0, 0, time.FixedZone("Offset", offset))
		_, err := neo4jdriver.ExecuteQuery(ctx, isolatedDriver(t), "RETURN $v AS v",
			map[string]any{"v": at}, neo4jdriver.EagerResultTransformer)
		assert.True(t, neo4jdriver.IsNeo4jError(err), "an offset of %d seconds: the server answered %v; want its own refusal, or the library's bound of 18 hours is no longer the server's", offset, err)
	}
	for _, text := range []string{"2026-08-19T12:00:00+18:01", "2026-08-19T12:00:00-18:01"} {
		_, err := n4j.CoerceParams(map[string]any{"v": text}, n4j.ParamTypes{"v": schematest.Constraint(t, "Timestamp")})
		assert.ErrorIs(t, err, n4j.ErrUnrepresentable, text)
	}
}

// coerceTimestamp returns what CoerceParams sends for raw at a Timestamp.
func coerceTimestamp(t *testing.T, raw any) any {
	t.Helper()
	params, err := n4j.CoerceParams(map[string]any{"v": raw}, n4j.ParamTypes{"v": schematest.Constraint(t, "Timestamp")})
	require.NoError(t, err, "%v", raw)
	return params["v"]
}
