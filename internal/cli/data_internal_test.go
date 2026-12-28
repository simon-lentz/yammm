package cli

import (
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
)

func TestSourceName_IsThePathFromTheRootWhereOneExists(t *testing.T) {
	t.Parallel()
	id := func(p string) location.SourceID {
		return yammmtest.Must(location.SourceIDFromPath(p))
	}
	file := func(p string) location.SourceID { return id(yammmtest.HostAbs(p)) }
	for name, c := range map[string]struct {
		data, root location.SourceID
		want       string
	}{
		"under the root":        {file("/m/in/d.json"), file("/m"), "in/d.json"},
		"outside the root":      {file("/m/in/d.json"), file("/m/schemas"), "../in/d.json"},
		"no path from the root": {file("/m/in/d.json"), location.SourceID{}, "d.json"},
	} {
		assert.Equal(t, c.want, sourceName(c.data, c.root), name)
	}
	if runtime.GOOS != "windows" {
		for _, stream := range []string{"/dev/stdin", "/dev/fd/0"} {
			assert.Equal(t, stream, sourceName(id(stream), file("/m")))
		}
	}
}
