package buildversion_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// versionSites are the in-tree files the release policy holds at one version. The release workflow holds the
// tag.
var versionSites = []struct {
	path string
	keys [][]string // JSON paths to every version field in that file
}{
	{
		path: filepath.Join("claude-plugin", ".claude-plugin", "plugin.json"),
		keys: [][]string{{"version"}},
	},
	{
		path: filepath.Join("editors", "vscode", "package.json"),
		keys: [][]string{{"version"}},
	},
	{
		// npm writes the version twice.
		path: filepath.Join("editors", "vscode", "package-lock.json"),
		keys: [][]string{{"version"}, {"packages", "", "version"}},
	},
}

func TestVersionLockstep_EveryInTreeSiteAgrees(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)

	seen := map[string][]string{} // version -> the sites reporting it
	read := map[string]bool{}
	for _, site := range versionSites {
		if read[site.path] {
			t.Errorf("%s is listed twice, so another site goes unread", site.path)
		}
		read[site.path] = true
		full := filepath.Join(root, site.path)
		raw, err := os.ReadFile(full)
		if err != nil {
			t.Fatalf("read %s: %v", site.path, err)
		}
		var doc map[string]any
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("parse %s: %v", site.path, err)
		}
		for _, key := range site.keys {
			v, err := lookupString(doc, key)
			if err != nil {
				t.Fatalf("%s: %v", site.path, err)
			}
			label := site.path
			if len(key) > 1 {
				label += " (nested)"
			}
			seen[v] = append(seen[v], label)
		}
	}

	if len(seen) != 1 {
		t.Errorf("version sites disagree: %v", seen)
	}
}

func lookupString(doc map[string]any, key []string) (string, error) {
	var cur any = doc
	for _, k := range key {
		m, ok := cur.(map[string]any)
		if !ok {
			return "", &lookupError{key: key, reason: "not an object at " + k}
		}
		cur, ok = m[k]
		if !ok {
			return "", &lookupError{key: key, reason: "missing key " + k}
		}
	}
	s, ok := cur.(string)
	if !ok {
		return "", &lookupError{key: key, reason: "not a string"}
	}
	return s, nil
}

type lookupError struct {
	key    []string
	reason string
}

func (e *lookupError) Error() string {
	return "version lookup " + filepath.Join(e.key...) + ": " + e.reason
}

func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found above the test's working directory")
		}
		dir = parent
	}
}
