package schema_test

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/schema"
)

func hashOf(t *testing.T, source string) string {
	t.Helper()
	return schema.StructuralHash(loadOK(t, source))
}

// assertHashesDiffer checks that no two of the named hashes are equal.
func assertHashesDiffer(t *testing.T, hashes map[string]string) {
	t.Helper()
	named := make(map[string]string, len(hashes))
	for name, hash := range hashes {
		if prior, taken := named[hash]; taken {
			t.Errorf("%s and %s hash alike", prior, name)
		}
		named[hash] = name
	}
}

func TestStructuralHash_PanicsOnTheZeroSchema(t *testing.T) {
	t.Parallel()
	assert.PanicsWithValue(t, "schema.StructuralHash: zero Schema", func() { schema.StructuralHash(schema.Schema{}) })
}

// Each testdata/hash schema has a fixed digest, so a stored .ys stays valid and another language can check
// its own implementation. The digests change only with [schema.StructuralHashVersion].
func TestStructuralHash_MatchesItsVectors(t *testing.T) {
	t.Parallel()
	assert.Equal(t, 4, schema.StructuralHashVersion)
	raw, err := os.ReadFile("testdata/hash_vectors.json")
	require.NoError(t, err)
	var vectors []struct {
		SchemaName string `json:"schema_name"`
		Expected   string `json:"expected_hash"`
	}
	require.NoError(t, json.Unmarshal(raw, &vectors))
	files, err := os.ReadDir("testdata/hash")
	require.NoError(t, err)
	var fileNames, named []string
	for _, f := range files {
		fileNames = append(fileNames, f.Name())
	}
	for _, v := range vectors {
		named = append(named, v.SchemaName+".yammm")
		s, err := schema.Load(t.Context(), "testdata/hash/"+v.SchemaName+".yammm")
		require.NoError(t, err)
		assert.Equal(t, v.Expected, schema.StructuralHash(s), v.SchemaName)
	}
	assert.ElementsMatch(t, fileNames, named)
}

const hashBase = `schema "s"

type Word = String[1, 8]

type Unused = Integer

abstract type Base {
	inherited Integer
}

abstract type Mark {
	inherited Integer
}

type Dep {
	id String primary
}

type Other {
	id String primary
}

part type P {
	id String primary
}

part type Q {
	id String primary
}

type T extends Base, Mark {
	a String primary
	b String primary
	x String required
	y Integer
	w Word
	e Enum["A", "B"]

	--> R (one) Dep {
		since Date required
		word Word
	}
	--> M (many) Dep
	*-> C (one) P
	*-> D (many) P

	! "positive" y > 0
	! "small" y < 9
}
`

// hashEdited returns the hash of [hashBase] with its one occurrence of old replaced.
func hashEdited(t *testing.T, old, edited string) string {
	t.Helper()
	require.Equal(t, 1, strings.Count(hashBase, old), old)
	return hashOf(t, strings.Replace(hashBase, old, edited, 1))
}

func TestStructuralHash_MovesWithEachRule(t *testing.T) {
	t.Parallel()
	hashes := map[string]string{"the base": hashOf(t, hashBase)}
	for name, edit := range map[string][2]string{
		"a data type's name":            {"type Unused =", "type Renamed ="},
		"a data type's constraint":      {"type Unused = Integer", "type Unused = Float"},
		"a type's name":                 {"type Other {", "type Others {"},
		"an abstract type":              {"type Other {", "abstract type Other {"},
		"a part type":                   {"type Other {", "part type Other {"},
		"a supertype":                   {"extends Base, Mark {", "extends Base {"},
		"the key's order":               {"a String primary\n\tb String primary", "b String primary\n\ta String primary"},
		"a key property":                {"b String primary", "b String required"},
		"a key's constraint":            {"a String primary", "a Date primary"},
		"a property's name":             {"x String required", "xx String required"},
		"a property's presence":         {"x String required", "x String"},
		"a property's constraint":       {"x String required", "x String[1, _] required"},
		"an association's name":         {"--> R (one) Dep", "--> RR (one) Dep"},
		"an association's target":       {"--> R (one) Dep", "--> R (one) Other"},
		"an association's presence":     {"--> R (one) Dep", "--> R (_:one) Dep"},
		"an association's multiplicity": {"--> R (one) Dep", "--> R (one:many) Dep"},
		"an edge property":              {"\n\t\tword Word", ""},
		"an edge property's name":       {"since Date required", "from Date required"},
		"an edge property's presence":   {"since Date required", "since Date"},
		"an edge property's constraint": {"since Date required", "since Timestamp required"},
		"a composition's name":          {"*-> C (one) P", "*-> CC (one) P"},
		"a composition's target":        {"*-> C (one) P", "*-> C (one) Q"},
		"a composition's presence":      {"*-> C (one) P", "*-> C (_:one) P"},
		"a composition's multiplicity":  {"*-> C (one) P", "*-> C (one:many) P"},
		"an invariant":                  {"\n\t! \"small\" y < 9", ""},
		"an invariant's expression":     {"y > 0", "y > 1"},
	} {
		hashes[name] = hashEdited(t, edit[0], edit[1])
	}
	assertHashesDiffer(t, hashes)
}

