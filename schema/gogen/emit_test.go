package gogen_test

import (
	"errors"
	"fmt"
	"go/ast"
	"go/build"
	"go/build/constraint"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/module"
	"github.com/simon-lentz/yammm/internal/raceskip"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/schema/gogen"
)

// schemaOf returns a schema that declares one type and an association to a type of each import. An import is its path,
// then the type's name.
func schemaOf(name, typ string, imports ...string) string {
	var head, body strings.Builder
	for i, imp := range imports {
		importPath, target, _ := strings.Cut(imp, " ")
		fmt.Fprintf(&head, "import \"%s\" as i%d\n", importPath, i)
		fmt.Fprintf(&body, "\t--> TO_%d (one) i%d.%s\n", i, i, target)
	}
	return "schema \"" + name + "\"\n\n" + head.String() + "\ntype " + typ + " {\n\tid String primary\n" + body.String() + "}\n"
}

// layout is a directory of schemas with one entry. Its names are slash paths under the directory.
type layout struct {
	files map[string]string
	links map[string]string // a link's name to its target, relative to the link
	entry string            // "main.yammm" when empty
	root  string            // the module root, "." for the directory. When empty, the files load from memory with no root.
}

// load writes l under a directory whose name holds a no-break space and loads its entry. It returns the directory's
// identity.
func (l layout) load(t *testing.T) (schema.Schema, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "r\u00a0s")
	inMemory := map[string][]byte{}
	for name, text := range l.files {
		file := filepath.Join(dir, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(file), 0o750))
		require.NoError(t, os.WriteFile(file, []byte(text), 0o600))
		inMemory[file] = []byte(text)
	}
	for name, target := range l.links {
		if err := os.Symlink(filepath.FromSlash(target), filepath.Join(dir, filepath.FromSlash(name))); err != nil {
			t.Skipf("the host makes no symbolic link: %v", err)
		}
	}
	id, err := location.SourceIDFromPath(dir)
	require.NoError(t, err)
	entry := l.entry
	if entry == "" {
		entry = "main.yammm"
	}
	entry = filepath.Join(dir, filepath.FromSlash(entry))
	var s schema.Schema
	if l.root == "" {
		s, err = schema.LoadSourcesWithEntry(t.Context(), inMemory, entry, schema.WithSourcesOnly(true))
	} else {
		s, err = schema.Load(t.Context(), entry, schema.WithModuleRoot(filepath.Join(dir, filepath.FromSlash(l.root))))
	}
	require.NoError(t, err)
	return s, id.String()
}

// linkedImport's import resolves to real/dep.yammm, a path the re-load never asks for.
func linkedImport() layout {
	return layout{
		files: map[string]string{
			"a/b/main.yammm": schemaOf("main", "M", "lib/dep D"),
			"real/dep.yammm": schemaOf("dep", "D"),
		},
		links: map[string]string{"lib": "real"},
		entry: "a/b/main.yammm",
		root:  ".",
	}
}

func TestMarshal_KeysEachSourceAsTheReloadAsksForIt(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		layout
		want []string // the store's keys, the entry's first
	}{
		"an import through a linked directory": {linkedImport(), []string{"a/b/main.yammm", "lib/dep.yammm"}},
		"one key by two import texts": {layout{
			files: map[string]string{
				"main.yammm":    schemaOf("main", "M", "lib/dep D", "lib/x X"),
				"lib/x.yammm":   schemaOf("x", "X", "./dep D"),
				"lib/dep.yammm": schemaOf("dep", "D"),
			},
			root: ".",
		}, []string{"main.yammm", "lib/dep.yammm", "lib/x.yammm"}},
		"a root whose name is decomposed": {layout{
			files: map[string]string{
				"cafe\u0301/main.yammm":    schemaOf("main", "M", "lib/dep D"),
				"cafe\u0301/lib/dep.yammm": schemaOf("dep", "D"),
			},
			entry: "cafe\u0301/main.yammm",
			root:  "cafe\u0301",
		}, []string{"main.yammm", "lib/dep.yammm"}},
		"an entry outside the module root": {layout{
			files: map[string]string{
				"app/main.yammm":    schemaOf("main", "M", "lib/dep D"),
				"mod/lib/dep.yammm": schemaOf("dep", "D"),
			},
			entry: "app/main.yammm",
			root:  "mod",
		}, []string{"../app/main.yammm", "lib/dep.yammm"}},
		"no root, an import above the entry's directory": {layout{
			files: map[string]string{
				"app/main.yammm": schemaOf("main", "M", "./dep D", "../up/dep U"),
				"app/dep.yammm":  schemaOf("dep", "D"),
				"up/dep.yammm":   schemaOf("up", "U"),
			},
			entry: "app/main.yammm",
		}, []string{"app/main.yammm", "app/dep.yammm", "up/dep.yammm"}},
		"no root, an import that leaves the entry's directory and returns": {layout{
			files: map[string]string{
				"app/main.yammm": schemaOf("main", "M", "../app/dep D"),
				"app/dep.yammm":  schemaOf("dep", "D"),
			},
			entry: "app/main.yammm",
		}, []string{"app/main.yammm", "app/dep.yammm"}},
		"no root, a source outside that nothing imports": {layout{
			files: map[string]string{
				"app/main.yammm":        schemaOf("main", "M"),
				"elsewhere/far/x.yammm": schemaOf("x", "X"),
			},
			entry: "app/main.yammm",
		}, []string{"main.yammm", "../elsewhere/far/x.yammm"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s, _ := tc.load(t)
			assertKeys(t, s, tc.want)
		})
	}
}

