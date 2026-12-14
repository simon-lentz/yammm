package schema_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/schema"
)

// An inheritance cycle is one issue per group of types that extend one another,
// at the group's first-declared type, whatever the number of back edges. The
// message names the shortest cycle through that type, and each extends
// reference inside the group is related information.
func TestLoad_AnInheritanceCycleIsOneIssuePerGroup(t *testing.T) {
	t.Parallel()
	tests := map[string]struct {
		body    string
		issues  int
		message string
		related []int
	}{
		"two types that each extend the first": {
			body: "type A extends B, C {\n    id String primary\n}\n" +
				"type B extends A {\n    k String primary\n}\n" +
				"type C extends A {\n    j String primary\n}\n",
			issues:  1,
			message: "inheritance cycle detected: A -> B -> A",
			related: []int{2, 2, 5, 8},
		},
		"a type that extends itself": {
			body:    "type A extends A {\n    id String primary\n}\n",
			issues:  1,
			message: "inheritance cycle detected: A -> A",
			related: []int{2},
		},
		"the shortest cycle through the first-declared type": {
			body: "type A extends B {\n    id String primary\n}\n" +
				"type B extends C, A {\n    k String primary\n}\n" +
				"type C extends A {\n    j String primary\n}\n",
			issues:  1,
			message: "inheritance cycle detected: A -> B -> A",
			related: []int{2, 5, 5, 8},
		},
		"two groups": {
			body: "type A extends B {\n    id String primary\n}\n" +
				"type B extends A {\n    k String primary\n}\n" +
				"type C extends C {\n    j String primary\n}\n",
			issues:  2,
			message: "inheritance cycle detected: A -> B -> A",
			related: []int{2, 5},
		},
		"a member that extends a type outside its group": {
			body: "type A extends B, O {\n    id String primary\n}\n" +
				"type B extends A {\n    k String primary\n}\n" +
				"abstract type O {\n    o String\n}\n",
			issues:  1,
			message: "inheritance cycle detected: A -> B -> A",
			related: []int{2, 5},
		},
		"a group that reaches a self-cycle": {
			body: "type A extends A {\n    id String primary\n}\n" +
				"type R extends D {\n    k String primary\n}\n" +
				"type D extends A, R {\n    j String primary\n}\n",
			issues:  2,
			message: "inheritance cycle detected: A -> A",
			related: []int{2},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			res := loadSourcesErr(t, map[string][]byte{"main.yammm": []byte("schema \"main\"\n" + tt.body)})
			wantCounts(t, res, map[diag.Code]int{diag.E_INHERIT_CYCLE: tt.issues})
			first, ok := firstIssue(res, diag.E_INHERIT_CYCLE)
			if !ok {
				t.Fatal("no E_INHERIT_CYCLE")
			}
			if first.Message() != tt.message {
				t.Errorf("message = %q, want %q", first.Message(), tt.message)
			}
			if line := first.Span().Start.Line; line != 2 {
				t.Errorf("anchored at line %d, want 2, the first-declared type", line)
			}
			var lines []int
			for _, r := range first.Related() {
				lines = append(lines, r.Span.Start.Line)
			}
			slices.Sort(lines)
			if !slices.Equal(lines, tt.related) {
				t.Errorf("related lines = %v, want %v", lines, tt.related)
			}
		})
	}
}

