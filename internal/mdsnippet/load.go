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

// syntheticRoot is the root every block loads under. It names no host
// directory, so a load reads nothing from disk.
const syntheticRoot = "snippet://docs"

// entryKey is the source key of the block itself under [syntheticRoot].
const entryKey = "snippet.yammm"

// loadResult is what one load of a block drew.
type loadResult struct {
	// failures holds the issues that failed the load, at Error or Fatal.
	failures []diag.Issue
	// all holds every issue the load drew, at any severity.
	all []diag.Issue
}

// load loads text as an in-memory entry and collects every issue the load
// draws. Each file text imports is an empty schema, so the block draws the
// errors of its own lines alone.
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
			// A load that fails without a result names no code: the block
			// draws one synthetic failure that matches no documented code.
			iss := diag.NewIssue(diag.Fatal, diag.E_INTERNAL, err.Error()).Build()
			return loadResult{failures: []diag.Issue{iss}, all: []diag.Issue{iss}}
		}
		res.failures = slices.Collect(re.Result.Errors())
		issues.Merge(re.Result)
	}
	res.all = slices.Collect(issues.Result().Issues())
	return res
}

// siblings returns an empty schema for each file text imports under
// [syntheticRoot], keyed as the loader resolves it from [entryKey]
// ([source.SyntheticImportKey]). An import the loader refuses, such as one
// that climbs out of the root, gets none and draws the loader's refusal. Each
// stand-in's schema name is the file's base name when that is an identifier
// no other schema of the load holds, the entry's own included, and otherwise
// imported<N> for the first N, counting up from one more than the stand-ins
// already named, whose name is free.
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