// assertKeys holds the keys of s's embedded store to want, the entry's first, and re-loads the store.
func assertKeys(t *testing.T, s schema.Schema, want []string) {
	t.Helper()
	got := reload(t, marshal(t, s), s)
	assert.Equal(t, want[0], got.entry)
	assert.ElementsMatch(t, want, slices.Collect(maps.Keys(got.sources)))
}

func TestMarshal_EmbedsASourceAsItIsWritten(t *testing.T) {
	t.Parallel()
	const src = "schema   \"s\"\ntype T{\n  id   String primary // c  \n\n\n  name String }"
	s := loadString(t, src)
	assert.Equal(t, map[string][]byte{"gen.yammm": []byte(src)}, reload(t, marshal(t, s), s).sources)
}

func TestMarshal_KeysSourcesInMemoryByTheirNames(t *testing.T) {
	t.Parallel()
	sources := contents(map[string]string{
		"app/main.yammm": schemaOf("main", "M", "../lib/dep D"),
		"lib/dep.yammm":  schemaOf("dep", "D"),
		"../up.yammm":    schemaOf("up", "U"),
	})
	for _, root := range []schema.Option{schema.WithModuleRoot(t.TempDir()), schema.WithSyntheticRoot("embedded://gen")} {
		s, err := schema.LoadSourcesWithEntry(t.Context(), sources, "app/main.yammm", schema.WithSourcesOnly(true), root)
		require.NoError(t, err)
		assertKeys(t, s, []string{"app/main.yammm", "lib/dep.yammm", "../up.yammm"})
	}
}

// LoadString keeps the name it is given, so this is the one key that can be out of NFC.
func TestMarshal_KeysALoadStringSourceByItsBaseName(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]string{
		"person.yammm": "person.yammm", "dir/person.yammm": "person.yammm", `C:\schemas\person.yammm`: "person.yammm",
		`\\srv\share\person.yammm`: "person.yammm", "person": "person", "a": "a", "dir/a": "a",
		"cafe\u0301.yammm": "caf\u00e9.yammm",
	} {
		s, err := schema.LoadString(t.Context(), schemaOf("p", "P"), name)
		require.NoError(t, err)
		assertKeys(t, s, []string{want})
	}
	for _, name := range []string{".", "x/.", "..", "/"} {
		s, err := schema.LoadString(t.Context(), schemaOf("p", "P"), name)
		require.NoError(t, err)
		_, err = gogen.Marshal(s)
		assert.EqualError(t, err, fmt.Sprintf("gogen: source %q names no file, so it has no key; load it under a name ending in a file name", "string://"+name))
	}
}

// The entry is a link to a descriptor path, in a directory reached through a link.
func TestMarshal_KeysTheFilesBesideAnEntryThatLinksToADescriptor(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no descriptor paths")
	}
	top := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(top, "real"), 0o750))
	require.NoError(t, os.Symlink("real", filepath.Join(top, "linked")))
	held, err := os.CreateTemp(top, "held")
	require.NoError(t, err)
	defer held.Close()
	entry := filepath.Join(top, "linked", "main.yammm")
	require.NoError(t, os.Symlink(fmt.Sprintf("/dev/fd/%d", held.Fd()), entry))
	s, err := schema.LoadSourcesWithEntry(t.Context(), contents(map[string]string{
		entry: schemaOf("main", "M", "./dep D"),
		filepath.Join(top, "linked", "dep.yammm"): schemaOf("dep", "D"),
	}), entry, schema.WithSourcesOnly(true))
	require.NoError(t, err)
	assertKeys(t, s, []string{"main.yammm", "dep.yammm"})
}

