package location_test

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/text/unicode/norm"

	"github.com/simon-lentz/yammm/internal/yammmtest"
)

// diskIdentity returns the identity of p, which must exist, built from directory listings that share no code
// with the resolver.
func diskIdentity(t *testing.T, p string) string {
	t.Helper()
	spelled, err := yammmtest.DiskSpelling(p)
	require.NoError(t, err)
	return norm.NFC.String(filepath.ToSlash(spelled))
}
