//go:build neo4j_integration

package integration

import (
	"context"
	"testing"
	"time"

	neo4jdriver "github.com/neo4j/neo4j-go-driver/v6/neo4j"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	n4j "github.com/simon-lentz/yammm/neo4j"
	"github.com/simon-lentz/yammm/schema"
)

// A driver before v6.4.0 truncated a dbtype.Date's day number toward zero, so a pre-1970 instant with a time
// of day arrived a day late. The conversion is the driver's, so only a server shows it.
func TestCoerceDate_ServerStoresTheWallClockDate(t *testing.T) {
	ctx := context.Background()
	d := driver(t)

	s, res := schema.LoadString(ctx,
		"schema \"dt\"\n\ntype Ev {\n\tid String primary\n\ton_date Date\n}\n", "dt.yammm")
	require.False(t, s.IsZero(), "load schema: %s", res)
	typ, ok := s.Type("Ev")
	require.True(t, ok, "no type Ev")
	prop, ok := typ.Property("on_date")
	require.True(t, ok, "no property on_date")

	for _, tc := range []struct {
		name string
		in   time.Time
		want string
	}{
		{"pre-1970 with a time of day", time.Date(1969, 7, 20, 18, 0, 0, 0, time.UTC), "1969-07-20"},
		{"pre-1970 at midnight", time.Date(1969, 7, 20, 0, 0, 0, 0, time.UTC), "1969-07-20"},
		{"the epoch itself", time.Date(1970, 1, 1, 13, 0, 0, 0, time.UTC), "1970-01-01"},
		{"post-1970 with a time of day", time.Date(2001, 7, 20, 18, 0, 0, 0, time.UTC), "2001-07-20"},
	} {
		params, err := n4j.CoerceParams(map[string]any{"v": tc.in}, n4j.ParamTypes{"v": prop.Constraint()})
		require.NoError(t, err, tc.name)
		out, err := neo4jdriver.ExecuteQuery(ctx, d, "RETURN toString($v) AS stored",
			params, neo4jdriver.EagerResultTransformer)
		require.NoError(t, err, tc.name)
		assert.Equal(t, tc.want, out.Records[0].AsMap()["stored"], tc.name)
	}
}