// A wanted text names each source by its identity, quoted, so an unprintable rune in one is escaped.
func TestMarshal_RefusesASourceWithoutOneKeyOfItsOwn(t *testing.T) {
	t.Parallel()
	const twoKeys = "gogen: source %q is imported as %q by %q under the key %q and imported as %q by %q under the key %q; " +
		"an embedded model re-loads a source under one key, so import it by one path"
	for name, tc := range map[string]struct {
		layout
		want func(id func(string) string) string
	}{
		"a source imported by two paths": {layout{
			files: map[string]string{
				"main.yammm":     schemaOf("main", "M", "a A", "b B"),
				"a.yammm":        schemaOf("a", "A", "lib/dep D"),
				"b.yammm":        schemaOf("b", "B", "real/dep D"),
				"real/dep.yammm": schemaOf("dep", "D"),
			},
			links: map[string]string{"lib": "real"},
			root:  ".",
		}, func(id func(string) string) string {
			return fmt.Sprintf(twoKeys, id("real/dep.yammm"), "lib/dep", id("a.yammm"), "lib/dep.yammm", "real/dep", id("b.yammm"), "real/dep.yammm")
		}},
		// On load lib/x.yammm's import resolves from deep/real, and on re-load from lib.
		"two sources that take one key": {layout{
			files: map[string]string{
				"main.yammm":        schemaOf("main", "M", "dep D", "lib/x X"),
				"dep.yammm":         schemaOf("dep", "D"),
				"deep/real/x.yammm": schemaOf("x", "X", "../dep O"),
				"deep/dep.yammm":    schemaOf("other", "O"),
			},
			links: map[string]string{"lib": "deep/real"},
			root:  ".",
		}, func(id func(string) string) string {
			return fmt.Sprintf("gogen: sources %q (imported as \"dep\" by %q) and %q (imported as \"../dep\" by %q) both take the embedded key \"dep.yammm\"; "+
				"an embedded model holds one source per key", id("dep.yammm"), id("main.yammm"), id("deep/dep.yammm"), id("deep/real/x.yammm"))
		}},
		"an import that takes the entry's key": {layout{
			files: map[string]string{
				"main.yammm":         schemaOf("main", "M", "sub/x X"),
				"deep/other/x.yammm": schemaOf("x", "X", "../main N"),
				"deep/main.yammm":    schemaOf("m2", "N"),
			},
			links: map[string]string{"sub": "deep/other"},
			root:  ".",
		}, func(id func(string) string) string {
			return fmt.Sprintf("gogen: sources %q (the entry) and %q (imported as \"../main\" by %q) both take the embedded key \"main.yammm\"; "+
				"an embedded model holds one source per key", id("main.yammm"), id("deep/main.yammm"), id("deep/other/x.yammm"))
		}},
		"no root, two keys under every directory": {layout{
			files: map[string]string{
				"app/main.yammm": schemaOf("main", "M", "./a A", "./link D"),
				"app/a.yammm":    schemaOf("a", "A", "./dep D"),
				"app/dep.yammm":  schemaOf("dep", "D"),
			},
			links: map[string]string{"app/link.yammm": "dep.yammm"},
			entry: "app/main.yammm",
		}, func(id func(string) string) string {
			return fmt.Sprintf(twoKeys, id("app/dep.yammm"), "./link", id("app/main.yammm"), "link.yammm", "./dep", id("app/a.yammm"), "dep.yammm")
		}},
		// The entry's directory fails first, since an import climbs out of it.
		"no root, two keys under every wider directory": {layout{
			files: map[string]string{
				"a/main.yammm": schemaOf("main", "M", "../b/x X", "./y Y"),
				"a/y.yammm":    schemaOf("y", "Y", "../b/link X"),
				"b/x.yammm":    schemaOf("x", "X"),
			},
			links: map[string]string{"b/link.yammm": "x.yammm"},
			entry: "a/main.yammm",
		}, func(id func(string) string) string {
			return fmt.Sprintf(twoKeys, id("b/x.yammm"), "../b/x", id("a/main.yammm"), "b/x.yammm", "../b/link", id("a/y.yammm"), "b/link.yammm")
		}},
		// On re-load lib/x.yammm's import resolves to dep.yammm, the key of a source that nothing imports.
		"no root, an import that takes the key of a source nothing imports": {layout{
			files: map[string]string{
				"main.yammm":        schemaOf("main", "M", "./lib/x X"),
				"deep/real/x.yammm": schemaOf("x", "X", "../dep D"),
				"deep/dep.yammm":    schemaOf("dep", "D"),
				"dep.yammm":         schemaOf("other", "O"),
			},
			links: map[string]string{"lib": "deep/real"},
		}, func(id func(string) string) string {
			return fmt.Sprintf("gogen: sources %q (imported as \"../dep\" by %q) and %q (under the root) both take the embedded key \"dep.yammm\"; "+
				"an embedded model holds one source per key", id("deep/dep.yammm"), id("deep/real/x.yammm"), id("dep.yammm"))
		}},
		"an import whose key is not printable": {layout{
			files: map[string]string{
				"main.yammm":     schemaOf("main", "M", "./x\u00a0y D"),
				"x\u00a0y.yammm": schemaOf("dep", "D"),
			},
			root: ".",
		}, func(id func(string) string) string {
			return fmt.Sprintf("gogen: import %[1]q in %[2]q: import %[1]q: source key %[3]q: "+
				"location: synthetic source ID holds a character that does not print: %[3]q holds U+00A0", "./x\u00a0y", id("main.yammm"), "x\u00a0y.yammm")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s, dir := tc.load(t)
			got, err := gogen.Marshal(s)
			require.EqualError(t, err, tc.want(func(name string) string { return dir + "/" + name }))
			assert.Nil(t, got)
		})
	}
}

