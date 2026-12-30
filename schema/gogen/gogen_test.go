package gogen_test

import (
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/schema/cypher"
	"github.com/simon-lentz/yammm/schema/gogen"
)

func TestMarshal_WritesTheGolden(t *testing.T) {
	t.Parallel()
	for _, name := range fixtures {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var opts []gogen.Option
			switch name {
			case "initialisms":
				opts = append(opts, gogen.WithInitialisms("JWT"))
			case "labels":
				opts = append(opts, gogen.WithLabels(cypher.Config{}.Label))
			case "library": // a test compiles this golden
				yammmtest.GoldenFile(t, "library_model_test.go", marshal(t, loadFixture(t, name), gogen.WithPackageName("gogen_test")))
				return
			}
			yammmtest.Golden(t, name+".go", marshal(t, loadFixture(t, name), opts...))
		})
	}
}

// Marshal checks its output against stubs of time and encoding/json.
func TestMarshal_TypeChecksAgainstTheRealPackages(t *testing.T) {
	t.Parallel()
	conf := types.Config{Importer: importer.Default()}
	for _, name := range fixtures {
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, "gen.go", marshal(t, loadFixture(t, name)), parser.SkipObjectResolution)
		require.NoError(t, err)
		_, err = conf.Check(f.Name.Name, fset, []*ast.File{f}, nil)
		assert.NoError(t, err, name)
	}
}

func TestMarshal_PanicsOnAZeroSchema(t *testing.T) {
	t.Parallel()
	assert.PanicsWithValue(t, "gogen.Marshal: zero Schema", func() { _, _ = gogen.Marshal(schema.Schema{}) })
}

// One gofmt pass over most rows writes a text that a second pass writes again, and the backslash row needs three.
func TestMarshal_ReturnsSourceThatGofmtLeaves(t *testing.T) {
	t.Parallel()
	for name, src := range map[string]string{
		"a type's list item, backslash line and indented line":    documentedCar(" \n - :\n\\\n : ", ""),
		"a type's list item, numbered item and indented line":     documentedCar(" - x\n   1. x\n    . ", ""),
		"a type's numbered item, list item and indented line":     documentedCar(" 1. :\n   - :\n    ] ", ""),
		"a property's list item, numbered item and indented line": documentedCar("", " - x\n\t   1. x\n\t    . "),
		"a property documented by a vertical tab alone":           documentedCar("", " \v "),
		"a property documented by a form feed alone":              documentedCar("", " \f "),
		"a type's indented line between lines of form feeds":      documentedCar(" \f\n     \v go:build\f\n    \f\f ", ""),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			assertGofmtLeaves(t, marshal(t, loadString(t, src)))
		})
	}
}

// The go command ignores a file of package documentation. A caller may generate into a program's own directory, so
// "main" is accepted.
func TestWithPackageName_AndCheckPackageNameHoldOneRule(t *testing.T) {
	t.Parallel()
	s := loadFixture(t, "scalars")
	for _, name := range []string{"main", "init", "gen", "Model", "model_v2", "ñame", "_x", "string", "Documentation"} {
		require.NoError(t, gogen.CheckPackageName(name))
		assert.Equal(t, name, parseGenerated(t, marshal(t, s, gogen.WithPackageName(name))).Name.Name)
	}
	for _, name := range []string{"", "my-model", "type", "2models", "_", "go.pkg", "a b", "documentation"} {
		want := "gogen: invalid package name: WithPackageName(\"" + name + "\") must be a Go identifier other than a keyword, \"_\" or \"documentation\""
		require.EqualError(t, gogen.CheckPackageName(name), want)
		got, err := gogen.Marshal(s, gogen.WithPackageName(name))
		require.EqualError(t, err, want)
		require.ErrorIs(t, err, gogen.ErrInvalidPackageName)
		require.NotErrorIs(t, err, gogen.ErrInvalidInitialism)
		assert.Nil(t, got)
	}
}

