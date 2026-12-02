package schema_test

import (
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/schema"
)

// loadMainAndLib loads main.yammm, which imports lib.yammm as lib, and returns
// the schema and every issue the load drew.
func loadMainAndLib(t *testing.T, main, lib string) (schema.Schema, diag.Result) {
	t.Helper()
	return diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{
			"main.yammm": []byte(`schema "main"
import "./lib.yammm" as lib
` + main),
			"lib.yammm": []byte(`schema "lib"
` + lib),
		}, "main.yammm", schema.WithModuleRoot(t.TempDir()), schema.WithWarnings(warn))
	})
}

// A type that inherits from a local type and an imported one of the same name
// names each declaring type as the inheriting schema spells it, so the two read
// as two types.
func TestInheritance_IssuesNameEachDeclaringTypeAsTheSchemaReadsIt(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		main string
		lib  string
		code diag.Code
		want string
	}{
		{
			name: "a property both declare",
			main: `abstract type Base { p Integer }
type T extends Base, lib.Base { id String primary }`,
			lib:  `abstract type Base { p String }`,
			code: diag.E_PROPERTY_CONFLICT,
			want: `from Base and lib.Base`,
		},
		{
			name: "a property the inheriting type cannot narrow",
			main: `type T extends lib.Base {
	id String primary
	p Integer
}`,
			lib:  `abstract type Base { p String }`,
			code: diag.E_PROPERTY_CONFLICT,
			want: `does not narrow its definition from lib.Base`,
		},
		{
			name: "a property the inheriting type narrows from neither side",
			main: `abstract type Base { x Integer[99999999999999999999, 5] }
type T extends Base, lib.Base {
	id String primary
	x Nope
}`,
			lib:  `abstract type Base { x String }`,
			code: diag.E_PROPERTY_CONFLICT,
			want: `cannot narrow both its definitions from Base and lib.Base`,
		},
		{
			name: "a property both declare, the imported one first",
			main: `abstract type Base { p Integer }
type T extends lib.Base, Base { id String primary }`,
			lib:  `abstract type Base { p String }`,
			code: diag.E_PROPERTY_CONFLICT,
			want: `from lib.Base and Base`,
		},
		{
			name: "a relation both declare",
			main: `type X { id String primary }
abstract type Base { --> R (_:many) X }
type T extends Base, lib.Base { id String primary }`,
			lib: `type Y { id String primary }
abstract type Base { --> R (_:many) Y }`,
			code: diag.E_RELATION_COLLISION,
			want: `from Base and lib.Base`,
		},
		{
			name: "a relation both declare, the imported one first",
			main: `type X { id String primary }
abstract type Base { --> R (_:many) X }
type T extends lib.Base, Base { id String primary }`,
			lib: `type Y { id String primary }
abstract type Base { --> R (_:many) Y }`,
			code: diag.E_RELATION_COLLISION,
			want: `from lib.Base and Base`,
		},
		{
			name: "an association a part type inherits",
			main: `type Holder {
	id String primary
	*-> PARTS (_:many) P
}
part type P extends lib.Base { name String primary }`,
			lib: `type Y { id String primary }
abstract type Base { --> R (_:many) Y }`,
			code: diag.E_INVALID_ASSOCIATION_TARGET,
			want: `inherits association "R" from lib.Base`,
		},
		{
			name: "an annotation a redeclaration drops",
			main: `type T extends lib.Base {
	id String primary
	p String
}`,
			lib:  `abstract type Base { p String @index }`,
			code: diag.W_ANNOTATION_SHADOWED,
			want: `inherited from lib.Base`,
		},
		{
			name: "an annotation two supertypes declare apart",
			main: `abstract type Base { v Vector[3] @vector(cosine) }
type T extends Base, lib.Base { id String primary }`,
			lib:  `abstract type Base { v Vector[3] @vector(euclidean) }`,
			code: diag.E_INVALID_ANNOTATION,
			want: `from Base and lib.Base`,
		},
		{
			name: "an annotation one supertype keeps and another drops",
			main: `abstract type Base { p String @index }
type T extends Base, lib.Mid { id String primary }`,
			lib: `abstract type Base { p String @index }
abstract type Mid extends Base { p String }`,
			code: diag.E_INVALID_ANNOTATION,
			want: `from Base, but lib.Mid drops it`,
		},
		{
			name: "an annotation two supertypes declare apart, the imported one first",
			main: `abstract type Base { v Vector[3] @vector(cosine) }
type T extends lib.Base, Base { id String primary }`,
			lib:  `abstract type Base { v Vector[3] @vector(euclidean) }`,
			code: diag.E_INVALID_ANNOTATION,
			want: `from lib.Base and Base`,
		},
		{
			name: "an annotation an imported supertype keeps and a local one drops",
			main: `abstract type Base { p String @index }
abstract type Mid extends Base { p String }
type T extends lib.Base, Mid { id String primary }`,
			lib:  `abstract type Base { p String @index }`,
			code: diag.E_INVALID_ANNOTATION,
			want: `from lib.Base, but Mid drops it`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, res := loadMainAndLib(t, tc.main, tc.lib)
			var messages []string
			for issue := range res.Issues() {
				if issue.Code() == tc.code {
					messages = append(messages, issue.Message())
				}
			}
			if len(messages) != 1 || !strings.Contains(messages[0], tc.want) {
				t.Errorf("%s messages = %q, want one that holds %q\nall: %v", tc.code, messages, tc.want, res)
			}
		})
	}
}
