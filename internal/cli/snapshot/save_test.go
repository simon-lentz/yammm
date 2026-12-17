package snapshot

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A scan for .ys files cannot find a file no name reaches, however the descriptor's file was once named.
func TestSave_ADescriptorOfAnUnlinkedFileWarnsOnTheExtension(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no descriptor paths")
	}
	for name, recreate := range map[string]bool{"unlinked": false, "unlinked and re-created": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := filepath.Join(t.TempDir(), "out.ys")
			held, err := os.Create(p)
			require.NoError(t, err)
			defer held.Close()
			require.NoError(t, os.Remove(p))
			if recreate {
				require.NoError(t, os.WriteFile(p, nil, 0o600))
			}
			out := fmt.Sprintf("/dev/fd/%d", held.Fd())
			cmd := New()
			var stderr bytes.Buffer
			cmd.SetOut(io.Discard)
			cmd.SetErr(&stderr)
			cmd.SetArgs([]string{"save", "-o", out, "../../../cmd/yammm/testdata/valid.yammm", "../../../cmd/yammm/testdata/data.json"})
			require.NoError(t, cmd.ExecuteContext(t.Context()), "stderr:\n%s", stderr.String())
			assert.Contains(t, stderr.String(), "W_SNAPSHOT_PATH_EXTENSION", "-o %s", out)
		})
	}
}
