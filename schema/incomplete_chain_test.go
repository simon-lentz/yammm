package schema_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/schema"
)

// A type whose merged view may lack a member — in or below an inheritance
// cycle of two or more types, below a supertype that did not resolve, or
// holding a member lost to a syntax error — is judged on what it holds. Every
// verdict a missing member would decide defers to the reported cause, and every
// other finding, on that type and on every other, is reported. A member does
// not inherit through its cycle, and a type that extends only itself lacks
// nothing, so it is judged as any type is.
func TestLoad_AnIncompleteChainDefersOnlyWhatItMayLack(t *testing.T) {
	t.Parallel()
	tests := map[string]struct {
		body string
		want map[diag.Code]int
	}{
		"a cycle leaves every other type judged": {
			body: "type A extends B {\n    id String primary\n}\ntype B extends A {\n    k String primary\n}\n" +
				"type U extends Missing {\n    id String primary\n}\n" +
				"type K {\n    id Float primary\n}\n" +
				"type N {\n    name String\n}\n" +
				"type I {\n    id String primary\n    ! \"x\" nope > 0\n}\n",
			want: map[diag.Code]int{
				diag.E_INHERIT_CYCLE: 1, diag.E_UNKNOWN_TYPE: 1, diag.E_INVALID_PRIMARY_KEY_TYPE: 1,
				diag.E_NO_PRIMARY_KEY: 1, diag.E_UNKNOWN_PROPERTY: 1,
			},
		},
		"a cycle member's own declarations are checked": {
			body: "type A extends B {\n    id String primary\n    self String\n}\ntype B extends A {\n    k Float primary\n}\n",
			want: map[diag.Code]int{diag.E_INHERIT_CYCLE: 1, diag.E_INVALID_NAME: 1, diag.E_INVALID_PRIMARY_KEY_TYPE: 1},
		},
		"a self-cycle's own supertype outside it is followed": {
			body: "abstract type O {\n    o String\n}\ntype A extends A, O {\n    id String primary\n    ! \"o\" o != \"\"\n    ! \"p\" p != \"\"\n}\n",
			want: map[diag.Code]int{diag.E_INHERIT_CYCLE: 1, diag.E_UNKNOWN_PROPERTY: 1},
		},
		"a self-cycle inherits from its supertype outside it": {
			body: "abstract type O {\n    o String\n}\ntype A extends A, O {\n    id String primary\n    o Integer\n}\n",
			want: map[diag.Code]int{diag.E_INHERIT_CYCLE: 1, diag.E_PROPERTY_CONFLICT: 1},
		},
		"a self-cycle is judged as any type is": {
			body: "type A extends A {\n    x String\n    ! \"v\" nope > 0\n    ! \"w\" $nope != \"\"\n}\n",
			want: map[diag.Code]int{
				diag.E_INHERIT_CYCLE: 1, diag.E_NO_PRIMARY_KEY: 1, diag.E_UNKNOWN_PROPERTY: 1, diag.E_INVALID_INVARIANT: 1,
			},
		},
		"cycle members do not inherit through the cycle": {
			body: "type A extends B {\n    id String primary\n    x String\n}\ntype B extends A {\n    k String primary\n    x Integer\n}\n",
			want: map[diag.Code]int{diag.E_INHERIT_CYCLE: 1},
		},
		"a cycle member's invariants do not meet through the cycle": {
			body: "type A extends B {\n    id String primary\n    ! \"v\" id != \"\"\n}\ntype B extends A, C {\n    k String primary\n}\n" +
				"abstract type C {\n    c String\n    ! \"v\" c != \"\"\n}\n",
			want: map[diag.Code]int{diag.E_INHERIT_CYCLE: 1},
		},
		"a cycle member inherits from a self-cycle": {
			body: "type A extends A {\n    id String primary\n    x String\n}\ntype R extends D {\n    k String primary\n}\n" +
				"type D extends A, R {\n    j String primary\n    x Integer\n}\n",
			want: map[diag.Code]int{diag.E_INHERIT_CYCLE: 2, diag.E_PROPERTY_CONFLICT: 1},
		},
		"an undefined variable in or below a cycle or an unresolved supertype": {
			body: "type A extends Missing {\n    id String primary\n    ! \"v\" $nope != \"\"\n}\n" +
				"type B extends C {\n    id String primary\n    ! \"v\" $nope != \"\"\n}\ntype C extends B {\n    k String primary\n}\n" +
				"type D extends B {\n    ! \"v\" $nope != \"\"\n}\n",
			want: map[diag.Code]int{diag.E_UNKNOWN_TYPE: 1, diag.E_INHERIT_CYCLE: 1},
		},
		"a type below a cycle is not judged for what it may inherit": {
			body: "type A extends B {\n    x String\n}\ntype B extends A {\n    id String primary\n}\n" +
				"type D extends A {\n    ! \"k\" k != \"\"\n    ! \"x\" x != \"\"\n    @@index(k)\n}\n",
			want: map[diag.Code]int{diag.E_INHERIT_CYCLE: 1},
		},
		"a type below a cycle is judged for what it declares": {
			body: "type A extends B {\n    x String\n}\ntype B extends A {\n    id String primary\n}\n" +
				"type D extends A {\n    ! \"f\" x -> Frobnicate\n}\n",
			want: map[diag.Code]int{diag.E_INHERIT_CYCLE: 1, diag.E_INVALID_INVARIANT: 1},
		},
		"an @@index or @@fulltext naming a member lost to a syntax error": {
			body: "type T {\n    id String primary\n    y Integer[1 2]\n    @@index(y)\n    @@fulltext(y)\n}\n" +
				"type S extends T {\n    @@index(y)\n}\n",
			want: map[diag.Code]int{diag.E_SYNTAX: 1},
		},
		"a type below an unresolved supertype keeps its invariants judged": {
			body: "type T extends Missing {\n    id String primary\n    ! \"a\" inherited > 0\n    ! \"b\" id -> Frobnicate\n}\n",
			want: map[diag.Code]int{diag.E_UNKNOWN_TYPE: 1, diag.E_INVALID_INVARIANT: 1},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			wantCounts(t, loadStringErr(t, "schema \"main\"\n"+tt.body), tt.want)
		})
	}
}

// A chain's incompleteness is decided once per type: a diamond lattice holds
// two paths to each type below it, so a walk that is not memoized takes 2^60
// steps on a lattice 60 deep, where a memoized one takes a few milliseconds.
func TestLoad_AnIncompleteChainIsWalkedOncePerType(t *testing.T) {
	t.Parallel()
	var b strings.Builder
	b.WriteString("schema \"s\"\nabstract type T0 {\n    id String primary\n}\n")
	const depth = 60
	for i := 1; i <= depth; i++ {
		fmt.Fprintf(&b, "abstract type L%d extends T%d {\n    l%d String\n}\n", i, i-1, i)
		fmt.Fprintf(&b, "abstract type R%d extends T%d {\n    r%d String\n}\n", i, i-1, i)
		fmt.Fprintf(&b, "abstract type T%d extends L%d, R%d { }\n", i, i, i)
	}
	fmt.Fprintf(&b, "type Z extends T%d {\n    ! \"x\" nope != \"\"\n}\n", depth)
	done := make(chan error, 1)
	go func() {
		_, err := schema.LoadString(t.Context(), b.String(), "s.yammm")
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("the load passed an invariant that reads an undeclared member")
		}
	case <-time.After(20 * time.Second):
		t.Fatalf("a lattice %d deep did not load in 20 s", depth)
	}
}