// The first call carries an option, so one that changed the default set would reach the rows.
func TestWithInitialisms_HoldsForItsOwnCall(t *testing.T) {
	t.Parallel()
	const bare, upper = "JwtToken", "JWTToken"
	changed := []string{"JWT"}
	built := gogen.WithInitialisms(changed...)
	changed[0] = "S3"
	s := loadFixture(t, "initialisms")
	marshal(t, s, gogen.WithInitialisms("JWT"))
	for name, tc := range map[string]struct {
		opts []gogen.Option
		want string
	}{
		"no option":                         {nil, bare},
		"the acronym":                       {[]gogen.Option{gogen.WithInitialisms("JWT")}, upper},
		"the acronym in lower case":         {[]gogen.Option{gogen.WithInitialisms("oidc", "jwt")}, upper},
		"another acronym":                   {[]gogen.Option{gogen.WithInitialisms("Ünï", "ДНК")}, bare},
		"the last of two options wins":      {[]gogen.Option{gogen.WithInitialisms("JWT"), gogen.WithInitialisms("OIDC")}, bare},
		"a replaced option is not judged":   {[]gogen.Option{gogen.WithInitialisms("S3"), gogen.WithInitialisms("JWT")}, upper},
		"the names as the option was built": {[]gogen.Option{built}, upper},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, `type Session struct{ ID string "id"; `+tc.want+` string "jwt_token" }`, outline(t, marshal(t, s, tc.opts...)))
		})
	}
}

// An acronym the rule accepts is a word some name can hold.
func TestWithInitialisms_AndCheckInitialismHoldOneRule(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"jwt", "JWT", "Ünï", "ДНК", "中x"} {
		require.NoError(t, gogen.CheckInitialism(name))
		value := "x_" + strings.ToLower(name)
		assertOutline(t, loadString(t, "schema \"s\"\n\ntype E = Enum[\""+value+"\", \"z\"]\n\ntype T {\n\tid String primary\n}\n"),
			"type E string\nconst EX"+strings.ToUpper(name)+" E = \""+value+"\"\nconst EZ E = \"z\"\ntype T struct{ ID string \"id\" }", gogen.WithInitialisms(name))
	}
	s := loadFixture(t, "initialisms")
	for _, bad := range []string{"", "S3", "42", "utf8", "o-idc", "JWT TOKEN", "a_b", "x.y", "e\u0301"} {
		want := fmt.Sprintf("gogen: invalid initialism: WithInitialisms(%q) must be one or more letters", bad)
		require.EqualError(t, gogen.CheckInitialism(bad), want)
		for _, names := range [][]string{{"JWT", bad}, {bad, "JWT"}} {
			got, err := gogen.Marshal(s, gogen.WithInitialisms(names...))
			require.EqualError(t, err, want)
			require.ErrorIs(t, err, gogen.ErrInvalidInitialism)
			require.NotErrorIs(t, err, gogen.ErrInvalidPackageName)
			assert.Nil(t, got)
		}
	}
}

// The words are golint's list. No word holds a letter and a digit, so utf8 is none.
func TestMarshal_WritesEachGolintInitialismInUpperCase(t *testing.T) {
	t.Parallel()
	words := strings.Fields("acl api ascii cpu css dns eof guid html http https ip json lhs qps ram rhs rpc sla smtp sql ssh tcp " +
		"tls ttl udp ui uid uuid uri url vm xml xmpp xsrf xss")
	var properties, fields strings.Builder
	for _, w := range words {
		properties.WriteString("\t" + w + " String\n")
		fields.WriteString("; " + strings.ToUpper(w) + ` *string "` + w + `,omitempty"`)
	}
	assertOutline(t, loadString(t, "schema \"s\"\n\ntype Id {\n\tid String primary\n"+properties.String()+"\tutf8 String\n}\n"),
		`type ID struct{ ID string "id"`+fields.String()+`; Utf8 *string "utf8,omitempty" }`)
}
