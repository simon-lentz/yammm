package location

import (
	"path/filepath"
	"testing"

	"golang.org/x/text/unicode/norm"

	"github.com/simon-lentz/yammm/internal/yammmtest"
)

// diskSpelling reads directory listings and shares no code with the resolver.
func diskSpelling(t *testing.T, p string) string {
	t.Helper()
	spelled, err := yammmtest.DiskSpelling(p)
	if err != nil {
		t.Fatal(err)
	}
	return spelled
}

func identityForm(host string) string {
	return norm.NFC.String(filepath.ToSlash(host))
}
