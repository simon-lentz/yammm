package schema_test

import (
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/schema"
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

// A value that may be an association's key or a value the check knows no kind of
// may be an instance, so a member reads through it, whether or not the key's
// shape is settled. Beside a value that is no instance, the key keeps the
// refusal.
func TestLoad_AMemberReadsThroughAKeyBesideAValueOfUnknownKind(t *testing.T) {
	t.Parallel()
	const (
		settled   = "type T {\n    id String primary\n}\n"
		unsettled = "type T {\n    id String primary\n    n Integer primary\n}\n"
		part      = "part type Q {\n    q String\n}\n"
	)
	tests := map[string]struct {
		target, read string
		want         map[diag.Code]int
	}{
		"a conditional over a settled key":            {settled, "(true ? { R : (PS -> Reduce { $1 }) }).q", map[diag.Code]int{}},
		"a conditional, the key second":               {settled, "(true ? { (PS -> Reduce { $1 }) : R }).q", map[diag.Code]int{}},
		"a guard over a settled key":                  {settled, "(R -> Default(PS -> Reduce { $1 })).q", map[diag.Code]int{}},
		"a conditional over an unsettled key":         {unsettled, "(true ? { R : (PS -> Reduce { $1 }) }).q", map[diag.Code]int{diag.E_INVALID_PRIMARY_KEY_TYPE: 1}},
		"an unsettled key beside a list":              {unsettled, "(true ? { R : PS }).q", map[diag.Code]int{diag.E_INVALID_PRIMARY_KEY_TYPE: 1, diag.E_INVALID_INVARIANT: 1}},
		"an unsettled key after a scalar and a list":  {unsettled, "([1, PS, R] -> First).q", map[diag.Code]int{diag.E_INVALID_PRIMARY_KEY_TYPE: 1, diag.E_INVALID_INVARIANT: 1}},
		"an unsettled key before a scalar and a list": {unsettled, "([R, 1, PS] -> First).q", map[diag.Code]int{diag.E_INVALID_PRIMARY_KEY_TYPE: 1, diag.E_INVALID_INVARIANT: 1}},
		"an unsettled key beside nil":                 {unsettled, "(true ? { R : nil }).q", map[diag.Code]int{diag.E_INVALID_PRIMARY_KEY_TYPE: 1, diag.E_INVALID_INVARIANT: 1}},
		"keys flattened":                              {unsettled, "([R] -> Flatten -> First).q", map[diag.Code]int{diag.E_INVALID_PRIMARY_KEY_TYPE: 1, diag.E_INVALID_INVARIANT: 1}},
		"an unsettled key beside instances flattened": {unsettled, "([R, PS] -> Flatten -> First).q", map[diag.Code]int{diag.E_INVALID_PRIMARY_KEY_TYPE: 1}},
		"an unsettled key beside an instance":         {unsettled, "(true ? { R : P }).q", map[diag.Code]int{diag.E_INVALID_PRIMARY_KEY_TYPE: 1}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			body := "schema \"main\"\n" + tt.target + part +
				"type S {\n    id String primary\n    --> R (one) T\n    *-> P (one) Q\n    *-> PS (many) Q\n    ! \"k\" " + tt.read + " == \"x\"\n}\n"
			_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
				return schema.LoadString(t.Context(), body, "main.yammm", schema.WithWarnings(warn))
			})
			wantCounts(t, res, tt.want)
			if tt.want[diag.E_INVALID_INVARIANT] > 0 && !strings.Contains(res.String(), "is read through an association") {
				t.Errorf("the refusal names no association: %v", res)
			}
		})
	}
}

