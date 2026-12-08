package parse

import (
	"fmt"
	"slices"
	"testing"
)

// outline lists each import and declaration the tree kept, with a type's span
// and whether it lost a member, each member it kept, and each name it recorded
// as lost.
func outline(file *File) []string {
	var out []string
	for _, imp := range file.Imports {
		out = append(out, "import "+imp.Path)
	}
	for _, d := range file.DataTypes {
		out = append(out, "datatype "+d.Name)
	}
	for _, typ := range file.Types {
		s := fmt.Sprintf("type %s %d:%d-%d:%d", typ.Name,
			typ.Span.Start.Line, typ.Span.Start.Column, typ.Span.End.Line, typ.Span.End.Column)
		if typ.LostMember {
			s += " lost a member"
		}
		out = append(out, s)
		for _, p := range typ.Properties {
			out = append(out, p.Name)
		}
		for _, r := range typ.Relations {
			out = append(out, r.Name)
		}
		for _, inv := range typ.Invariants {
			out = append(out, "! "+inv.Message)
		}
	}
	for _, l := range file.Lost {
		kind := "type"
		if l.DataType {
			kind = "datatype"
		}
		out = append(out, "lost "+kind+" "+l.Name)
	}
	return out
}

// Parsing resumes after a failure only where a construct alone begins, and the
// construct it resumes at, the declaration before it, and the group it skips
// are each kept as written.
func TestRecovery_WhereParsingResumes(t *testing.T) {
	t.Parallel()
	const head = "schema \"s\"\n\n"
	const typeA = "type A {\n\tid String primary\n"
	for name, tc := range map[string]struct {
		src     string
		want    []string
		outline []string
	}{
		"a type named for a built-in declares no name": {
			head + "type Integer {\n}\n" + typeA + "}\n",
			[]string{"E_SYNTAX@3:6"},
			[]string{"type A 5:1-7:2", "id"},
		},
		"a built-in name after type in a body begins a member": {
			head + typeA + "\tx !!!\ntype String = Integer\n}\n",
			[]string{"E_SYNTAX@5:4", "E_SYNTAX@6:13"},
			[]string{"type A 3:1-7:2 lost a member", "id", "type"},
		},
		"import after the imports begins nothing": {
			head + typeA + "}\ngarbage here\nimport \"x\"\ntype B {\n\tid String primary\n}\n",
			[]string{"E_SYNTAX@6:1"},
			[]string{"type A 3:1-5:2", "id", "type B 8:1-10:2", "id"},
		},
		"a failure before the first declaration resumes at an import": {
			head + "\x00\nimport \"x\"\n" + typeA + "}\n",
			[]string{"E_SYNTAX@3:1"},
			[]string{"import x", "type A 5:1-7:2", "id"},
		},
		"a failure between two imports resumes at the second": {
			head + "import \"a\"\ngarbage here\nimport \"b\"\n" + typeA + "}\n",
			[]string{"E_SYNTAX@4:1"},
			[]string{"import a", "import b", "type A 6:1-8:2", "id"},
		},
		"a failed declaration ends the imports": {
			head + "type D = Integer[0 5]\nimport \"x\"\n" + typeA + "}\n",
			[]string{"E_SYNTAX@3:20"},
			[]string{"type A 5:1-7:2", "id", "lost datatype D"},
		},
		"a failed declaration that begins with a modifier ends the imports": {
			head + "abstract typo B {\n}\nimport \"x\"\n" + typeA + "}\n",
			[]string{"E_SYNTAX@3:10"},
			[]string{"type A 6:1-8:2", "id"},
		},
		"a declaration resumes after an annotation named abstract": {
			head + typeA + "\tx String @abstract\ntype B {\n\tid String primary\n}\n",
			[]string{"E_SYNTAX@6:1"},
			[]string{"type A 3:1-5:20 lost a member", "id", "x", "type B 6:1-8:2", "id"},
		},
		"a declaration resumes after a type annotation named abstract": {
			head + typeA + "\t@@abstract\ntype B {\n\tid String primary\n}\n",
			[]string{"E_SYNTAX@6:1"},
			[]string{"type A 3:1-5:12 lost a member", "id", "type B 6:1-8:2", "id"},
		},
		"a declaration resumes after an invariant ending in a property named abstract": {
			head + typeA + "\tabstract Boolean\n\t! \"m\" abstract\ntype B {\n\tid String primary\n}\n",
			[]string{"E_SYNTAX@7:1"},
			[]string{"type A 3:1-6:16 lost a member", "id", "abstract", "! m", "type B 7:1-9:2", "id"},
		},
		"a datatype resumes after an annotation named abstract": {
			head + typeA + "\tx String @abstract\ntype B = String\n",
			[]string{"E_SYNTAX@6:1"},
			[]string{"datatype B", "type A 3:1-5:20 lost a member", "id", "x"},
		},
		"a declaration resumes after a refused annotation named part": {
			head + typeA + "\tx String @part\ntype B {\n\tid String primary\n}\n",
			[]string{"E_SYNTAX@5:11", "E_SYNTAX@6:1"},
			[]string{"type A 3:1-5:16 lost a member", "id", "x", "type B 6:1-8:2", "id"},
		},
		"a declaration resumes after a refused type annotation named part": {
			head + typeA + "\t@@part\ntype B {\n\tid String primary\n}\n",
			[]string{"E_SYNTAX@5:4", "E_SYNTAX@6:1"},
			[]string{"type A 3:1-5:8 lost a member", "id", "type B 6:1-8:2", "id"},
		},
		"a declaration resumes after a failed member's annotation named abstract": {
			head + typeA + "\tx 5 @abstract\ntype B {\n\tid String primary\n}\n",
			[]string{"E_SYNTAX@5:4", "E_SYNTAX@6:1"},
			[]string{"type A 3:1-5:15 lost a member", "id", "type B 6:1-8:2", "id"},
		},
		"a property named type after a stray modifier": {
			head + typeA + "\tabstract\n\ttype Foo\n\ty String\n}\n",
			[]string{"E_SYNTAX@6:2"},
			[]string{"type A 3:1-8:2 lost a member", "id", "type", "y"},
		},
		"a run that begins with part is one declaration": {
			head + "part abstract type B {\n\tid String primary\n}\n" + typeA + "}\n",
			[]string{"E_SYNTAX@3:6"},
			[]string{"type A 6:1-8:2", "id", "lost type B"},
		},
		"a run that begins with part after a failed member": {
			head + typeA + "\tx !!!\npart abstract type B {\n\tid String primary\n}\n",
			[]string{"E_SYNTAX@5:4", "E_SYNTAX@6:1", "E_SYNTAX@6:6"},
			[]string{"type A 3:1-5:7 lost a member", "id", "lost type B"},
		},
		"a declaration resumes after an import aliased abstract": {
			head + "import \"a.yammm\" as abstract\ntype B {\n\tid String primary\n}\n",
			[]string{"E_SYNTAX@3:21"},
			[]string{"import a.yammm", "type B 4:1-6:2", "id"},
		},
		"a modifier that begins the line after a refused alias begins the declaration": {
			head + "import \"./b\" as\nabstract type B {\n\tname String\n}\n",
			[]string{"E_SYNTAX@4:1"},
			[]string{"import ./b", "type B 4:1-6:2", "name"},
		},
		"a run of abstract and part after a refused alias is refused whole": {
			head + "import \"./b\" as\nabstract part type B {\n\tname String\n}\n",
			[]string{"E_SYNTAX@4:1", "E_SYNTAX@4:10"},
			[]string{"import ./b", "lost type B"},
		},
		"a modifier that begins the line after a stray as begins the declaration": {
			head + typeA + "}\nas\nabstract type B {\n\tname String\n}\n",
			[]string{"E_SYNTAX@6:1"},
			[]string{"type A 3:1-5:2", "id", "type B 7:1-9:2", "name"},
		},
		"a modifier that begins the line after a failed member's @ begins the declaration": {
			head + typeA + "\tx 5 @\npart type B {\n\tid String primary\n}\n",
			[]string{"E_SYNTAX@5:4", "E_SYNTAX@6:1"},
			[]string{"type A 3:1-5:7 lost a member", "id", "type B 6:1-8:2", "id"},
		},
		"a modifier on the line of a stray as is its alias": {
			head + typeA + "}\nas abstract type B {\n\tname String\n}\n",
			[]string{"E_SYNTAX@6:1"},
			[]string{"type A 3:1-5:2", "id", "type B 6:13-8:2", "name"},
		},
		"a modifier on the line of a stray @ is its annotation's name": {
			head + typeA + "}\n@ abstract type B {\n\tname String\n}\n",
			[]string{"E_SYNTAX@6:1"},
			[]string{"type A 3:1-5:2", "id", "type B 6:12-8:2", "name"},
		},
		"a datatype ends at a declaration that fails": {
			head + "type D = Integer\ntype E extends\n",
			[]string{"E_SYNTAX@4:8"},
			[]string{"datatype D", "lost type E"},
		},
		"a datatype ends at an import": {
			head + "type D = Integer\nimport \"x\"\n",
			[]string{"E_SYNTAX@4:1"},
			[]string{"datatype D"},
		},
		"a datatype ends at a stray brace": {
			head + "type D = Integer }\n",
			[]string{"E_SYNTAX@3:18"},
			[]string{"datatype D"},
		},
		"extends in a body without a parent list begins a member": {
			head + typeA + "\ttype Foo\n\textends String\n}\n",
			nil,
			[]string{"type A 3:1-7:2", "id", "type", "extends"},
		},
		"a body a declaration closes ends at its last token": {
			head + typeA + "type B {\n\tid String primary\n}\n",
			[]string{"E_SYNTAX@5:1"},
			[]string{"type A 3:1-4:19 lost a member", "id", "type B 5:1-7:2", "id"},
		},
		"a declaration inside a brace body recovery skips is not lost": {
			head + "typo A {\n\ttype C extends D\n\tx Integer\n}\ntype E {\n\tid String primary\n}\n",
			[]string{"E_SYNTAX@3:1"},
			[]string{"type E 7:1-9:2", "id"},
		},
		"a declaration closes a brace body recovery opened": {
			head + "typo A {\ntype B {\n\tid String primary\n}\n",
			[]string{"E_SYNTAX@3:1"},
			[]string{"type B 4:1-6:2", "id"},
		},
		"an invariant before part fails whole": {
			head + typeA + "\t! \"m\" true\n\tpart Foo\n}\n",
			[]string{"E_SYNTAX@6:2"},
			[]string{"type A 3:1-7:2 lost a member", "id"},
		},
		"an invariant before a modified declaration is kept": {
			head + typeA + "\t! \"m\" true\nabstract type B {\n\tid String primary\n}\n",
			[]string{"E_SYNTAX@6:1"},
			[]string{"type A 3:1-5:12 lost a member", "id", "! m", "type B 6:1-8:2", "id"},
		},
		"an invariant the input ends in is kept": {
			head + typeA + "\t! \"m\" true",
			[]string{"E_SYNTAX@5:12"},
			[]string{"type A 3:1-5:12 lost a member", "id", "! m"},
		},
		"an invariant before a qualified property is kept": {
			head + typeA + "\t! \"m\" true\n\tx lib.Foo\n}\n",
			nil,
			[]string{"type A 3:1-7:2", "id", "x", "! m"},
		},
		"a brace ends a group open before it": {
			head + "type A {\n\tid String primary @a(1\n}\n) type B {\n\tid String primary\n}\n",
			[]string{"E_SYNTAX@4:22", "E_SYNTAX@6:1"},
			[]string{"type A 3:1-5:2", "id", "type B 6:3-8:2", "id"},
		},
		"a closer ends the innermost open group of its kind": {
			head + typeA + "\tbad [ ( [ )\n\ty String\n\t]\n\tz Integer\n}\n",
			[]string{"E_SYNTAX@5:6"},
			[]string{"type A 3:1-9:2 lost a member", "id", "z"},
		},
		"a closer ends a group of its kind past an open one": {
			head + typeA + "\tbad [ (\n\ty String\n\t]\n\tz Integer\n}\n",
			[]string{"E_SYNTAX@5:6"},
			[]string{"type A 3:1-9:2 lost a member", "id", "z"},
		},
		"a failed member before a modified declaration": {
			head + typeA + "\tx !!!\nabstract type B {\n\tid String primary\n}\n",
			[]string{"E_SYNTAX@5:4", "E_SYNTAX@6:1"},
			[]string{"type A 3:1-5:7 lost a member", "id", "type B 6:1-8:2", "id"},
		},
		"a body closed by a declaration with a parent": {
			head + "type P {\n\tid String primary\n}\n" + typeA + "type B extends P {\n}\n",
			[]string{"E_SYNTAX@8:1"},
			[]string{"type P 3:1-5:2", "id", "type A 6:1-7:19 lost a member", "id", "type B 8:1-9:2"},
		},
		"a body closed by a declaration with two parents": {
			head + "type P {\n\tid String primary\n}\ntype Q {\n\tid String primary\n}\n" + typeA + "type B extends P, Q {\n}\n",
			[]string{"E_SYNTAX@11:1"},
			[]string{"type P 3:1-5:2", "id", "type Q 6:1-8:2", "id", "type A 9:1-10:19 lost a member", "id", "type B 11:1-12:2"},
		},
		"a body closed by a declaration whose parent list ends in a comma": {
			head + "type P {\n\tid String primary\n}\n" + typeA + "type B extends P, {\n}\n",
			[]string{"E_SYNTAX@8:1"},
			[]string{"type P 3:1-5:2", "id", "type A 6:1-7:19 lost a member", "id", "type B 8:1-9:2"},
		},
		"a body closed by a declaration with a qualified parent": {
			head + typeA + "type B extends lib.P {\n}\n",
			[]string{"E_SYNTAX@5:1"},
			[]string{"type A 3:1-4:19 lost a member", "id", "type B 5:1-6:2"},
		},
		"a member after a failed one, then the end of input": {
			head + typeA + "\tx Integer[1, 2\n\ty String\n",
			[]string{"E_SYNTAX@6:2", "E_SYNTAX@7:1"},
			[]string{"type A 3:1-7:1 lost a member", "id", "y"},
		},
		"a brace ends a group opened inside it": {
			head + typeA + "\tx !!! { ( } y String\n}\n",
			[]string{"E_SYNTAX@5:4"},
			[]string{"type A 3:1-6:2 lost a member", "id", "y"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			file, got := issuesAt(t, tc.src)
			if !slices.Equal(got, tc.want) {
				t.Errorf("issues = %q, want %q", got, tc.want)
			}
			if got := outline(file); !slices.Equal(got, tc.outline) {
				t.Errorf("outline = %q, want %q", got, tc.outline)
			}
		})
	}
}