// No relation is declared, since a relation's target hashes its schema's name too.
func TestStructuralHash_MovesWithTheSchemasName(t *testing.T) {
	t.Parallel()
	assert.NotEqual(t, hashOf(t, "schema \"r\"\n"), hashOf(t, "schema \"s\"\n"))
}

func TestStructuralHash_KeepsTheOrderOfInheritedMembers(t *testing.T) {
	t.Parallel()
	const source = "schema \"s\"\nabstract type A {\n\ta Integer\n}\nabstract type B {\n\tb Integer\n}\ntype T extends A, B {\n\tid String primary\n}\n"
	assert.Equal(t, hashOf(t, source), hashOf(t, strings.Replace(source, "extends A, B", "extends B, A", 1)))
}

func TestStructuralHash_MovesWithTheOrderOfInheritedKeys(t *testing.T) {
	t.Parallel()
	const source = "schema \"s\"\nabstract type A {\n\ta String primary\n}\nabstract type B {\n\tb String primary\n}\ntype K extends A, B {\n\tz String primary\n}\n"
	assert.NotEqual(t, hashOf(t, source), hashOf(t, strings.Replace(source, "extends A, B", "extends B, A", 1)))
}

// An edit that changes no hashed rule leaves a stored .ys valid.
func TestStructuralHash_KeepsWhatDecidesNoData(t *testing.T) {
	t.Parallel()
	base := hashOf(t, hashBase)
	for name, edit := range map[string][2]string{
		"documentation":                     {"type Other {", "/* Other things. */\ntype Other {"},
		"the order of data types":           {"type Word = String[1, 8]\n\ntype Unused = Integer", "type Unused = Integer\n\ntype Word = String[1, 8]"},
		"the order of types":                {"type Dep {\n\tid String primary\n}\n\ntype Other {", "type Other {\n\tid String primary\n}\n\ntype Dep {"},
		"the order of properties":           {"x String required\n\ty Integer", "y Integer\n\tx String required"},
		"the order of edge properties":      {"since Date required\n\t\tword Word", "word Word\n\t\tsince Date required"},
		"the order of associations":         {"--> R (one) Dep {\n\t\tsince Date required\n\t\tword Word\n\t}\n\t--> M (many) Dep", "--> M (many) Dep\n\t--> R (one) Dep {\n\t\tsince Date required\n\t\tword Word\n\t}"},
		"the order of compositions":         {"*-> C (one) P\n\t*-> D (many) P", "*-> D (many) P\n\t*-> C (one) P"},
		"the order of invariants":           {"! \"positive\" y > 0\n\t! \"small\" y < 9", "! \"small\" y < 9\n\t! \"positive\" y > 0"},
		"an invariant's name":               {`"positive"`, `"above zero"`},
		"the order of supertypes":           {"extends Base, Mark {", "extends Mark, Base {"},
		"a repeated supertype":              {"extends Base, Mark {", "extends Base, Mark, Base {"},
		"the data type of a property":       {"w Word", "w String[1, 8]"},
		"the data type of an edge property": {"word Word", "word String[1, 8]"},
		"the order of an Enum":              {`Enum["A", "B"]`, `Enum["B", "A"]`},
	} {
		assert.Equal(t, base, hashEdited(t, edit[0], edit[1]), name)
	}
}