// The load refuses a key whose text is ".", so the key here is the root's absolute path.
func TestMarshal_RefusesASourceThatIsTheRoot(t *testing.T) {
	t.Parallel()
	root := filepath.Join(t.TempDir(), "r\u00a0s")
	require.NoError(t, os.Mkdir(root, 0o750))
	id, err := location.SourceIDFromPath(root)
	require.NoError(t, err)
	for entry, sources := range map[string]map[string]string{
		root:         {root: schemaOf("p", "P")},
		"main.yammm": {root: schemaOf("p", "P"), "main.yammm": schemaOf("main", "M")},
	} {
		s, err := schema.LoadSourcesWithEntry(t.Context(), contents(sources), entry, schema.WithSourcesOnly(true), schema.WithModuleRoot(root))
		require.NoError(t, err)
		_, err = gogen.Marshal(s)
		assert.EqualError(t, err, fmt.Sprintf("gogen: source %q has no key relative to the schema's root; "+
			"generated keys are never generation-machine paths: the source lies outside the root", id))
	}
}

func TestMarshal_RefusesADirectoryTheHostRefuses(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		rooted bool
		want   string
	}{
		"the entry's directory": {false, "gogen: the entry's directory %[1]q: not a directory"},
		"the module root":       {true, "gogen: module root %[1]q: resolve %[1]s: not a directory"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			top := t.TempDir()
			id, err := location.SourceIDFromPath(top)
			require.NoError(t, err)
			dir := filepath.FromSlash(id.String() + "/a/b")
			entry := filepath.Join(dir, "main.yammm")
			opts := []schema.Option{schema.WithSourcesOnly(true)}
			if tc.rooted {
				opts = append(opts, schema.WithModuleRoot(dir))
			}
			s, err := schema.LoadSourcesWithEntry(t.Context(), contents(map[string]string{entry: schemaOf("main", "M")}), entry, opts...)
			require.NoError(t, err)
			// A regular file now stands where the path names a directory.
			require.NoError(t, os.WriteFile(filepath.Join(top, "a"), nil, 0o600))
			_, err = gogen.Marshal(s)
			assert.EqualError(t, err, fmt.Sprintf(tc.want, dir))
		})
	}
}

// A source named as the entry's directory has no key there, so the search widens to a directory where another source's
// key holds a backslash. No wider directory removes that, so the refusal names it.
func TestMarshal_NamesTheRefusalNoWiderRootRemoves(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Windows reads a backslash in a file name as a separator")
	}
	dir := t.TempDir()
	entry := filepath.Join(dir, "a", "main.yammm")
	s, err := schema.LoadSourcesWithEntry(t.Context(), contents(map[string]string{
		entry:                           schemaOf("main", "M"),
		filepath.Join(dir, "a"):         schemaOf("s", "S"),
		filepath.Join(dir, `b\c.yammm`): schemaOf("bc", "B"),
	}), entry, schema.WithSourcesOnly(true))
	require.NoError(t, err)
	id, err := location.SourceIDFromPath(dir)
	require.NoError(t, err)
	_, err = gogen.Marshal(s)
	_, cause := module.NormalizeSyntheticKey(`b\c.yammm`)
	assert.EqualError(t, err, fmt.Sprintf("gogen: source %q has no key the re-load can read: %v", id.String()+`/b\c.yammm`, cause))
}

