package gogen_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/schema/gogen"
)

func marshalString(t *testing.T, src string) string {
	t.Helper()
	s, loadErr := schema.LoadString(context.Background(), src, "gen.yammm")
	if loadErr != nil {
		t.Fatalf("load: %v", loadErr)
	}
	got, err := gogen.Marshal(s)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	return string(got)
}

func assertHolds(t *testing.T, got string, want, absent []string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Errorf("output missing %q:\n%s", w, got)
		}
	}
	for _, a := range absent {
		if strings.Contains(got, a) {
			t.Errorf("output holds %q:\n%s", a, got)
		}
	}
}

func TestMarshal_ListOfADataTypeKeepsItsNameAtEveryDepth(t *testing.T) {
	t.Parallel()

	got := marshalString(t, `schema "n"

type Code = String[1, 8]
type Codes = List<Code>
type Grid = List<List<Code>>

type Doc {
	id     String primary
	flat   List<Code>
	nested List<List<Code>>
	deep   List<List<List<Code>>>
	cs     Codes
	rows   List<Codes>
}
`)
	assertHolds(t, got, []string{
		"type Codes []Code\n",
		"type Grid [][]Code\n",
		"Flat   []Code ",
		"Nested [][]Code ",
		"Deep   [][][]Code ",
		"Cs     Codes ",
		"Rows   []Codes ",
	}, []string{"[]string"})
}

func TestMarshal_ListOfAnImportedDataTypeKeepsItsName(t *testing.T) {
	t.Parallel()

	s, loadErr := schema.LoadSourcesWithEntry(context.Background(), map[string][]byte{
		"main.yammm": []byte("schema \"main\"\n\nimport \"dep.yammm\" as dep\n\ntype Codes = List<List<dep.Code>>\n\ntype Doc {\n\tid String primary\n\tcs Codes\n}\n"),
		"dep.yammm":  []byte("schema \"dep\"\n\ntype Code = String[1, 8]\n"),
	}, "main.yammm", schema.WithSourcesOnly(true), schema.WithModuleRoot("."))
	if loadErr != nil {
		t.Fatalf("load: %v", loadErr)
	}
	got, err := gogen.Marshal(s)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	assertHolds(t, string(got), []string{"type Codes [][]Code\n", "type Code string\n"}, nil)
}

func TestMarshal_EdgePropertyInlineEnumIsNamed(t *testing.T) {
	t.Parallel()

	got := marshalString(t, `schema "p"

type Company {
	id String primary
}

type Person {
	id   String primary
	rank Enum["junior", "senior"]
	--> WORKS_AT (one) Company {
		role  Enum["ic", "manager"] required
		level Enum["l1", "l2"]
	}
}
`)
	assertHolds(t, got, []string{
		"type PersonRank string",
		"type EDGE_Person_works_at_CompanyRole string",
		`EDGE_Person_works_at_CompanyRoleIc      EDGE_Person_works_at_CompanyRole = "ic"`,
		`EDGE_Person_works_at_CompanyRoleManager EDGE_Person_works_at_CompanyRole = "manager"`,
		"type EDGE_Person_works_at_CompanyLevel string",
		"Role     EDGE_Person_works_at_CompanyRole ",
		"Level    *EDGE_Person_works_at_CompanyLevel ",
	}, []string{"Role     string"})
}

// An optional pointer omits nil, and an optional slice omits only nil, so a present empty list survives a
// re-encode. An unset required field writes null, which instance validation reads as absent.
func TestMarshal_JSONTagsOmitOnlyWhatIsAbsent(t *testing.T) {
	t.Parallel()

	got := marshalString(t, `schema "tags"

part type Part {
	name String primary
}

type Doc {
	id    String primary
	note  String
	req   List<String> required
	tags  List<String>
	vec   Vector[2]
	*-> PARTS (one) Part
	*-> SPARE (_:one) Part
	*-> MORE (many) Part
	*-> ALL (one:many) Part
	--> LINK (one) Doc
	--> MAYBE Doc
	--> MANY (many) Doc
	--> SOME (one:many) Doc
}
`)
	assertHolds(t, got, []string{
		"`json:\"id\"`",
		"`json:\"note,omitempty\"`",
		"`json:\"req\"`",
		"`json:\"tags,omitzero\"`",
		"`json:\"vec,omitzero\"`",
		"Parts []*Part              `json:\"parts\"`",
		"Spare []*Part              `json:\"spare,omitzero\"`",
		"More  []*Part              `json:\"more,omitzero\"`",
		"All   []*Part              `json:\"all\"`",
		"Link  *EDGE_Doc_link_Doc   `json:\"link\"`",
		"Maybe *EDGE_Doc_maybe_Doc  `json:\"maybe,omitempty\"`",
		"Many  []*EDGE_Doc_many_Doc `json:\"many,omitzero\"`",
		"Some  []*EDGE_Doc_some_Doc `json:\"some\"`",
		"TargetID string `json:\"_target_id\"`",
	}, nil)
}