// The cycle check reads a type's local extends references alone: an imported
// supertype of the same name is another type, and a member's imported supertype
// is no link of its cycle. A member that declares no key draws nothing more: its
// partner in the cycle may hold one.
func TestLoad_AnInheritanceCycleReadsLocalExtendsAlone(t *testing.T) {
	t.Parallel()
	const lib = "schema \"lib\"\nabstract type B {\n    x String\n}\nabstract type X {\n    x String\n}\n"
	sources := func(body string) map[string][]byte {
		return map[string][]byte{
			"main.yammm": []byte("schema \"main\"\nimport \"./lib\" as lib\n" + body),
			"lib.yammm":  []byte(lib),
		}
	}
	t.Run("a member that also extends an imported type", func(t *testing.T) {
		t.Parallel()
		res := loadSourcesErr(t, sources("type A extends B, lib.B {\n    k String\n}\ntype B extends A {\n    j String\n}\n"))
		wantCounts(t, res, map[diag.Code]int{diag.E_INHERIT_CYCLE: 1})
		first, _ := firstIssue(res, diag.E_INHERIT_CYCLE)
		if n := len(first.Related()); n != 2 {
			t.Errorf("%d related locations, want 2, one for each local link: %v", n, first.Related())
		}
	})
	t.Run("a local type that extends an imported type of its name", func(t *testing.T) {
		t.Parallel()
		_, err := schema.LoadSourcesWithEntry(t.Context(), sources("type X extends lib.X {\n    id String primary\n}\n"),
			"main.yammm", schema.WithModuleRoot(t.TempDir()))
		if err != nil {
			t.Fatalf("load: %v", err)
		}
	})
}

// A cycle of datatypes is one issue at its first-declared member, which names
// the cycle, so a long cycle does not meet the issue limit. A datatype that
// only reaches a cycle is not on it and draws nothing of its own.
func TestLoad_ADatatypeCycleIsOneIssue(t *testing.T) {
	t.Parallel()
	var long strings.Builder
	const n = 150
	for i := range n {
		fmt.Fprintf(&long, "type D%d = List<D%d>\n", i, (i+1)%n)
	}
	tests := map[string]struct {
		body    string
		issues  int
		message string
		related []int
		names   []string
	}{
		"two datatypes": {
			body:    "type X = List<Y>\ntype Y = List<X>\n",
			issues:  1,
			message: "datatype \"X\" forms a cycle: X -> Y -> X",
			related: []int{2, 3},
			names:   []string{"X names Y", "Y names X"},
		},
		"one that names itself": {
			body:    "type Z = List<Z>\n",
			issues:  1,
			message: "datatype \"Z\" forms a cycle: Z -> Z",
			related: []int{2},
		},
		"the first-declared member names the cycle, entered from another": {
			body:    "type W = List<X>\ntype Y = List<X>\ntype X = List<Y>\n",
			issues:  1,
			message: "datatype \"Y\" forms a cycle: Y -> X -> Y",
			related: []int{3, 4},
			names:   []string{"Y names X", "X names Y"},
		},
		"two cycles": {
			body:    "type X = List<Y>\ntype Y = List<X>\ntype Z = List<Z>\n",
			issues:  2,
			message: "datatype \"X\" forms a cycle: X -> Y -> X",
			related: []int{2, 3},
		},
		"a cycle past the issue limit": {
			body:   long.String(),
			issues: 1,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			body := "schema \"main\"\n" + tt.body + "type T {\n    id String primary\n}\n"
			res := loadSourcesErr(t, map[string][]byte{"main.yammm": []byte(body)})
			wantCounts(t, res, map[diag.Code]int{diag.E_INVALID_CONSTRAINT: tt.issues})
			first, _ := firstIssue(res, diag.E_INVALID_CONSTRAINT)
			if tt.message != "" && first.Message() != tt.message {
				t.Errorf("message = %q, want %q", first.Message(), tt.message)
			}
			if tt.related == nil {
				return
			}
			var lines []int
			var names []string
			for _, r := range first.Related() {
				lines = append(lines, r.Span.Start.Line)
				names = append(names, r.Message)
				if r.Span.Start.Column == 1 {
					t.Errorf("%q stands at its declaration, want the name it reads", r.Message)
				}
			}
			slices.Sort(lines)
			if !slices.Equal(lines, tt.related) {
				t.Errorf("related lines = %v, want %v, one for each member", lines, tt.related)
			}
			if tt.names != nil && !slices.Equal(names, tt.names) {
				t.Errorf("related = %v, want %v", names, tt.names)
			}
		})
	}
}

func firstIssue(res diag.Result, code diag.Code) (diag.Issue, bool) {
	for issue := range res.Issues() {
		if issue.Code() == code {
			return issue, true
		}
	}
	return diag.Issue{}, false
}