func TestStructuralHash_EachConstraintHasItsOwn(t *testing.T) {
	t.Parallel()
	hashes := make(map[string]string)
	for _, c := range []string{
		"String", "String[1, _]", "String[2, _]", "String[_, 1]", "String[_, 5]", "String[1, 2]",
		"Integer", "Integer[0, _]", "Integer[1, _]", "Integer[_, 0]", "Integer[_, 5]", "Integer[0, 1]",
		"Float", "Float[0.0, _]", "Float[1.5, _]", "Float[_, 0.0]", "Float[_, 5.0]", "Float[0.0, 1.5]",
		"Boolean", "Timestamp", "Date", "UUID",
		`Enum["A", "B"]`, `Enum["A", "C"]`, `Enum["A", "B", "C"]`,
		`Pattern["^[A-Z]+$"]`, `Pattern["^[0-9]+$"]`,
		"Vector[2]", "Vector[3]",
		"List<String>", "List<Integer>", "List<String[1, _]>", "List<List<String>>",
		"List<String>[1, _]", "List<String>[2, _]", "List<String>[_, 1]", "List<String>[_, 5]", "List<String>[1, 2]", "List<String>[1, 3]",
	} {
		hashes[c] = hashOf(t, "schema \"s\"\n\ntype T {\n\tid String primary\n\tx "+c+"\n}\n")
	}
	assertHashesDiffer(t, hashes)
}

func hashOfInvariant(t *testing.T, invariant string) string {
	t.Helper()
	return hashOf(t, "schema \"s\"\n\ntype T {\n\tid String primary\n\tn Integer\n\tf Float\n\ts String\n\ttags List<String>\n\t! \"m\" "+invariant+"\n}\n")
}

func TestStructuralHash_EachInvariantHasItsOwn(t *testing.T) {
	t.Parallel()
	hashes := make(map[string]string)
	for _, invariant := range []string{
		"n > 0", "n > 5", "n > -5", "n > -(5)", "n > -5.0", "n > 0 - 5", "n >= 0",
		"f / 0.0 > 0.0", "f / -0.0 > 0.0",
		"s == nil", "s != nil", `s == "a"`, `s == "b"`, "s =~ /a/", "s =~ /b/",
		"(n > 0) == true", "(n > 0) == false",
		"n -> Max(1) > 0", "n -> Max(2) > 0", "n in [1, 2]", "n in [2, 1]", "n in [1, 2, 3]",
		`tags -> All |$t| { $t != "" }`, `tags -> Any |$t| { $t != "" }`, `tags -> All |$u| { $u != "" }`,
	} {
		hashes[invariant] = hashOfInvariant(t, invariant)
	}
	assertHashesDiffer(t, hashes)
	assert.Equal(t, hashes["n > -5"], hashOfInvariant(t, "n > - 5"))
	assert.Equal(t, hashes["n > 0"], hashOfInvariant(t, "n > -0"))
}

func hashOfClosure(t *testing.T, sources map[string]string) string {
	t.Helper()
	s, err := schema.LoadSourcesWithEntry(t.Context(), sourcesOf(sources), "entry.yammm", schema.WithSourcesOnly(true), schema.WithModuleRoot("."))
	require.NoError(t, err)
	return schema.StructuralHash(s)
}

const (
	closureEntry = "schema \"entry\"\n\nimport \"dep.yammm\" as d\n\ntype Root {\n\tid String primary\n\t--> USES (one) d.Dep\n}\n"
	baseDecl     = "abstract type Base {\n\tid String primary\n\tx String\n}\n\ntype Own {\n\tid String primary\n}\n"
	codeDecl     = "type Code = String[3, 3]\n"
)

func depWith(members string) string {
	return "schema \"dep\"\n\ntype Dep {\n\tid String primary\n" + members + "}\n"
}

func twoImportsAway(members string) map[string]string {
	return map[string]string{
		"entry.yammm": "schema \"entry\"\n\nimport \"a.yammm\" as a\n\ntype Root {\n\tid String primary\n\t--> IN_A (one) a.Alpha\n}\n",
		"a.yammm":     "schema \"a\"\n\nimport \"dep.yammm\" as d\n\ntype Alpha {\n\tid String primary\n\t--> USES (one) d.Dep\n}\n",
		"dep.yammm":   depWith(members),
	}
}

func withEntry(members map[string]string, decls string) map[string]string {
	members["entry.yammm"] = "schema \"entry\"\n\nimport \"a.yammm\" as a\nimport \"b.yammm\" as b\n\n" + decls
	return members
}