// The generator derives a key from a source's identity on disk, and the loader reads a key as text. A refusal names the
// source quoted.
func TestMarshal_AcceptsAndWritesTheKeysTheLoaderReads(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		entry    string
		accepted bool
		unixOnly bool // a name Windows cannot hold
	}{
		{"main.yammm", true, false},
		{"a/b/main.yammm", true, false},
		{"cafe\u0301/main.yammm", true, false},
		{"x y/main.yammm", true, false},
		{"\u212a:/main.yammm", false, true},
		{"x:y/main.yammm", true, true},
		{`a\b.yammm`, false, true},
		{`sub\x/main.yammm`, false, true},
		{"C:/main.yammm", false, true},
		{"./C:/main.yammm", false, true},
		{"a\nb.yammm", false, true},
		{"a\u202eb.yammm", false, false},
		{"a\u00a0b.yammm", false, false},
		{"a\u200eb.yammm", false, false},
	} {
		t.Run(strconv.Quote(tc.entry), func(t *testing.T) {
			t.Parallel()
			if tc.unixOnly && runtime.GOOS == "windows" {
				t.Skip("Windows cannot hold this name")
			}
			// Beside the entry, so the loader reads both keys by one rule.
			dep := tc.entry[:strings.LastIndex(tc.entry, "/")+1] + "dep.yammm"
			files := map[string]string{tc.entry: schemaOf("main", "M", "./dep D"), dep: schemaOf("dep", "D")}
			asText := func(sources map[string]string) (schema.Schema, error) {
				return schema.LoadSourcesWithEntry(t.Context(), contents(sources), tc.entry, schema.WithSourcesOnly(true), schema.WithSyntheticRoot(consumerRoot))
			}
			onDisk, dir := layout{files: files, entry: tc.entry, root: "."}.load(t)
			got, err := gogen.Marshal(onDisk)
			if !tc.accepted {
				_, cause := module.NormalizeSyntheticKey(strings.TrimPrefix(onDisk.SourceID().String(), dir+"/"))
				require.EqualError(t, err, fmt.Sprintf("gogen: source %q has no key the re-load can read: %v", onDisk.SourceID(), cause))
				require.Equal(t, errors.Is(cause, location.ErrAbsolutePathSourceID), errors.Is(err, location.ErrAbsolutePathSourceID))
				// Alone, since an import the key breaks would be refused too.
				_, err = asText(map[string]string{tc.entry: schemaOf("main", "M")})
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			text, err := asText(files)
			require.NoError(t, err)
			st := reload(t, got, onDisk)
			assert.Equal(t, text.SourceID().String(), consumerRoot+"/"+st.entry)
			imported := slices.Collect(text.Imports())[0].ResolvedSourceID().String()
			assert.Contains(t, st.sources, strings.TrimPrefix(imported, consumerRoot+"/"))
		})
	}
}

func TestMarshal_TheEmbeddedStoreReloads(t *testing.T) {
	t.Parallel()
	for _, name := range fixtures {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := loadFixture(t, name)
			reload(t, marshal(t, s), s)
		})
	}
}

func TestMarshal_DoesNotReadTheWorkingDirectory(t *testing.T) {
	for name, load := range map[string]func(t *testing.T) []schema.Schema{
		"fixtures": func(t *testing.T) []schema.Schema {
			t.Helper()
			var out []schema.Schema
			for _, name := range fixtures {
				out = append(out, loadFixture(t, name))
			}
			return out
		},
		"an import through a linked directory": func(t *testing.T) []schema.Schema {
			t.Helper()
			s, _ := linkedImport().load(t)
			return []schema.Schema{s}
		},
	} {
		t.Run(name, func(t *testing.T) {
			schemas := load(t)
			want := make([][]byte, len(schemas))
			for i, s := range schemas {
				want[i] = marshal(t, s)
			}
			t.Chdir(t.TempDir())
			for i, s := range schemas {
				assert.Equal(t, string(want[i]), string(marshal(t, s)))
			}
		})
	}
}