func TestMarshal_DocCommentContinuationLinesAreDedented(t *testing.T) {
	t.Parallel()

	got := marshalString(t, "schema \"d\"\n\n/* Vehicle management schema\n   Defines cars, dealers, and their relationships */\ntype Car {\n\t/* Line one\n\t   line two\n\n\t   line four */\n\tid String primary\n}\n")
	assertHolds(t, got, []string{
		"// Vehicle management schema\n// Defines cars, dealers, and their relationships\ntype Car struct {",
		"\t// Line one\n\t// line two\n\t//\n\t// line four\n\tID string",
	}, []string{"//\tDefines"})

	nested := marshalString(t, "schema \"d\"\n\n/* Usage\n   Call it as\n     car.Drive()\n   and stop. */\ntype Car {\n\tid String primary\n}\n")
	assertHolds(t, nested, []string{"// Usage\n// Call it as\n//\n//\tcar.Drive()\n//\n// and stop.\ntype Car struct {"}, nil)

	crOnly := marshalString(t, "schema \"d\"\n\n/* Usage\r   Call it as\r   more */\ntype Car {\n\tid String primary\n}\n")
	assertHolds(t, crOnly, []string{"// Usage\n// Call it as\n// more\ntype Car struct {"}, nil)

	deeper := marshalString(t, "schema \"d\"\n\n/* Usage\n   Call it as\n      car.Drive() */\ntype Car {\n\tid String primary\n}\n")
	assertHolds(t, deeper, []string{"// Usage\n// Call it as\n//\n//\tcar.Drive()\ntype Car struct {"}, nil)

	deeperFirst := marshalString(t, "schema \"d\"\n\n/* Usage\n     car.Drive()\n   drives it. */\ntype Car {\n\tid String primary\n}\n")
	assertHolds(t, deeperFirst, []string{"// Usage\n//\n//\tcar.Drive()\n//\n// drives it.\ntype Car struct {"}, nil)
}

func TestMarshal_AContestedEnumConstTakesItsExactSpelling(t *testing.T) {
	t.Parallel()

	got := marshalString(t, `schema "e"

type Tier = Enum["gold", "silver"]

type TierGold {
	id String primary
	v  Enum["a-b", "a b"]
}
`)
	assertHolds(t, got, []string{
		"type Type_e__TierGold struct",
		`Const_DataType_e__Tier__gold Tier = "gold"`,
		`TierSilver                   Tier = "silver"`,
		`Const_Enum_e__TierGold__v__a_2D_b TierGoldV = "a-b"`,
		`Const_Enum_e__TierGold__v__a_20_b TierGoldV = "a b"`,
	}, []string{"TierGold2", "TierGoldVAB"})
}

// foo_bar2 keeps its bare FooBar2 beside foo_bar and foo__bar.
func TestMarshal_FieldNamesTheTransformMergesTakeTheirWireKeys(t *testing.T) {
	t.Parallel()

	got := marshalString(t, `schema "f"

type Doc {
	id       String primary
	foo_1    String
	foo1     String
	foo_bar  String
	foo__bar String
	foo_bar2 String
}
`)
	assertHolds(t, got, []string{
		"Field_foo_1    *string `json:\"foo_1,omitempty\"`",
		"Field_foo1     *string `json:\"foo1,omitempty\"`",
		"Field_foo_bar  *string `json:\"foo_bar,omitempty\"`",
		"Field_foo__bar *string `json:\"foo__bar,omitempty\"`",
		"FooBar2        *string `json:\"foo_bar2,omitempty\"`",
	}, []string{"Foo12", "FooBar22"})
}

func TestMarshal_EveryReservedNameIsAClaimant(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"Graph", "SerializedModel", "SerializedModelEntry", "SerializedSources", "SerializedEntry", "SchemaHash"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got := marshalString(t, "schema \"geo\"\n\ntype "+name+" {\n\tid String primary\n}\n")
			assertHolds(t, got, []string{"type Type_geo__" + name + " struct {\n\tID string"}, []string{"type " + name + " struct {\n\tID string"})
		})
	}
}

func TestMarshal_OneSchemaSharingACandidateGenerates(t *testing.T) {
	t.Parallel()

	got := marshalString(t, "schema \"geo\"\n\ntype Uri = String\n\ntype URI {\n\tid String primary\n\tr Uri\n}\n")
	assertHolds(t, got, []string{"type DataType_geo__Uri string", "type Type_geo__URI struct", "R  *DataType_geo__Uri "}, nil)
}

