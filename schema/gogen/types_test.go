package gogen_test

import "testing"

func TestMarshal_WritesTheGoTypeOfEachConstraint(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ main, other, want string }{
		"each kind, required, optional and in a List": {
			main: `schema "s"

type Fips = String[5, 5]

type Doc {
	id String primary
	i Integer required
	f Float required
	b Boolean required
	u UUID required
	p Pattern["a"] required
	v Vector[8] required
	a Fips required
	l List<String> required
	oi Integer
	of Float
	ob Boolean
	ou UUID
	op Pattern["a"]
	ov Vector[8]
	oa Fips
	li List<Integer>
	lf List<Float>
	lb List<Boolean>
	lu List<UUID>
	lp List<Pattern["a"]>
	lv List<Vector[8]>
	la List<Fips>
}
`,
			want: `
type Fips string
type Doc struct{ ID string "id"; I int64 "i"; F float64 "f"; B bool "b"; U string "u"; P string "p"; V []float64 "v"; A Fips "a"; L []string "l"; Oi *int64 "oi,omitempty"; Of *float64 "of,omitempty"; Ob *bool "ob,omitempty"; Ou *string "ou,omitempty"; Op *string "op,omitempty"; Ov []float64 "ov,omitzero"; Oa *Fips "oa,omitempty"; Li []int64 "li,omitzero"; Lf []float64 "lf,omitzero"; Lb []bool "lb,omitzero"; Lu []string "lu,omitzero"; Lp []string "lp,omitzero"; Lv [][]float64 "lv,omitzero"; La []Fips "la,omitzero" }
`,
		},
		"a data type keeps its name in a List at every depth": {
			main: `schema "n"

type Code = String[1, 8]
type Codes = List<Code>
type Grid = List<List<Code>>

type Doc {
	id String primary
	flat List<Code>
	deep List<List<List<Code>>>
	cs Codes
	rows List<Codes>
}
`,
			want: `
type Code string
type Codes []Code
type Grid [][]Code
type Doc struct{ ID string "id"; Flat []Code "flat,omitzero"; Deep [][][]Code "deep,omitzero"; Cs Codes "cs,omitzero"; Rows []Codes "rows,omitzero" }
`,
		},
		"an imported data type keeps its name in either schema": {
			main: `schema "main"

import "./other" as dep

type Grid = List<List<dep.Code>>

type Doc {
	id String primary
	cs dep.Codes
	g Grid
}
`,
			other: `schema "dep"

type Code = String[1, 8]
type Codes = List<List<Code>>
`,
			want: `
type Grid [][]Code
type Code string
type Codes [][]Code
type Doc struct{ ID string "id"; Cs Codes "cs,omitzero"; G Grid "g,omitzero" }
`,
		},
		"a property that two ancestors declare, one with an annotation": {
			main: `schema "probe"

type Money = Float[0.0, _]

abstract type A {
	id String primary
	amount Money
	tags List<Money>
}

abstract type B {
	id String primary
	amount Money @writeOnce
	tags List<Money> @writeOnce
}

type C extends A, B {}
`,
			want: `
type Money float64
type A struct{ ID string "id"; Amount *Money "amount,omitempty"; Tags []Money "tags,omitzero" }
type B struct{ ID string "id"; Amount *Money "amount,omitempty"; Tags []Money "tags,omitzero" }
type C struct{ ID string "id"; Amount *Money "amount,omitempty"; Tags []Money "tags,omitzero" }
`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			sources := map[string]string{"main.yammm": tc.main}
			if tc.other != "" {
				sources["other.yammm"] = tc.other
			}
			assertOutline(t, loadSources(t, sources), tc.want)
		})
	}
}