// entity is what one JSON object of an instance document is: an instance of typ, or an edge to it.
type entity struct {
	typ  schema.Type
	edge *schema.Relation
}

// keys returns the keys a JSON object of e holds, by the accessors the validator reads, each with the entity its value
// holds. A scalar's is zero.
func (e entity) keys(t *testing.T, s schema.Schema) map[string]entity {
	t.Helper()
	out := map[string]entity{}
	if e.edge != nil {
		for pk := range e.typ.PrimaryKeys() {
			out["_target_"+pk.Name()] = entity{}
		}
		for p := range e.edge.Properties() {
			out[p.Name()] = entity{}
		}
		return out
	}
	for p := range e.typ.AllProperties() {
		out[p.Name()] = entity{}
	}
	for _, rel := range slices.Concat(slices.Collect(e.typ.AllCompositions()), slices.Collect(e.typ.AllAssociations())) {
		target, ok := s.TypeByID(rel.TargetID())
		require.True(t, ok)
		child := entity{typ: target}
		if rel.Kind() != schema.RelationComposition {
			child.edge = &rel
		}
		out[rel.FieldName()] = child
	}
	return out
}

// The Graph's keys are the tags the entry schema addresses a concrete type by.
func TestMarshal_EachStructHoldsTheKeysOfItsEntity(t *testing.T) {
	t.Parallel()
	for _, name := range fixtures {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := loadFixture(t, name)
			structs := map[string][]field{}
			ast.Inspect(parseGenerated(t, marshal(t, s)), func(n ast.Node) bool {
				if spec, ok := n.(*ast.TypeSpec); ok {
					if st, ok := spec.Type.(*ast.StructType); ok {
						structs[spec.Name.Name] = structFields(t, st)
					}
				}
				return true
			})
			graph := map[string]entity{}
			for member := range s.Closure() {
				for typ := range member.Types() {
					if tag, ok := schema.AddressableTag(s, typ.ID()); ok && typ.Kind() == schema.TypeConcrete {
						graph[tag] = entity{typ: typ}
					}
				}
			}
			checked := map[string]bool{}
			var check func(goName string, want map[string]entity)
			check = func(goName string, want map[string]entity) {
				held := slices.Sorted(maps.Keys(want))
				binding := goName + " " + strings.Join(held, " ")
				if checked[binding] {
					return
				}
				checked[binding] = true
				var got []string
				for _, f := range structs[goName] {
					key, err := strconv.Unquote(f.tag)
					require.NoError(t, err)
					key, _, _ = strings.Cut(key, ",")
					got = append(got, key)
					if child := want[key]; !child.typ.IsZero() {
						check(elementName(f.typ), child.keys(t, s))
					}
				}
				assert.Equal(t, held, slices.Sorted(slices.Values(got)), goName)
			}
			check("Graph", graph)
		})
	}
}

// elementName returns the name of the type that e's pointers and slices hold.
func elementName(e ast.Expr) string {
	for {
		switch x := e.(type) {
		case *ast.StarExpr:
			e = x.X
		case *ast.ArrayType:
			e = x.Elt
		case *ast.Ident:
			return x.Name
		default:
			return ""
		}
	}
}

// omitempty would drop a present empty list. A required field has no option, so an unset one writes null, which instance
// validation reads as absent.
func TestMarshal_TagsOmitOnlyWhatIsAbsent(t *testing.T) {
	t.Parallel()
	assertOutline(t, loadString(t, `schema "tags"

part type Part {
	name String primary
}

type Doc {
	id String primary
	note String
	req List<String> required
	tags List<String>
	vec Vector[2]
	*-> PARTS (one) Part
	*-> SPARE (_:one) Part
	*-> MORE (many) Part
	*-> ALL (one:many) Part
	--> LINK (one) Doc
	--> MAYBE Doc
	--> MANY (many) Doc
	--> SOME (one:many) Doc
}
`), `
type Part struct{ Name string "name" }
type Doc struct{ ID string "id"; Note *string "note,omitempty"; Req []string "req"; Tags []string "tags,omitzero"; Vec []float64 "vec,omitzero"; Parts []*Part "parts"; Spare []*Part "spare,omitzero"; More []*Part "more,omitzero"; All []*Part "all"; Link *EDGE_Doc_link_Doc "link"; Maybe *EDGE_Doc_maybe_Doc "maybe,omitempty"; Many []*EDGE_Doc_many_Doc "many,omitzero"; Some []*EDGE_Doc_some_Doc "some" }
type EDGE_Doc_link_Doc struct{ TargetID string "_target_id" }
type EDGE_Doc_maybe_Doc struct{ TargetID string "_target_id" }
type EDGE_Doc_many_Doc struct{ TargetID string "_target_id" }
type EDGE_Doc_some_Doc struct{ TargetID string "_target_id" }
`)
}