// An unsettled key is a string or a list of strings, so no position a key of
// either shape may stand at refuses it: the key's own issue is the one break.
func TestLoad_AnUnsettledKeyIsJudgedByNoPosition(t *testing.T) {
	t.Parallel()
	for _, read := range []string{
		`(R -> Upper) == ""`, `(R -> Len) == 1`, `(R -> Join(",")) == ""`, `(R -> Sort -> First) == ""`, `(R[0] -> Upper) == ""`,
		`R`, `(R + ["a"]) -> Len == 1`, `(["a"] + R) -> Len == 1`, `(R + "a") == ""`, `"a" in R`, `R < "b"`, `(R -> Compare("a")) == 0`, `(R -> Min("a")) == ""`, `(R -> Default(["a"])) != nil`,
		`RS -> All |$r| { $r -> Upper != "" }`, `(RS -> Join(",")) == ""`, `(RS -> Flatten -> First) == ""`, `(RS -> Sort -> Len) == 1`,
	} {
		t.Run(read, func(t *testing.T) {
			t.Parallel()
			body := "schema \"main\"\ntype T {\n    id String primary\n    n Integer primary\n}\n" +
				"type S {\n    id String primary\n    --> R (one) T\n    --> RS (many) T\n    ! \"k\" " + read + "\n}\n"
			res := loadSourcesErr(t, map[string][]byte{"main.yammm": []byte(body)})
			wantCounts(t, res, map[diag.Code]int{diag.E_INVALID_PRIMARY_KEY_TYPE: 1})
		})
	}
}

// A guard's fallback of another kind than an association to a type whose key
// shape is unsettled is refused, as it is for a settled key: the key is never
// an instance.
func TestLoad_AnUnsettledKeyTakesNoInstanceFallback(t *testing.T) {
	t.Parallel()
	for _, read := range []string{"(R -> Default(P)) != nil", "(P -> Default(R)) != nil"} {
		body := "schema \"main\"\ntype T {\n    id String primary\n    n Integer primary\n}\n" +
			"type S {\n    id String primary\n    --> R (one) T\n    *-> P (one) Q\n    ! \"m\" " + read + "\n}\n" +
			"part type Q {\n    q String\n}\n"
		res := loadSourcesErr(t, map[string][]byte{"main.yammm": []byte(body)})
		wantCounts(t, res, map[diag.Code]int{diag.E_INVALID_PRIMARY_KEY_TYPE: 1, diag.E_INVALID_INVARIANT: 1})
	}
}

// What no key could answer is refused beside the key's own issue: Min over a
// collection that keeps nothing, and a numeric variable no lambda binds, on a
// type whose own chain is incomplete.
func TestLoad_AnIncompleteTypeIsStillJudgedByItsFacts(t *testing.T) {
	t.Parallel()
	tests := map[string]struct {
		body  string
		cause diag.Code
	}{
		"a filter that keeps nothing of an unsettled key": {
			"type T {\n    id String primary\n    n Integer primary\n}\ntype S {\n    id String primary\n    --> R (one) T\n    ! \"k\" (R -> Filter { false } -> Min) == nil\n}\n",
			diag.E_INVALID_PRIMARY_KEY_TYPE,
		},
		"an unbound numeric variable below an unresolved supertype": {
			"type S extends Nope {\n    id String primary\n    ! \"k\" $0 + 1 == 2\n}\n",
			diag.E_UNKNOWN_TYPE,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			res := loadSourcesErr(t, map[string][]byte{"main.yammm": []byte("schema \"main\"\n" + tt.body)})
			wantCounts(t, res, map[diag.Code]int{tt.cause: 1, diag.E_INVALID_INVARIANT: 1})
		})
	}
}

// A member of two instance types is the join of both declarations, whichever
// type is named first: a Float beside an Integer is a number, which % takes.
func TestLoad_AUnionMemberJoinsEveryDeclaration(t *testing.T) {
	t.Parallel()
	for _, kinds := range [][2]string{{"Float", "Integer"}, {"Integer", "Float"}} {
		body := "schema \"main\"\npart type A {\n    n " + kinds[0] + "\n}\npart type B {\n    n " + kinds[1] + "\n}\n" +
			"type S {\n    id String primary\n    *-> X (one) A\n    *-> Y (one) B\n    ! \"k\" (X -> Default(Y)).n % 2 == 0\n}\n"
		if _, err := schema.LoadString(t.Context(), body, "main.yammm"); err != nil {
			t.Errorf("%v: %v", kinds, err)
		}
	}
}
