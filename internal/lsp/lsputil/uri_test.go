package lsputil_test

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/lsp/lsputil"
	"github.com/simon-lentz/yammm/internal/yammmtest"
)

func TestURIToPath_AndPathToURI_FollowThisHost(t *testing.T) {
	t.Parallel()
	path, uri := yammmtest.HostAbs("/foo/bar baz.yammm"), yammmtest.FileURI("/foo/bar%20baz.yammm")
	assert.Equal(t, uri, lsputil.PathToURI(path))
	back, err := lsputil.URIToPath(uri)
	require.NoError(t, err)
	assert.Equal(t, path, back)
}

func TestPathToURI_MakesARelativePathAbsolute(t *testing.T) {
	t.Parallel()
	abs, err := filepath.Abs("a.yammm")
	require.NoError(t, err)
	assert.Equal(t, lsputil.PathToURI(abs), lsputil.PathToURI("a.yammm"))
}