func TestMarshal_WithInitialismsIsScopedToItsCall(t *testing.T) {
	s := loadSchema(t, "initialisms")
	if got, err := gogen.Marshal(s, gogen.WithInitialisms("JWT")); err != nil || !bytes.Contains(got, []byte("JWTToken string")) {
		t.Fatalf("WithInitialisms(JWT) = %v, want JWTToken", err)
	}
	if got, err := gogen.Marshal(s); err != nil || !bytes.Contains(got, []byte("JwtToken string")) {
		t.Errorf("a later Marshal without the option = %v, want JwtToken:\n%s", err, got)
	}

	done := make(chan error)
	for _, extra := range []string{"JWT", "TOKEN"} {
		go func() {
			_, err := gogen.Marshal(s, gogen.WithInitialisms(extra))
			done <- err
		}()
	}
	for range 2 {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	if got, err := gogen.Marshal(s); err != nil || !bytes.Contains(got, []byte("JwtToken string")) {
		t.Errorf("Marshal after concurrent WithInitialisms calls = %v, want JwtToken:\n%s", err, got)
	}
}

// A later WithInitialisms replaces an earlier one, as every other option does.
func TestMarshal_TheLastWithInitialismsWins(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "initialisms")
	got, err := gogen.Marshal(s, gogen.WithInitialisms("JWT"), gogen.WithInitialisms("OIDC"))
	if err != nil || !bytes.Contains(got, []byte("JwtToken string")) {
		t.Errorf("WithInitialisms(JWT) then WithInitialisms(OIDC) = %v, want JwtToken:\n%s", err, got)
	}
	if _, err := gogen.Marshal(s, gogen.WithInitialisms("S3"), gogen.WithInitialisms("JWT")); err != nil {
		t.Errorf("a replaced WithInitialisms(S3) = %v, want it unread", err)
	}
}

func TestMarshal_RefusesAnInitialismNoWordCanEqual(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "initialisms")
	for _, a := range []string{"", "S3", "utf8", "o-idc", "JWT TOKEN", "a_b", "x.y"} {
		for _, opts := range [][]string{{"JWT", a}, {a, "JWT"}} {
			got, err := gogen.Marshal(s, gogen.WithInitialisms(opts...))
			if !errors.Is(err, gogen.ErrInvalidInitialism) || errors.Is(err, gogen.ErrInvalidPackageName) {
				t.Errorf("WithInitialisms(%q) = %v, want ErrInvalidInitialism alone", opts, err)
				continue
			}
			want := fmt.Sprintf("gogen: invalid initialism: WithInitialisms(%q)", a)
			if got != nil || !strings.HasPrefix(err.Error(), want) {
				t.Errorf("WithInitialisms(%q) gives %d bytes and %v; want no output and a message starting %s", opts, len(got), err, want)
			}
		}
	}
	if _, err := gogen.Marshal(s, gogen.WithPackageName("my-pkg")); errors.Is(err, gogen.ErrInvalidInitialism) {
		t.Errorf("a bad package name is marked ErrInvalidInitialism: %v", err)
	}
	for _, a := range []string{"JWT", "oidc", "Ünï", "ДНК"} {
		if _, err := gogen.Marshal(s, gogen.WithInitialisms(a)); err != nil {
			t.Errorf("WithInitialisms(%q) = %v, want it accepted", a, err)
		}
	}
}

func TestMarshal_ImportedListDataTypeResolvesInItsOwnSchema(t *testing.T) {
	t.Parallel()

	s, loadErr := schema.LoadSourcesWithEntry(context.Background(), map[string][]byte{
		"main.yammm": []byte("schema \"main\"\n\nimport \"dep.yammm\" as dep\n\ntype Doc {\n\tid String primary\n\tcs dep.Codes\n}\n"),
		"dep.yammm":  []byte("schema \"dep\"\n\ntype Code = String[1, 8]\ntype Codes = List<List<Code>>\n"),
	}, "main.yammm", schema.WithSourcesOnly(true), schema.WithModuleRoot("."))
	if loadErr != nil {
		t.Fatalf("load: %v", loadErr)
	}
	got, err := gogen.Marshal(s)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	assertHolds(t, string(got), []string{"type Codes [][]Code\n"}, nil)
}

func TestMarshal_EdgeInlineEnumsAreNamedPerAssociation(t *testing.T) {
	t.Parallel()

	got := marshalString(t, `schema "p"

type Company {
	id String primary
}

type Person {
	id String primary
	--> WORKS_AT (one) Company {
		role Enum["ic", "manager"]
	}
	--> ADVISES (one) Company {
		role Enum["lead", "member"]
	}
}
`)
	assertHolds(t, got, []string{
		"type EDGE_Person_works_at_CompanyRole string",
		`EDGE_Person_works_at_CompanyRoleIc      EDGE_Person_works_at_CompanyRole = "ic"`,
		"type EDGE_Person_advises_CompanyRole string",
		`EDGE_Person_advises_CompanyRoleLead   EDGE_Person_advises_CompanyRole = "lead"`,
	}, nil)
}