// docOf returns the comment written above the type or the field name, without a struct's indentation.
func docOf(t *testing.T, src []byte, name string) string {
	t.Helper()
	f := parseGenerated(t, src)
	var doc *ast.CommentGroup
	ast.Inspect(f, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.GenDecl:
			if spec, ok := x.Specs[0].(*ast.TypeSpec); ok && spec.Name.Name == name {
				doc = x.Doc
			}
		case *ast.Field:
			if x.Doc != nil && x.Names[0].Name == name {
				doc = x.Doc
			}
		}
		return true
	})
	if doc == nil {
		return ""
	}
	return strings.ReplaceAll(string(src[doc.Pos()-f.FileStart:doc.End()-f.FileStart]), "\n\t", "\n")
}

// A line Go would read as a build line must neither leave the file out of a build nor lose its text. go/printer ends a
// block comment's line at a form feed.
func TestMarshal_WritesADocComment(t *testing.T) {
	t.Parallel()
	module := consumerModule(t)
	for i, tc := range []struct{ typeDoc, propertyDoc, want string }{
		{" Line one\n   line two\n\n   line four ", "", "// Line one\n// line two\n//\n// line four"},
		{"", " Line one\n\t   line two\n\n\t   line four ", "// Line one\n// line two\n//\n// line four"},
		{" Usage\n   Call it as\n     car.Drive()\n   and stop. ", "", "// Usage\n// Call it as\n//\n//\tcar.Drive()\n//\n// and stop."},
		{" Usage\r   Call it as\r   more ", "", "// Usage\n// Call it as\n// more"},
		{" Usage\n   Call it as\n      car.Drive() ", "", "// Usage\n// Call it as\n//\n//\tcar.Drive()"},
		{" Usage\n     car.Drive()\n   drives it. ", "", "// Usage\n//\n//\tcar.Drive()\n//\n// drives it."},

		{" +build ignore ", "", "/*+build ignore*/"},
		{"", " +build ignore ", "/*+build ignore*/"},
		{" +build ", "", "/*+build*/"},
		{" Car is a car.\n   +build linux,!linux ", "", "// Car is a car.\n/*+build linux,!linux*/"},
		{" Car is a car.\n   +buildx is no build line ", "", "// Car is a car.\n// +buildx is no build line"},
		{" Car.\n   //go:build ignore ", "", "// Car.\n// //go:build ignore"},
		{" Car.\n   //go:build ignore\n   +build linux ", "", "// Car.\n// //go:build ignore\n/*+build linux*/"},
		{" Car.\n   +build linux\n   //go:build ignore ", "", "// Car.\n/*+build linux*/\n// //go:build ignore"},
		{" +build linux\n   // +build ignore ", "", "/*+build linux*/\n// // +build ignore"},
		{"", " +build linux\n\t   // +build ignore ", "/*+build linux*/\n// // +build ignore"},
		{" Car.\n   go:build x //go:build y ", "", "// Car.\n/*go:build x //go:build y*/"},

		{" \f+build ignore\n   tail. ", "", "/* +build ignore*/\n// tail."},
		{" Car.\n   \f+build ignore ", "", "// Car.\n/* +build ignore*/"},
		{" +build x\f\n   tail. ", "", "/*+build x */\n// tail."},
		{"", " \f+build ignore\n\t   tail. ", "/* +build ignore*/\n// tail."},
		{"", " Name.\n\t   \f+build ignore ", "// Name.\n/* +build ignore*/"},
		{"", " +build a\fb ", "/*+build a b*/"},
		{"", " +build a\f\fb\n\t   tail. ", "/*+build a  b*/\n// tail."},
		{"", " \f+build a\n\t   +build\fb\n\t   tail. ", "/* +build a*/\n/*+build b*/\n// tail."},
		{"", " +build a\vb\n\t   tail. ", "/*+build a\vb*/\n// tail."},
		{" Car.\n   go:build x\f//go:build y\n   tail. ", "", "// Car.\n/*go:build x //go:build y*/\n// tail."},
		{" a\fb\n   +build ignore\n   \fc\n   tail. ", "", "// a\fb\n/*+build ignore*/\n// \fc\n// tail."},
		{"", " a\fb\n\t   +build ignore\n\t   c\fd ", "// a\fb\n/*+build ignore*/\n// c\fd"},
	} {
		src := marshal(t, loadString(t, documentedCar(tc.typeDoc, tc.propertyDoc)))
		assert.Equal(t, tc.want, docOf(t, src, "Car")+docOf(t, src, "Name"), "%q %q", tc.typeDoc, tc.propertyDoc)
		assertGofmtLeaves(t, src)

		dir := filepath.Join(module, "p"+strconv.Itoa(i))
		require.NoError(t, os.Mkdir(dir, 0o750))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "car.go"), src, 0o600))
		match, err := build.Default.MatchFile(dir, "car.go")
		require.NoError(t, err)
		assert.True(t, match, "%q %q", tc.typeDoc, tc.propertyDoc)
	}
	runGo(t, module, "vet", "./...")
}

