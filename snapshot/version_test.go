package snapshot

import (
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diag"
)

func detailValue(iss diag.Issue, key string) (string, bool) {
	for _, d := range iss.Details() {
		if d.Key == key {
			return d.Value, true
		}
	}
	return "", false
}

func TestVersionConstants_Pinned(t *testing.T) {
	require.Equal(t, 4, currentVersion, "currentVersion is 4 since the types table was keyed by schema name")
	require.Equal(t, currentVersion, minReadableVersion,
		"minReadableVersion is DERIVED from currentVersion: this package reads only the version it writes, and two independent literals let a bump widen the accept range by accident")
}

func TestAcceptVersion_OnlyV4Accepted(t *testing.T) {
	iss, ok := acceptVersion(4, minReadableVersion, currentVersion)
	require.True(t, ok, "the reader must accept a v4 document")
	require.Equal(t, diag.Issue{}, iss)

	for _, v := range []int{0, 1, 2, 3, 99} {
		t.Run(strconv.Itoa(v), func(t *testing.T) {
			iss, ok := acceptVersion(v, minReadableVersion, currentVersion)
			require.False(t, ok, "version %d must be rejected", v)
			require.Equal(t, diag.E_SNAPSHOT_UNSUPPORTED_VERSION, iss.Code())
			require.Contains(t, iss.Message(), "supported: 4",
				"reject message names the supported version")
			got, found := detailValue(iss, diag.DetailKeyVersion)
			require.True(t, found, "version detail should be present")
			require.Equal(t, strconv.Itoa(v), got)
		})
	}
}

// The bounds [2, 2] stand in for an older reader.
func TestAcceptVersion_OlderReaderRejectsNewerFile(t *testing.T) {
	iss, ok := acceptVersion(3, 2, 2)
	require.False(t, ok, "an older reader must reject a v3 document")
	require.Equal(t, diag.E_SNAPSHOT_UNSUPPORTED_VERSION, iss.Code())
	require.Equal(t, diag.Error, iss.Severity())

	require.Contains(t, iss.Message(), "3", "message should name observed version")
	require.Contains(t, iss.Message(), "supported: 2",
		"singular-bound message should read 'supported: 2'")

	got, found := detailValue(iss, diag.DetailKeyVersion)
	require.True(t, found, "version detail should be present")
	require.Equal(t, "3", got)
}

func TestAcceptVersion_RangeMessageFormats(t *testing.T) {
	iss, ok := acceptVersion(99, 2, 3)
	require.False(t, ok)
	require.Contains(t, iss.Message(), "[2, 3]",
		"multi-bound message should name the range")

	iss, ok = acceptVersion(5, 2, 2)
	require.False(t, ok)
	require.Contains(t, iss.Message(), "supported: 2")
	require.NotContains(t, iss.Message(), "[2, 2]",
		"singular-bound message should not use brackets")
}
