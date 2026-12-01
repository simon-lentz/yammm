package parse

import (
	"slices"
	"strconv"
	"strings"
	"testing"
)

// members lists each type and the members the tree kept for it.
func members(file *File) []string {
	var out []string
	for _, typ := range file.Types {
		out = append(out, "type "+typ.Name)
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
	return out
}

// Recovery resumes only where a construct alone can begin, so one break draws
// one issue, and a construct that failed is not kept with the part of it that
// parsed. A "(" or "[" that closes is skipped whole, with every token inside it
// that could begin a member or a declaration.
func TestRecovery_OneBreakDrawsOneIssue(t *testing.T) {
	t.Parallel()
	const head = "schema \"s\"\n\ntype T {\n    id String primary\n"
	for name, tc := range map[string]struct {
		src     string
		want    []string
		members []string
	}{
		"an edge body the input ends in": {
			"schema \"s\"\n\ntype T {\n    id String primary\n}\n\ntype A { id String primary --> REL T { a Integer\n",
			[]string{"E_SYNTAX@8:1"},
			[]string{"type T", "id", "type A", "id"},
		},
		"an invariant that reads a word as an operator": {
			head + "    flag Boolean\n    ! \"m\" not flag\n}\n",
			[]string{"E_SYNTAX@6:15"},
			[]string{"type T", "id", "flag"},
		},
		"an invariant that calls a function": {
			head + "    name String\n    ! \"m\" Len(name) >= 0\n}\n",
			[]string{"E_SYNTAX@6:14"},
			[]string{"type T", "id", "name"},
		},
		"an invariant message that holds a raw line break": {
			head + "    ! \"a\r\nb\" true\n}\n",
			[]string{"E_SYNTAX@5:7"},
			[]string{"type T", "id"},
		},
		"an invariant with an operator the language lacks": {
			head + "    n Integer\n    ! \"m\" n ^ n\n}\n",
			[]string{"E_SYNTAX@6:13"},
			[]string{"type T", "id", "n"},
		},
		"an invariant whose operand is an exclamation": {
			head + "    flag Boolean\n    ! \"m\" flag ^ !flag\n}\n",
			[]string{"E_SYNTAX@6:16"},
			[]string{"type T", "id", "flag"},
		},
		"an invariant with a slash read as a regular expression": {
			head + "    n Integer\n    ! \"m\" n / 2 + n / 2 == n\n}\n",
			[]string{"E_SYNTAX@6:13"},
			[]string{"type T", "id", "n"},
		},
		"an invariant broken over lines that begin with a name": {
			head + "    n Integer\n    ! \"m\" n > 0 * &&\n        n < 10 &&\n        n != 5\n}\n",
			[]string{"E_SYNTAX@6:19"},
			[]string{"type T", "id", "n"},
		},
		"an invariant that opens a brace it never closes": {
			head + "    n Integer\n    ! \"m\" n -> Then {\n}\n\ntype U {\n    id String primary\n}\n",
			[]string{"E_SYNTAX@7:1"},
			[]string{"type T", "id", "n", "type U", "id"},
		},
		"brackets after a Timestamp, a modifier on the next line": {
			head + "    at Timestamp[\"2006-01-02 15:04:05\"]\n        required\n    b String\n}\n",
			[]string{"E_SYNTAX@5:17"},
			[]string{"type T", "id", "at", "b"},
		},
		"an exclamation inside brackets": {
			head + "    at Timestamp[! \"x\"] required\n}\n",
			[]string{"E_SYNTAX@5:17"},
			[]string{"type T", "id", "at"},
		},
		"an association marker inside brackets": {
			"schema \"s\"\n\ntype X {\n    id String primary\n}\n\ntype T {\n    id String primary\n" +
				"    at Timestamp[--> X] required\n}\n",
			[]string{"E_SYNTAX@9:17"},
			[]string{"type X", "id", "type T", "id", "at"},
		},
		"a type annotation marker inside brackets": {
			head + "    at Timestamp[@@x] required\n}\n",
			[]string{"E_SYNTAX@5:17"},
			[]string{"type T", "id", "at"},
		},
		"the type keyword inside an alias's brackets": {
			"schema \"s\"\n\ntype At = Timestamp[type]\n\ntype T {\n    id String primary\n}\n",
			[]string{"E_SYNTAX@3:20"},
			[]string{"type T", "id"},
		},
		"a datatype's bounds with no comma": {
			"schema \"s\"\n\ntype Money = Integer[0 5]\n\ntype T {\n    id String primary\n    a Money\n}\n",
			[]string{"E_SYNTAX@3:24"},
			[]string{"type T", "id", "a"},
		},
		"a declaration with two modifiers": {
			"schema \"s\"\n\nabstract part type B {\n    x String\n}\n\ntype S extends B {\n    id String primary\n}\n",
			[]string{"E_SYNTAX@3:10"},
			[]string{"type S", "id"},
		},
		"a member after a list too deep to parse": {
			head + "    a " + strings.Repeat("List<", MaxNesting+1) + "String" + strings.Repeat(">", MaxNesting+1) +
				" b String\n    ! \"m\" b != \"\"\n}\n",
			[]string{"E_SYNTAX@5:5007"},
			[]string{"type T", "id", "b", "! m"},
		},
		"an annotation's argument list the input ends in": {
			head + "    x String @index(",
			[]string{"E_SYNTAX@5:20"},
			[]string{"type T", "id", "x"},
		},
		"an annotation's argument list a declaration ends": {
			head + "    x String @index(a\n\ntype U {\n    id String primary\n}\n",
			[]string{"E_SYNTAX@5:20"},
			[]string{"type T", "id", "x", "type U", "id"},
		},
		// Recovery stops at the declaration inside the edge body's "{", so the
		// body's missing "}" is that break's too.
		"an edge body left open, then a declaration": {
			head + "    --> R (one) T { w Integer[1 2]\n\ntype U {\n    id String primary\n}\n",
			[]string{"E_SYNTAX@5:30"},
			[]string{"type T", "id", "type U", "id"},
		},
		// A "(" or "[" that never closes runs to the next brace, so the text
		// after it, a line of its own included, is its break.
		"an annotation's argument list left open, a line, then a declaration": {
			head + "    @@index(id\n    \"junk\"\n\ntype U {\n    id String primary\n}\n",
			[]string{"E_SYNTAX@5:12"},
			[]string{"type T", "id", "type U", "id"},
		},
		"a bound list left open, a line, then a declaration": {
			head + "    n Integer[1\n    \"junk\"\n\ntype U {\n    id String primary\n}\n",
			[]string{"E_SYNTAX@6:5"},
			[]string{"type T", "id", "type U", "id"},
		},
		"an annotation's argument list left open, then a line the input ends in": {
			head + "    @@index(id\n    \"junk\"\n",
			[]string{"E_SYNTAX@5:12"},
			[]string{"type T", "id"},
		},
		// Timestamp takes no brackets, so each "[" is a break of its own.
		"two Timestamps with brackets on one line": {
			head + "    a Timestamp[\"2006-01-02 15:04:05\"] b Timestamp[\"2006-01-02 15:04:05\"]\n}\n",
			[]string{"E_SYNTAX@5:16", "E_SYNTAX@5:51"},
			[]string{"type T", "id", "a", "b"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			file, got := issuesAt(t, tc.src)
			if !slices.Equal(got, tc.want) {
				t.Errorf("issues = %q, want %q", got, tc.want)
			}
			if got := members(file); !slices.Equal(got, tc.members) {
				t.Errorf("members = %q, want %q", got, tc.members)
			}
		})
	}
}

// A type body that ends without its "}" draws one E_SYNTAX, at the end of input
// or at the declaration that closes it, and may have lost a member. The
// declaration is kept.
// deepParens is an expression nested one level past the limit; deepParensAt
// is where the parser reports it, in a member on line 5 after `    ! "m" `.
var (
	deepParens   = strings.Repeat("(", MaxNesting+1) + "x" + strings.Repeat(")", MaxNesting+1)
	deepParensAt = "E_SYNTAX@5:" + strconv.Itoa(11+MaxNesting)
)

func TestRecovery_ADeclarationClosesABodyLeftOpen(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		src     string
		want    []string
		members []string
	}{
		"at a declaration": {
			"schema \"s\"\n\ntype T {\n    id String primary\n\ntype U {\n    id String primary\n}\n",
			[]string{"E_SYNTAX@6:1"},
			[]string{"type T", "id", "type U", "id"},
		},
		"at a declaration, after a failed member": {
			"schema \"s\"\n\ntype T {\n    id String primary\n    n Integer[\n\ntype U {\n    id String primary\n}\n",
			[]string{"E_SYNTAX@7:1"},
			[]string{"type T", "id", "type U", "id"},
		},
		"at the end of input": {
			"schema \"s\"\n\ntype T {\n    id String primary\n",
			[]string{"E_SYNTAX@5:1"},
			[]string{"type T", "id"},
		},
		"at a declaration, after an invariant that nests too deep": {
			"schema \"s\"\n\ntype T {\n    id String primary\n    ! \"m\" " + deepParens + " > 0\n\ntype U {\n    id String primary\n}\n",
			[]string{deepParensAt, "E_SYNTAX@7:1"},
			[]string{"type T", "id", "type U", "id"},
		},
		// The edge body's "}" closes it, so the body's own "}" is missing too.
		"at a declaration, after an edge body that closes": {
			"schema \"s\"\n\ntype T {\n    id String primary\n    --> R (one) T { w Integer[1 2] }\n\ntype U {\n    id String primary\n}\n",
			[]string{"E_SYNTAX@5:30", "E_SYNTAX@7:1"},
			[]string{"type T", "id", "type U", "id"},
		},
		"at the end of input, after an edge body that closes": {
			"schema \"s\"\n\ntype T {\n    id String primary\n    --> R (one) T { w Integer[1 2] }\n",
			[]string{"E_SYNTAX@5:30", "E_SYNTAX@6:1"},
			[]string{"type T", "id"},
		},
		"at a declaration, after an invariant that fails past a closed brace": {
			"schema \"s\"\n\ntype T {\n    id String primary\n    ! \"m\" id != \"\" ? { 1 : 2 } + * 3\n\ntype U {\n    id String primary\n}\n",
			[]string{"E_SYNTAX@5:34", "E_SYNTAX@7:1"},
			[]string{"type T", "id", "type U", "id"},
		},
		"at the end of input, after an invariant that nests too deep": {
			"schema \"s\"\n\ntype T {\n    id String primary\n    ! \"m\" " + deepParens + " > 0\n",
			[]string{deepParensAt, "E_SYNTAX@6:1"},
			[]string{"type T", "id"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			file, got := issuesAt(t, tc.src)
			if !slices.Equal(got, tc.want) {
				t.Errorf("issues = %q, want %q", got, tc.want)
			}
			if got := members(file); !slices.Equal(got, tc.members) {
				t.Errorf("members = %q, want %q", got, tc.members)
			}
			if !file.Types[0].LostMember {
				t.Errorf("type T: LostMember = false, want true")
			}
		})
	}
}
