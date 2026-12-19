package cli_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/cli"
)

// On Linux a removed working directory with PWD unset has no name, so a path that climbs out of it does not
// resolve.
func TestCheckRewrite_LeavesAPathThatDoesNotResolveToTheRead(t *testing.T) {
	const path = "../s.yammm"
	wd := filepath.Join(t.TempDir(), "gone")
	require.NoError(t, os.Mkdir(wd, 0o700))
	t.Chdir(wd)
	t.Setenv("PWD", "")
	require.NoError(t, os.Remove(wd))
	_, err := cli.HostPath(path)
	require.Error(t, err, "the case needs a path that does not resolve")
	require.NoError(t, cli.CheckRewrite(path, path))
}
