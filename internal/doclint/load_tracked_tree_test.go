package doclint

import (
	"strings"
	"testing"
)

func TestBuildContext_IsPinned(t *testing.T) {
	t.Parallel()
	ctx := buildContext()
	if ctx.GOOS != "linux" || ctx.GOARCH != "amd64" {
		t.Errorf("buildContext() = %s/%s, want a pinned linux/amd64", ctx.GOOS, ctx.GOARCH)
	}
}

// A dropped test file takes with it the regression anchors that doc comments name.
func TestLoad_ReadsATaggedTestFile(t *testing.T) {
	t.Parallel()
	m, err := Load("../..")
	if err != nil {
		t.Fatalf("loading the module: %v", err)
	}
	// Every file of neo4j/integration is a test file behind a build tag.
	integration := packageAt(t, m, "neo4j/integration")
	if _, ok := integration.names["TestMain"]; !ok {
		t.Error("TestMain is not in the loaded name set: a tagged test file was excluded")
	}
}

func packageAt(t *testing.T, m *Module, suffix string) *Package {
	t.Helper()
	for _, p := range m.Packages {
		if strings.HasSuffix(p.Dir, suffix) {
			return p
		}
	}
	t.Fatalf("no package under a directory ending %q was loaded", suffix)
	return nil
}
