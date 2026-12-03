package schema_test

import (
	"testing"

	"github.com/simon-lentz/yammm/diag"
)

// A type declares one relation per field. A later own relation of the field is
// E_DUPLICATE_RELATION and is not a member, whether it repeats the name or
// respells it in another case; the merge judges the first against what the
// type inherits.
func TestLoad_ATypeDeclaresOneRelationPerField(t *testing.T) {
	t.Parallel()
	const targets = "type B {\n    id String primary\n}\ntype U {\n    id String primary\n}\n" +
		"abstract type S {\n    --> WORKS_AT B\n}\n"
	const respelled = `relation "Works_At" is defined multiple times in type "C" (first as "WORKS_AT")`
	tests := map[string]struct {
		own     string
		want    map[diag.Code]int
		message string
	}{
		"one name twice": {
			own:     "    --> WORKS_AT B\n    --> WORKS_AT U\n",
			want:    map[diag.Code]int{diag.E_DUPLICATE_RELATION: 1},
			message: `relation "WORKS_AT" is defined multiple times in type "C"`,
		},
		"the first equals the inherited definition": {
			own:     "    --> WORKS_AT B\n    --> Works_At U\n",
			want:    map[diag.Code]int{diag.E_INVALID_NAME: 1, diag.E_DUPLICATE_RELATION: 1},
			message: respelled,
		},
		"the first differs from the inherited definition": {
			own:     "    --> Works_At U\n    --> WORKS_AT B\n",
			want:    map[diag.Code]int{diag.E_INVALID_NAME: 1, diag.E_DUPLICATE_RELATION: 1, diag.E_RELATION_COLLISION: 1},
			message: `relation "WORKS_AT" is defined multiple times in type "C" (first as "Works_At")`,
		},
		"the first has a target that did not resolve": {
			own:     "    --> WORKS_AT Nope\n    --> Works_At U\n",
			want:    map[diag.Code]int{diag.E_INVALID_NAME: 1, diag.E_DUPLICATE_RELATION: 1, diag.E_UNKNOWN_TYPE: 1},
			message: respelled,
		},
		"a composition of one field as an association": {
			own:     "    --> WORKS_AT B\n    *-> Works_At P\n",
			want:    map[diag.Code]int{diag.E_INVALID_NAME: 1, diag.E_DUPLICATE_RELATION: 1},
			message: respelled,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			body := "schema \"main\"\n" + targets + "part type P {\n    id String primary\n}\n" +
				"type C extends S {\n    id String primary\n" + tt.own + "}\n"
			res := loadSourcesErr(t, map[string][]byte{"main.yammm": []byte(body)})
			wantCounts(t, res, tt.want)
			if dup, _ := firstIssue(res, diag.E_DUPLICATE_RELATION); dup.Message() != tt.message {
				t.Errorf("message = %q, want %q", dup.Message(), tt.message)
			}
		})
	}
}

// A type whose key shape is not settled has no key type an association can
// read, so an invariant that reads a key through it draws nothing beside the
// reported cause: a refused key, an unresolved supertype that may add a co-key,
// or a member lost to a syntax error that may be one.
func TestLoad_AnUnsettledKeyTypesNoAssociationKey(t *testing.T) {
	t.Parallel()
	tests := map[string]struct {
		target string
		want   map[diag.Code]int
	}{
		"a refused key": {
			target: "type T {\n    id Integer primary\n    k String primary\n}\n",
			want:   map[diag.Code]int{diag.E_INVALID_PRIMARY_KEY_TYPE: 1},
		},
		"an unresolved supertype": {
			target: "type T extends Nope {\n    k String primary\n}\n",
			want:   map[diag.Code]int{diag.E_UNKNOWN_TYPE: 1},
		},
		"a member lost to a syntax error": {
			target: "type T {\n    k String primary\n    %%% lost\n}\n",
			want:   map[diag.Code]int{diag.E_SYNTAX: 1},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			body := "schema \"main\"\n" + tt.target +
				"type H {\n    id String primary\n    --> REL (many) T\n    ! \"inlist\" \"x\" in REL[0]\n}\n"
			res := loadSourcesErr(t, map[string][]byte{"main.yammm": []byte(body)})
			wantCounts(t, res, tt.want)
		})
	}
}

// An association to a type whose key shape is unsettled still evaluates to a
// key, never to an instance, so a member read through it is refused whatever
// the key turns out to be.
func TestLoad_AMemberReadThroughAnUnsettledKeyIsRefused(t *testing.T) {
	t.Parallel()
	const rejected = "type T {\n    id String primary\n    n Integer primary\n}\n"
	tests := map[string]struct {
		target, read string
		cause        diag.Code
	}{
		"an unresolved supertype":        {"type T extends Nope {\n    id String primary\n}\n", "R.id", diag.E_UNKNOWN_TYPE},
		"through Default":                {rejected, "(R -> Default(\"x\")).name", diag.E_INVALID_PRIMARY_KEY_TYPE},
		"through Coalesce":               {rejected, "(R -> Coalesce(\"x\")).name", diag.E_INVALID_PRIMARY_KEY_TYPE},
		"through a conditional":          {rejected, "(true ? { R : \"x\" }).name", diag.E_INVALID_PRIMARY_KEY_TYPE},
		"through a list literal's index": {rejected, "[R][0].name", diag.E_INVALID_PRIMARY_KEY_TYPE},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			body := "schema \"main\"\n" + tt.target +
				"type S {\n    id String primary\n    --> R (one) T\n    ! \"k\" " + tt.read + " == \"x\"\n}\n"
			res := loadSourcesErr(t, map[string][]byte{"main.yammm": []byte(body)})
			wantCounts(t, res, map[diag.Code]int{tt.cause: 1, diag.E_INVALID_INVARIANT: 1})
		})
	}
}

// A guard's fallback of another kind than an association to a type whose key
// shape is unsettled is refused, as it is for a settled key: the key is never
// an instance.
func TestLoad_AnUnsettledKeyTakesNoInstanceFallback(t *testing.T) {
	t.Parallel()
	body := "schema \"main\"\ntype T {\n    id String primary\n    n Integer primary\n}\n" +
		"type S {\n    id String primary\n    --> R (one) T\n    *-> P (one) Q\n    ! \"m\" (R -> Default(P)) != nil\n}\n" +
		"part type Q {\n    q String\n}\n"
	res := loadSourcesErr(t, map[string][]byte{"main.yammm": []byte(body)})
	wantCounts(t, res, map[diag.Code]int{diag.E_INVALID_PRIMARY_KEY_TYPE: 1, diag.E_INVALID_INVARIANT: 1})
}