// The words are those Go reads build lines by and those the doc comment formatter reads as structure.
func TestMarshal_KeepsAnyDocCommentInAFileThatGofmtLeaves(t *testing.T) {
	raceskip.Skip(t)
	t.Parallel()
	buildWords := []string{"+build", "+build", "//go:build", "go:build", "//", "ignore", "x", "\f", "\f", "\v", " ", " ", "  "}
	layoutWords := []string{
		"+build", "//go:build", "go:build", "//", "ignore", "x", "\f", "\v", " ", " ", "  ", "\t", "\u00a0", "\u0085", "\u2028",
		"#", "# ", "- ", "1. ", "*", "[x]", "[x]: ", "http://a.b", ":", ".", "A", "//line ", "//export ", "go:generate", `\`,
	}
	for name, tc := range map[string]struct {
		words     []string
		indents   []string // what a line after the first may add to its indentation
		keepsText bool     // the formatter writes a list or a link definition in another form
	}{
		"build lines": {buildWords, []string{""}, true},
		"layouts":     {layoutWords, []string{"", "", " ", "\t"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			rng := rand.New(rand.NewPCG(20261013, 1)) //nolint:gosec // a fixed seed makes the draws repeatable
			draw := func(indent string) string {
				var b strings.Builder
				for line := range 1 + rng.IntN(5) {
					if line > 0 {
						b.WriteString("\n")
					}
					if line > 0 && rng.IntN(5) > 0 {
						b.WriteString(indent + tc.indents[rng.IntN(len(tc.indents))])
					}
					for range rng.IntN(6) {
						b.WriteString(tc.words[rng.IntN(len(tc.words))])
					}
				}
				return " " + b.String() + " "
			}
			loaded := 0
			for range 3500 {
				text := documentedCar(draw("   "), draw("\t   "))
				s, err := schema.LoadString(t.Context(), text, "gen.yammm")
				if err != nil {
					require.Contains(t, tc.words, "*", "%q: %v", text, err)
					continue // a drawn "*" beside a "/" ends the comment
				}
				loaded++
				src, err := gogen.Marshal(s)
				require.NoError(t, err, "%q", text)
				assertGofmtLeaves(t, src)
				for _, group := range parseGenerated(t, src).Comments {
					for _, c := range group.List {
						require.False(t, constraint.IsPlusBuild(c.Text) || constraint.IsGoBuild(c.Text), "%q holds the build line %q", text, c.Text)
					}
				}
				if tc.keepsText {
					car, _ := s.Type("Car")
					name, _ := car.Property("name")
					require.Equal(t, docWords(car.Documentation()), docWords(unmarked(docOf(t, src, "Car"))), "%q", text)
					require.Equal(t, docWords(name.Documentation()), docWords(unmarked(docOf(t, src, "Name"))), "%q", text)
				}
			}
			assert.Greater(t, loaded, 3000)
		})
	}
}

// unmarked removes the marks Go writes around each line of a doc comment.
func unmarked(doc string) string {
	lines := strings.Split(doc, "\n")
	for i, line := range lines {
		if text, ok := strings.CutPrefix(line, "/*"); ok {
			lines[i] = strings.TrimSuffix(text, "*/")
		} else {
			lines[i] = strings.TrimPrefix(line, "//")
		}
	}
	return strings.Join(lines, "\n")
}

// docWords returns the words of each line that holds one.
func docWords(doc string) [][]string {
	var out [][]string
	for line := range strings.SplitSeq(doc, "\n") {
		if words := strings.Fields(line); len(words) > 0 {
			out = append(out, words)
		}
	}
	return out
}
