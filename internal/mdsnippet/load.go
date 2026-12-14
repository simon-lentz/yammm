package mdsnippet

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/parse"
	"github.com/simon-lentz/yammm/internal/source"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

// syntheticRoot names no host directory, so a load reads nothing from disk.
const syntheticRoot = "snippet://docs"

const entryKey = "snippet.yammm"

type loadResult struct {
	failures []diag.Issue
	all      []diag.Issue
}

// load loads text as an in-memory entry and collects every issue the load draws.
func load(text string) loadResult {
	sources := siblings(text)
	sources[entryKey] = []byte(text)

	issues := diag.NewCollector(diag.NoLimit)
	_, err := schema.LoadSourcesWithEntry(context.Background(), sources, entryKey,
		schema.WithSyntheticRoot(syntheticRoot), schema.WithWarnings(issues.Collect))

	var res loadResult
	if err != nil {
		re, ok := errors.AsType[*diag.ResultError](err)
		if !ok {
			// The synthetic failure matches no documented code.
			iss := diag.NewIssue(diag.Fatal, diag.E_INTERNAL, err.Error()).Build()
			return loadResult{failures: []diag.Issue{iss}, all: []diag.Issue{iss}}
		}
		res.failures = slices.Collect(re.Result.Errors())
		issues.Merge(re.Result)
	}
	res.all = slices.Collect(issues.Result().Issues())
	return res
}

// siblings returns an empty schema for each file text imports, keyed as the loader resolves it
// ([source.SyntheticImportKey]). Each is named for its file, or imported<N> when that name is taken or is no
// identifier.
func siblings(text string) map[string][]byte {
	file, _ := parse.Parse([]byte(text), location.SourceID{})
	out := make(map[string][]byte, len(file.Imports)+1)
	names := map[string]bool{file.Name: true}
	for _, imp := range file.Imports {
		if imp.PathRefused || imp.Path == "" {
			continue
		}
		key, err := source.SyntheticImportKey(entryKey, imp.Path)
		if err != nil || key == entryKey {
			continue
		}
		if _, ok := out[key]; ok {
			continue
		}
		name := strings.TrimSuffix(path.Base(key), ".yammm")
		for n := len(out) + 1; !parse.IsIdentifier(name) || names[name]; n++ {
			name = fmt.Sprintf("imported%d", n)
		}
		names[name] = true
		out[key] = fmt.Appendf(nil, "schema %q\n", name)
	}
	return out
}