func twoBases(decls string) map[string]string {
	return withEntry(map[string]string{"a.yammm": "schema \"a\"\n\n" + baseDecl, "b.yammm": "schema \"b\"\n\n" + baseDecl}, decls)
}

// twoSupertypes declares a.Base and b.Base, which differ in member alone, and a type that extends super.
func twoSupertypes(member, super string) map[string]string {
	base := "\n\nabstract type Base {\n\tid String primary\n"
	return withEntry(map[string]string{
		"a.yammm": "schema \"a\"" + base + "}\n",
		"b.yammm": "schema \"b\"" + base + "\t" + member + "\n}\n\ntype Own {\n\tid String primary\n}\n\npart type Piece {\n\tid String primary\n}\n",
	}, "type K extends "+super+" {\n\tlabel String\n}\n")
}

func twoCodes(decls string) map[string]string {
	return withEntry(map[string]string{"a.yammm": "schema \"a\"\n\n" + codeDecl, "b.yammm": "schema \"b\"\n\n" + codeDecl}, decls)
}

// A change to what the closure walk covers must take a row here.
func TestStructuralHash_ClosureCoverage(t *testing.T) {
	t.Parallel()
	entryVia := func(alias, path string) string {
		return "schema \"entry\"\n\nimport \"" + path + "\" as " + alias + "\n\ntype Root {\n\tid String primary\n\t--> USES (one) " + alias + ".Dep\n}\n"
	}
	dep := depWith("\tcode String\n")

	tests := []struct {
		name     string
		a, b     map[string]string
		wantSame bool
	}{
		{
			name: "an imported type's constraint is hashed",
			a:    map[string]string{"entry.yammm": closureEntry, "dep.yammm": dep},
			b:    map[string]string{"entry.yammm": closureEntry, "dep.yammm": depWith("\tcode String [3, 3]\n")},
		},
		{
			name: "a property two imports away is hashed",
			a:    twoImportsAway(""),
			b:    twoImportsAway("\tlabel String required\n"),
		},
		{
			name: "the member that owns a relation's target is hashed",
			a:    twoBases("type K {\n\tid String primary\n\t--> OWNER (one) a.Own\n}\n"),
			b:    twoBases("type K {\n\tid String primary\n\t--> OWNER (one) b.Own\n}\n"),
		},
		{
			name: "an inherited property is hashed",
			a:    twoSupertypes("x String", "a.Base"),
			b:    twoSupertypes("x String", "b.Base"),
		},
		{
			name: "an inherited association is hashed",
			a:    twoSupertypes("--> TO (one) Own", "a.Base"),
			b:    twoSupertypes("--> TO (one) Own", "b.Base"),
		},
		{
			name: "an inherited composition is hashed",
			a:    twoSupertypes("*-> HAS (one) Piece", "a.Base"),
			b:    twoSupertypes("*-> HAS (one) Piece", "b.Base"),
		},
		{
			name: "an inherited invariant is hashed",
			a:    twoSupertypes("! \"m\" id != \"x\"", "a.Base"),
			b:    twoSupertypes("! \"m\" id != \"x\"", "b.Base"),
		},
		{
			name: "the member that is the entry is hashed",
			a: map[string]string{
				"entry.yammm": "schema \"a\"\n\nimport \"dep.yammm\" as d\n\ntype Alpha {\n\tid String primary\n}\n",
				"dep.yammm":   "schema \"b\"\n\ntype Beta {\n\tid String primary\n}\n",
			},
			b: map[string]string{
				"entry.yammm": "schema \"b\"\n\nimport \"dep.yammm\" as d\n\ntype Beta {\n\tid String primary\n}\n",
				"dep.yammm":   "schema \"a\"\n\ntype Alpha {\n\tid String primary\n}\n",
			},
		},
		{
			name:     "a member's schema name is hashed",
			a:        map[string]string{"entry.yammm": closureEntry, "dep.yammm": dep},
			b:        map[string]string{"entry.yammm": closureEntry, "dep.yammm": "schema \"dependency\"\n\ntype Dep {\n\tid String primary\n\tcode String\n}\n"},
			wantSame: false,
		},
		{
			name:     "a member's data types are hashed",
			a:        map[string]string{"entry.yammm": closureEntry, "dep.yammm": "schema \"dep\"\n\ntype Code = String [3, 3]\n\ntype Dep {\n\tid String primary\n\tcode Code\n}\n"},
			b:        map[string]string{"entry.yammm": closureEntry, "dep.yammm": "schema \"dep\"\n\ntype Code = String [2, 2]\n\ntype Dep {\n\tid String primary\n\tcode Code\n}\n"},
			wantSame: false,
		},
		{
			name:     "an import alias is excluded",
			a:        map[string]string{"entry.yammm": entryVia("d", "dep.yammm"), "dep.yammm": dep},
			b:        map[string]string{"entry.yammm": entryVia("x", "dep.yammm"), "dep.yammm": dep},
			wantSame: true,
		},
		{
			name:     "an import path is excluded",
			a:        map[string]string{"entry.yammm": entryVia("d", "dep.yammm"), "dep.yammm": dep},
			b:        map[string]string{"entry.yammm": entryVia("d", "lib/dep.yammm"), "lib/dep.yammm": dep},
			wantSame: true,
		},
		{
			name: "import declaration order is excluded",
			a: map[string]string{
				"entry.yammm": "schema \"entry\"\n\nimport \"a.yammm\" as a\nimport \"b.yammm\" as b\n\ntype Root {\n\tid String primary\n\t--> IN_A (one) a.Alpha\n\t--> IN_B (one) b.Beta\n}\n",
				"a.yammm":     "schema \"a\"\n\ntype Alpha {\n\tid String primary\n}\n",
				"b.yammm":     "schema \"b\"\n\ntype Beta {\n\tid String primary\n}\n",
			},
			b: map[string]string{
				"entry.yammm": "schema \"entry\"\n\nimport \"b.yammm\" as b\nimport \"a.yammm\" as a\n\ntype Root {\n\tid String primary\n\t--> IN_A (one) a.Alpha\n\t--> IN_B (one) b.Beta\n}\n",
				"a.yammm":     "schema \"a\"\n\ntype Alpha {\n\tid String primary\n}\n",
				"b.yammm":     "schema \"b\"\n\ntype Beta {\n\tid String primary\n}\n",
			},
			wantSame: true,
		},
		{
			name: "the entry's direct import set is excluded",
			a: map[string]string{
				"entry.yammm": "schema \"entry\"\n\nimport \"la.yammm\" as la\nimport \"lb.yammm\" as lb\n\ntype Root {\n\tid String primary\n}\n",
				"la.yammm":    "schema \"la\"\n\ntype U {\n\tid String primary\n}\n",
				"lb.yammm":    "schema \"lb\"\n\ntype T {\n\tid String primary\n}\n",
			},
			b: map[string]string{
				"entry.yammm": "schema \"entry\"\n\nimport \"la.yammm\" as la\n\ntype Root {\n\tid String primary\n}\n",
				"la.yammm":    "schema \"la\"\n\nimport \"lb.yammm\" as lb\n\ntype U {\n\tid String primary\n}\n",
				"lb.yammm":    "schema \"lb\"\n\ntype T {\n\tid String primary\n}\n",
			},
			wantSame: true,
		},
		{
			name:     "the member that owns a supertype declared alike is excluded",
			a:        twoBases("type K extends a.Base {\n\tlabel String\n}\n"),
			b:        twoBases("type K extends b.Base {\n\tlabel String\n}\n"),
			wantSame: true,
		},
		{
			name:     "the member that owns a data type declared alike is excluded",
			a:        twoCodes("type K {\n\tid String primary\n\tc a.Code\n}\n"),
			b:        twoCodes("type K {\n\tid String primary\n\tc b.Code\n}\n"),
			wantSame: true,
		},
		{
			name:     "the data type a property names is excluded",
			a:        twoCodes("type K {\n\tid String primary\n\tc a.Code\n}\n"),
			b:        twoCodes("type K {\n\tid String primary\n\tc String[3, 3]\n}\n"),
			wantSame: true,
		},
		{
			name:     "closure membership is hashed even for a member with no types",
			a:        map[string]string{"entry.yammm": "schema \"entry\"\n\nimport \"empty.yammm\" as e\n\ntype Root {\n\tid String primary\n}\n", "empty.yammm": "schema \"empty\"\n"},
			b:        map[string]string{"entry.yammm": "schema \"entry\"\n\ntype Root {\n\tid String primary\n}\n"},
			wantSame: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			a, b := hashOfClosure(t, tt.a), hashOfClosure(t, tt.b)
			if tt.wantSame {
				assert.Equal(t, a, b)
			} else {
				assert.NotEqual(t, a, b)
			}
		})
	}
}