func TestMarshal_AnInheritedInlineEnumIsNamedPerOwner(t *testing.T) {
	t.Parallel()

	got := marshalString(t, `schema "h"

abstract type Base {
	kind Enum["a", "b"]
}

type Child extends Base {
	id String primary
}
`)
	assertHolds(t, got, []string{
		"type BaseKind string",
		`BaseKindA BaseKind = "a"`,
		"type ChildKind string",
		`ChildKindA ChildKind = "a"`,
		"Kind *ChildKind ",
	}, nil)
}

// The owner's bare spelling carries the initialisms; the owner's name as written does not.
func TestMarshal_InlineEnumIsNamedForItsOwnersBareSpelling(t *testing.T) {
	t.Parallel()

	got := marshalString(t, "schema \"k\"\n\ntype Api_key {\n\tid String primary\n\tkind Enum[\"a\", \"b\"]\n}\n")
	assertHolds(t, got, []string{"type APIKeyKind string", "Kind *APIKeyKind "}, []string{"Api_keyKind"})
}

func TestMarshal_ListInlineEnumIsNamedAtEveryDepth(t *testing.T) {
	t.Parallel()

	got := marshalString(t, `schema "p"

type Tags = List<Enum["red", "green"]>
type Tone = Enum["warm", "cool"]

type Post {
	id     String primary
	labels List<Enum["draft", "final"]>
	matrix List<List<Enum["yes", "no"]>>
	tones  List<Tone>
	tags   Tags
}
`)
	assertHolds(t, got, []string{
		"type TagsElement string",
		`TagsElementRed   TagsElement = "red"`,
		"type Tags []TagsElement",
		"type PostLabels string",
		`PostLabelsDraft PostLabels = "draft"`,
		"type PostMatrix string",
		"Labels []PostLabels   `json:\"labels,omitzero\"`",
		"Matrix [][]PostMatrix `json:\"matrix,omitzero\"`",
		"Tones  []Tone         `json:\"tones,omitzero\"`",
		"Tags   Tags           `json:\"tags,omitzero\"`",
	}, []string{"[]string", "[][]string"})
}

func TestMarshal_ListEnumNamesAreClaimants(t *testing.T) {
	t.Parallel()

	t.Run("a List inline enum on a property", func(t *testing.T) {
		t.Parallel()
		got := marshalString(t, `schema "p"

type Post {
	id String primary
	x  List<Enum["a", "b"]>
}

type PostX {
	id String primary
}
`)
		assertHolds(t, got, []string{
			"type Type_p__PostX struct {",
			"type Enum_p__Post__x string",
			"X  []Enum_p__Post__x `json:\"x,omitzero\"`",
		}, []string{"type PostX string", "type PostX struct"})
	})

	t.Run("a List DataType's inline element", func(t *testing.T) {
		t.Parallel()
		got := marshalString(t, `schema "p"

type Tags = List<Enum["a", "b"]>

type TagsElement {
	id String primary
	v  Tags
}
`)
		assertHolds(t, got, []string{
			"type Type_p__TagsElement struct {",
			"type Element_p__Tags string",
			"type Tags []Element_p__Tags",
		}, []string{"type TagsElement string", "type TagsElement struct"})
	})
}

func TestMarshal_ADatatypeBesideAnImportedTypeOfItsNameKeepsItsOwnGoName(t *testing.T) {
	t.Parallel()

	_, got := generateSources(t, map[string]string{
		"main.yammm": "schema \"geo\"\n\nimport \"./lib\" as lib\n\ntype Region = String\n\ntype Place {\n\tid String primary\n\tr Region\n\t--> WITHIN (one) lib.Region\n}\n",
		"lib.yammm":  "schema \"lib\"\n\ntype Region {\n\tregion_id String primary\n}\n",
	})
	assertHolds(t, string(got), []string{"type DataType_geo__Region string", "type Type_lib__Region struct", "R      *DataType_geo__Region "},
		[]string{"R      *Type_lib__Region "})
}

func TestWithInitialisms_CopiesItsNamesAtConstruction(t *testing.T) {
	t.Parallel()
	names := []string{"JWT"}
	opt := gogen.WithInitialisms(names...)
	names[0] = "S3"
	got, err := gogen.Marshal(loadSchema(t, "initialisms"), opt)
	if err != nil || !bytes.Contains(got, []byte("JWTToken string")) {
		t.Errorf("Marshal = %v, want JWTToken from the acronyms as they stood when the option was built:\n%s", err, got)
	}
}
