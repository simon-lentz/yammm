package location

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// An identity on a drive or a network share arises only on Windows, so the rows build it directly and every
// host checks Rel's volume rule.
func TestSourceID_Rel_AcrossVolumes(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, id, base, want string
		ok                   bool
	}{
		{"drive", "C:/r/a.yammm", "C:/s", "../r/a.yammm", true},
		{"drive root", "C:/a.yammm", "C:/", "a.yammm", true},
		{"other drive", "D:/r/a.yammm", "C:/r", "", false},
		{"share", "//srv/sh/a/b.yammm", "//srv/sh/c", "../a/b.yammm", true},
		{"share root", "//srv/sh/a.yammm", "//srv/sh/", "a.yammm", true},
		{"other share", "//srv/other/a.yammm", "//srv/sh", "", false},
		{"other share below its root", "//srv/other/a.yammm", "//srv/sh/c", "", false},
		{"other server", "//other/sh/a.yammm", "//srv/sh", "", false},
		{"share against local", "//srv/sh/a.yammm", "/srv/sh", "", false},
		{"local against share", "/srv/sh/a.yammm", "//srv/sh", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, ok := SourceID{cp: canonicalPath{path: tc.id}}.Rel(SourceID{cp: canonicalPath{path: tc.base}})
			assert.Equal(t, tc.want, got)
			assert.Equal(t, tc.ok, ok)
		})
	}
}
