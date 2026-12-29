package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Claude Code gives each command of hooks.json to a shell, and a user's plugin directory can have a space in its path.
func TestPluginHooks(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("the hooks are shell scripts")
	}
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("the validation hook needs jq")
	}
	root := filepath.Join(t.TempDir(), "plugin root")
	require.NoError(t, os.CopyFS(root, os.DirFS("../../claude-plugin")))
	data, err := os.ReadFile(filepath.Join(root, "hooks", "hooks.json"))
	require.NoError(t, err)
	var config struct {
		Hooks map[string][]struct {
			Hooks []struct{ Command string }
		}
	}
	require.NoError(t, json.Unmarshal(data, &config))

	run := func(t *testing.T, event, input string, env ...string) string {
		t.Helper()
		require.Len(t, config.Hooks[event], 1)
		require.Len(t, config.Hooks[event][0].Hooks, 1)
		cmd := exec.CommandContext(t.Context(), "sh", "-c", config.Hooks[event][0].Hooks[0].Command) //nolint:gosec // the command is the plugin's own
		cmd.Env = append(append(os.Environ(), "CLAUDE_PLUGIN_ROOT="+root), env...)
		cmd.Stdin = strings.NewReader(input)
		var stderr strings.Builder
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		require.NoError(t, err, stderr.String())
		return string(out)
	}
	// Claude Code matches the names of the members exactly, and a struct would not.
	messages := func(t *testing.T, event, out string) (user, claude any) {
		t.Helper()
		var parsed map[string]any
		require.NoError(t, json.Unmarshal([]byte(out), &parsed), out)
		output, _ := parsed["hookSpecificOutput"].(map[string]any)
		assert.Equal(t, event, output["hookEventName"])
		return parsed["systemMessage"], output["additionalContext"]
	}

	for name, tt := range map[string]struct{ file, content, want string }{
		"an error": {"error.yammm", "schema \"s\"\n\ntype A {\n\tname String\n}\n", "E_NO_PRIMARY_KEY"},
		"a warning alone": {
			"warning.yammm",
			"schema \"s\"\n\nabstract type A {\n\tname String @index\n}\n\ntype B extends A {\n\tid UUID primary\n\tname String\n}\n",
			"W_ANNOTATION_SHADOWED",
		},
		"a clean schema":  {"clean.yammm", "schema \"s\"\n\ntype A {\n\tid UUID primary\n}\n", ""},
		"no yammm schema": {"notes.md", "type A {", ""},
	} {
		t.Run("an edit with "+name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), tt.file)
			require.NoError(t, os.WriteFile(path, []byte(tt.content), 0o600))
			input, err := json.Marshal(map[string]any{"tool_input": map[string]string{"file_path": path}})
			require.NoError(t, err)
			out := run(t, "PostToolUse", string(input))
			if tt.want == "" {
				assert.Empty(t, out)
				return
			}
			_, claude := messages(t, "PostToolUse", out)
			assert.Contains(t, claude, tt.want)
		})
	}

	data, err = os.ReadFile(filepath.Join(root, ".claude-plugin", "plugin.json"))
	require.NoError(t, err)
	var manifest struct{ Version string }
	require.NoError(t, json.Unmarshal(data, &manifest))
	for name, tt := range map[string]struct{ version, want string }{
		"no yammm":                {"", "yammm command is not installed"},
		"an older yammm":          {"v0.1.0", "is older"},
		"a newer yammm":           {"v99.0.0", "is newer"},
		"a build with no version": {"dev", "cannot be compared"},
		"a build from a checkout": {"v99.0.1-0.20260102030405-0123456789ab+dirty", "cannot be compared"},
		"the yammm of the plugin": {"v" + manifest.Version, ""},
		"a version with a quote":  {`v0.1.0"\`, "is older"},
	} {
		t.Run("a session with "+name, func(t *testing.T) {
			t.Parallel()
			path := "PATH=/usr/bin:/bin"
			if tt.version != "" {
				dir := t.TempDir()
				script := "#!/bin/sh\necho 'yammm version " + tt.version + "'\n"
				require.NoError(t, os.WriteFile(filepath.Join(dir, "yammm"), []byte(script), 0o700)) //nolint:gosec // the hook runs it
				path = "PATH=" + dir + string(os.PathListSeparator) + os.Getenv("PATH")
			}
			out := run(t, "SessionStart", "{}", path)
			if tt.want == "" {
				assert.Empty(t, out)
				return
			}
			user, claude := messages(t, "SessionStart", out)
			assert.Contains(t, user, tt.want)
			assert.Equal(t, user, claude)
		})
	}
}
