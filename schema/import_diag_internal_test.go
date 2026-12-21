package schema

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/diagnostic"
)

// The root's identity can already end in the "/" that joins the marker to it.
func TestModuleRootClause_DiscoveredNamesTheMarkerUnderTheRoot(t *testing.T) {
	t.Parallel()

	for _, row := range []struct{ root, want string }{
		{"/proj", "module root /proj, discovered from /proj/yammm.mod"},
		{"/", "module root /, discovered from /yammm.mod"},
		{"C:/proj", "module root C:/proj, discovered from C:/proj/yammm.mod"},
		{"C:/", "module root C:/, discovered from C:/yammm.mod"},
		{"//server/share/", "module root //server/share/, discovered from //server/share/yammm.mod"},
		{"//server/share/proj", "module root //server/share/proj, discovered from //server/share/proj/yammm.mod"},
	} {
		assert.Equal(t, row.want, moduleRootClause(row.root, diagnostic.ModuleRootDiscovered), row.root)
	}
}
