package gogen_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/schema"
)

// An importing file could not use a package named for a predeclared identifier.
func TestMarshal_DerivesThePackageNameFromTheSchemas(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]string{
		"municipal": "municipal", "Geo_Data": "geodata", "v2_ready": "v2ready",
		"type": "type_", "Main": "main_", "main": "main_", "Init": "init_", "in_it": "init_", "Documentation": "documentation_",
		"nil": "nil_", "String": "string_", "Error": "error_", "any": "any_", "len": "len_", "true": "true_", "iota": "iota_",
	} {
		src := marshal(t, loadString(t, "schema \""+name+"\"\n\ntype T {\n\tid String primary\n}\n"))
		assert.Equal(t, want, parseGenerated(t, src).Name.Name)
	}
}

// The fixtures contested_main and qualified_name_main hold the families of names no row here does.
func TestMarshal_NamesEachDeclaration(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ main, other, want string }{
		"the words of a name": {
			main: `schema "s"

type In_state = Enum["2020", "--", "2020census", "base_url", "ünï x"]

type Http_api {
	id String primary
	in_state In_state
	base_url String
}
`,
			want: `
type InState string
const InStateX_2020 InState = "2020"
const InStateX InState = "--"
const InStateX_2020Census InState = "2020census"
const InStateBaseURL InState = "base_url"
const InStateÜnïX InState = "ünï x"
type HTTPAPI struct{ ID string "id"; InState *InState "in_state,omitempty"; BaseURL *string "base_url,omitempty" }
`,
		},
		"the exact spelling of a letter and of a combining mark": {
			main: "schema \"s\"\n\ntype Car {\n\tid String primary\n\tk Enum[\"é x\", \"é-x\", \"e\u0301 x\", \"e\u0301-x\"]\n}\n",
			want: `
type CarK string
const Const_Enum_s__Car__k__é_20_x CarK = "é x"
const Const_Enum_s__Car__k__é_2D_x CarK = "é-x"
const Const_Enum_s__Car__k__e_301__20_x CarK = "` + "e\u0301" + ` x"
const Const_Enum_s__Car__k__e_301__2D_x CarK = "` + "e\u0301" + `-x"
type Car struct{ ID string "id"; K *CarK "k,omitempty" }
`,
		},
		"a data type and a type": {
			main: `schema "geo"

type Uri = String

type URI {
	id String primary
	r Uri
}
`,
			want: `
type DataType_geo__Uri string
type Type_geo__URI struct{ ID string "id"; R *DataType_geo__Uri "r,omitempty" }
`,
		},
		"two types under an initialism, beside a name that reads as one of them": {
			main: `schema "geo"

type Url {
	url_id String primary
}

type URL {
	uri_id String primary
}

type GeoURL {
	geo_url_id String primary
}
`,
			want: `
type Type_geo__Url struct{ URLID string "url_id" }
type Type_geo__URL struct{ URIID string "uri_id" }
type GeoURL struct{ GeoURLID string "geo_url_id" }
`,
		},
		"a data type beside an imported type of its name": {
			main: `schema "geo"

import "./other" as lib

type Region = String

type Place {
	id String primary
	r Region
	--> WITHIN (one) lib.Region
}
`,
			other: `schema "lib"

type Region {
	region_id String primary
}
`,
			want: `
type DataType_geo__Region string
type Place struct{ ID string "id"; R *DataType_geo__Region "r,omitempty"; Within *EDGE_Place_within_Region "within" }
type Type_lib__Region struct{ RegionID string "region_id" }
type EDGE_Place_within_Region struct{ TargetRegionID string "_target_region_id" }
`,
		},
		"exact spellings that only the escape keeps apart": {
			main: `schema "a_b"

import "./other" as other

type Foo {
	id String primary
}
`,
			other: `schema "ab"

type Foo {
	id String primary
}
`,
			want: `
type Type_a_5F_b__Foo struct{ ID string "id" }
type Type_ab__Foo struct{ ID string "id" }
`,
		},
		"an exact spelling beside a reserved name": {
			main: `schema "schema"

import "./other" as b

type Hash {
	id String primary
}
`,
			other: `schema "b"

type Hash {
	id String primary
}
`,
			want: `
type Type_schema__Hash struct{ ID string "id" }
type Type_b__Hash struct{ ID string "id" }
`,
		},
		"every reserved name": {
			main: `schema "geo"

type Graph {
	id String primary
}

type SerializedModel {
	id String primary
}

type SerializedModelEntry {
	id String primary
}

type SerializedSources {
	id String primary
}

type SerializedEntry {
	id String primary
}

type SchemaHash {
	id String primary
}

type Date_ {
	id String primary
}
`,
			want: `
type Type_geo__Graph struct{ ID string "id" }
type Type_geo__SerializedModel struct{ ID string "id" }
type Type_geo__SerializedModelEntry struct{ ID string "id" }
type Type_geo__SerializedSources struct{ ID string "id" }
type Type_geo__SerializedEntry struct{ ID string "id" }
type Type_geo__SchemaHash struct{ ID string "id" }
type Type_geo__Date_5F_ struct{ ID string "id" }
`,
		},
		"an inline enum beside a type of its name": {
			main: `schema "geo"

type Person {
	person_id String primary
	status Enum["on", "off"]
}

type PersonStatus {
	ps_id String primary
}
`,
			want: `
type Enum_geo__Person__status string
const PersonStatusOn Enum_geo__Person__status = "on"
const PersonStatusOff Enum_geo__Person__status = "off"
type Person struct{ PersonID string "person_id"; Status *Enum_geo__Person__status "status,omitempty" }
type Type_geo__PersonStatus struct{ PsID string "ps_id" }
`,
		},
		"an inline enum in a List beside a type of its name": {
			main: `schema "p"

type Post {
	id String primary
	x List<Enum["a", "b"]>
}

type PostX {
	id String primary
}
`,
			want: `
type Enum_p__Post__x string
const PostXA Enum_p__Post__x = "a"
const PostXB Enum_p__Post__x = "b"
type Post struct{ ID string "id"; X []Enum_p__Post__x "x,omitzero" }
type Type_p__PostX struct{ ID string "id" }
`,
		},
		"the inline enum of a List data type beside a type of its name": {
			main: `schema "p"

type Tags = List<Enum["a", "b"]>

type TagsElement {
	id String primary
	v Tags
}
`,
			want: `
type Element_p__Tags string
const TagsElementA Element_p__Tags = "a"
const TagsElementB Element_p__Tags = "b"
type Tags []Element_p__Tags
type Type_p__TagsElement struct{ ID string "id"; V Tags "v,omitzero" }
`,
		},
		"an enum's value beside a type of its name, and two values the transform merges": {
			main: `schema "e"

type Tier = Enum["gold", "silver"]

type TierGold {
	id String primary
	v Enum["a-b", "a b"]
}
`,
			want: `
type Tier string
const Const_DataType_e__Tier__gold Tier = "gold"
const TierSilver Tier = "silver"
type TierGoldV string
const Const_Enum_e__TierGold__v__a_2D_b TierGoldV = "a-b"
const Const_Enum_e__TierGold__v__a_20_b TierGoldV = "a b"
type Type_e__TierGold struct{ ID string "id"; V *TierGoldV "v,omitempty" }
`,
		},
		"an inline enum under its owner's bare spelling": {
			main: `schema "k"

type Api_key {
	id String primary
	kind Enum["a", "b"]
}
`,
			want: `
type APIKeyKind string
const APIKeyKindA APIKeyKind = "a"
const APIKeyKindB APIKeyKind = "b"
type APIKey struct{ ID string "id"; Kind *APIKeyKind "kind,omitempty" }
`,
		},
		"an inline enum for each type that inherits it": {
			main: `schema "h"

abstract type Base {
	kind Enum["a", "b"]
}

type Child extends Base {
	id String primary
}
`,
			want: `
type BaseKind string
const BaseKindA BaseKind = "a"
const BaseKindB BaseKind = "b"
type ChildKind string
const ChildKindA ChildKind = "a"
const ChildKindB ChildKind = "b"
type Base struct{ Kind *BaseKind "kind,omitempty" }
type Child struct{ ID string "id"; Kind *ChildKind "kind,omitempty" }
`,
		},
		"an inline enum for each association": {
			main: `schema "p"

type Company {
	id String primary
}

type Person {
	id String primary
	rank Enum["junior", "senior"]
	--> WORKS_AT (one) Company {
		role Enum["ic", "manager"] required
		level Enum["l1", "l2"]
	}
	--> ADVISES (one) Company {
		role Enum["lead", "member"]
	}
}
`,
			want: `
type PersonRank string
const PersonRankJunior PersonRank = "junior"
const PersonRankSenior PersonRank = "senior"
type EDGE_Person_works_at_CompanyRole string
const EDGE_Person_works_at_CompanyRoleIc EDGE_Person_works_at_CompanyRole = "ic"
const EDGE_Person_works_at_CompanyRoleManager EDGE_Person_works_at_CompanyRole = "manager"
type EDGE_Person_works_at_CompanyLevel string
const EDGE_Person_works_at_CompanyLevelL1 EDGE_Person_works_at_CompanyLevel = "l1"
const EDGE_Person_works_at_CompanyLevelL2 EDGE_Person_works_at_CompanyLevel = "l2"
type EDGE_Person_advises_CompanyRole string
const EDGE_Person_advises_CompanyRoleLead EDGE_Person_advises_CompanyRole = "lead"
const EDGE_Person_advises_CompanyRoleMember EDGE_Person_advises_CompanyRole = "member"
type Company struct{ ID string "id" }
type Person struct{ ID string "id"; Rank *PersonRank "rank,omitempty"; WorksAt *EDGE_Person_works_at_Company "works_at"; Advises *EDGE_Person_advises_Company "advises" }
type EDGE_Person_works_at_Company struct{ TargetID string "_target_id"; Role EDGE_Person_works_at_CompanyRole "role"; Level *EDGE_Person_works_at_CompanyLevel "level,omitempty" }
type EDGE_Person_advises_Company struct{ TargetID string "_target_id"; Role *EDGE_Person_advises_CompanyRole "role,omitempty" }
`,
		},
		"fields the transform merges": {
			main: `schema "f"

type Place {
	id String primary
}

type Doc {
	doc_id String primary
	foo_1 String
	foo1 String
	foo_bar String
	foo__bar String
	foo_bar2 String
	--> AT (one) Place {
		target_id String
		note String
	}
}
`,
			want: `
type Place struct{ ID string "id" }
type Doc struct{ DocID string "doc_id"; Field_foo_1 *string "foo_1,omitempty"; Field_foo1 *string "foo1,omitempty"; Field_foo_bar *string "foo_bar,omitempty"; Field_foo__bar *string "foo__bar,omitempty"; FooBar2 *string "foo_bar2,omitempty"; At *EDGE_Doc_at_Place "at" }
type EDGE_Doc_at_Place struct{ Field__target_id string "_target_id"; Field_target_id *string "target_id,omitempty"; Note *string "note,omitempty" }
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

func TestMarshal_NoNameDependsOnTheOrderOfDeclarationsOrImports(t *testing.T) {
	t.Parallel()
	sources := map[string]string{"contested_other.yammm": `schema "other"

type Region {
	other_region_id String primary
}
`}
	for _, name := range []string{"a", "a_b", "ab", "d"} {
		sources[name+".yammm"] = "schema \"" + name + "\"\n\ntype Foo {\n\tid String primary\n}\n"
	}
	fixture := loadFixture(t, "imports/contested_main")
	text, ok := fixture.Sources().ContentBySource(fixture.SourceID())
	require.True(t, ok)
	head, body, ok := strings.Cut(string(text), "type Uri = ")
	require.True(t, ok)
	imports := []string{"import \"./a\" as a", "import \"./a_b\" as a_b", "import \"./ab\" as ab", "import \"./d\" as d"}
	decls := strings.Split(strings.TrimSpace("type Uri = "+body), "\n\n")
	decls = slices.Concat(strings.Split(decls[0], "\n"), decls[1:])

	load := func() schema.Schema {
		sources["main.yammm"] = head + strings.Join(imports, "\n") + "\n\n" + strings.Join(decls, "\n\n") + "\n"
		return loadSources(t, sources)
	}
	sorted := func(s schema.Schema) []string {
		return slices.Sorted(strings.SplitSeq(outline(t, marshal(t, s)), "\n"))
	}
	first := load()
	want := sorted(first)
	for range decls {
		decls = append(decls[1:], decls[0])
		imports = append(imports[1:], imports[0])
		s := load()
		require.Equal(t, schema.StructuralHash(first), schema.StructuralHash(s))
		require.Equal(t, want, sorted(s))
	}
}
