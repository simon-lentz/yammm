package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime/debug"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestVersionFrom(t *testing.T) {
	t.Parallel()
	stamped := func(v string) *debug.BuildInfo { return &debug.BuildInfo{Main: debug.Module{Version: v}} }
	const pseudo = "v0.9.2-0.20260727120000-abcdef123456"
	for name, tt := range map[string]struct {
		ldflags string
		info    *debug.BuildInfo
		ok      bool
		want    string
	}{
		"ldflags wins over build info":              {"v0.10.0", stamped("v0.9.1"), true, "v0.10.0"},
		"ldflags wins with no build info":           {"v0.10.0", nil, false, "v0.10.0"},
		"dev falls back to the stamped tag":         {"dev", stamped("v0.10.0"), true, "v0.10.0"},
		"empty falls back to the stamped tag":       {"", stamped("v0.10.0"), true, "v0.10.0"},
		"dev falls back to the pseudo-version":      {"dev", stamped(pseudo), true, pseudo},
		"(devel) carries no information":            {"dev", stamped("(devel)"), true, "dev"},
		"an empty main version carries none either": {"dev", stamped(""), true, "dev"},
		"no build info keeps dev":                   {"dev", nil, false, "dev"},
		"nil build info despite ok keeps dev":       {"dev", nil, true, "dev"},
	} {
		assert.Equal(t, tt.want, versionFrom(tt.ldflags, tt.info, tt.ok), name)
	}
}

func TestResolveVersion_NeverEmpty(t *testing.T) {
	t.Parallel()
	assert.NotEmpty(t, resolveVersion(""))
}

// The plugin, the editor extension and its lock file, which states the version twice, are released at one
// version.
func TestVersionSites_HoldOneVersion(t *testing.T) {
	t.Parallel()
	type manifest struct {
		Version  string
		Packages map[string]struct{ Version string }
	}
	read := func(path string) manifest {
		data, err := os.ReadFile(filepath.Join("../..", path))
		require.NoError(t, err)
		var m manifest
		require.NoError(t, json.Unmarshal(data, &m), path)
		return m
	}
	lock := read("editors/vscode/package-lock.json")
	want := read("claude-plugin/.claude-plugin/plugin.json").Version
	require.NotEmpty(t, want)
	assert.Equal(t, want, read("editors/vscode/package.json").Version)
	assert.Equal(t, want, lock.Version)
	assert.Equal(t, want, lock.Packages[""].Version)
}
