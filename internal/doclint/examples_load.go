package doclint

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/internal/module"
	"github.com/simon-lentz/yammm/internal/parse"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

// syntheticRoot names no host directory, so a load reads nothing from disk.
const syntheticRoot = "snippet://docs"

const entryKey = "snippet.yammm"

type loadedExample struct {
	failures []diagnostic.Issue
	all      []diagnostic.Issue
}

// loadExample loads text as an in-memory entry and collects every issue the load draws.
func loadExample(text string) loadedExample {
	sources := siblings(text)
	sources[entryKey] = []byte(text)

	issues := diagnostic.NewCollector(diagnostic.NoLimit)
	_, err := schema.LoadSourcesWithEntry(context.Background(), sources, entryKey,
		schema.WithSyntheticRoot(syntheticRoot), schema.WithWarnings(issues.Collect))

	var res loadedExample
	if err != nil {
		// With a synthetic root alone, every failure is a *diagnostic.ResultError.
		re, _ := errors.AsType[*diagnostic.ResultError](err)
		res.failures = slices.Collect(re.Result.Errors())
		issues.Merge(re.Result)
	}
	res.all = slices.Collect(issues.Result().Issues())
	return res
}

// siblings returns an empty schema for each file text imports, keyed as the loader resolves it
// ([module.SyntheticImportKey]). Each is named for its file, or imported<N> when that name is taken or is no
// identifier.
func siblings(text string) map[string][]byte {
	file, _ := parse.Parse([]byte(text), location.SourceID{})
	out := make(map[string][]byte, len(file.Imports)+1)
	names := map[string]bool{file.Name: true}
	for _, imp := range file.Imports {
		if imp.PathRefused || imp.Path == "" {
			continue
		}
		key, err := module.SyntheticImportKey(entryKey, imp.Path)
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
