package markdown

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// A code span doubles no backslash, and a value a code span cannot carry exactly takes an entity-escaped
// <code> element.
func TestMarshal_TypeCellShowsTheConstraintAsDeclared(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct{ name, constraint, cell string }{
		{"a backslash", "Pattern[\"^\\\\d+$\"]", "`Pattern[\"^\\\\d+$\"]`"},
		{"a pipe", "Enum[\"a|b\", \"z\"]", "`Enum[\"a\\|b\", \"z\"]`"},
		{"a backslash before a pipe", "Pattern[\"a|b\\\\|c\"]", "<code>Pattern&#91;\"a\\|b&#92;&#92;\\|c\"&#93;</code>"},
		{"a quote and emphasis", "Enum[\"a\\\"b\", \"x*y*z\"]", "`Enum[\"a\\\"b\", \"x*y*z\"]`"},
		{"a backtick and HTML", "Enum[\"a`<&>\", \"z\"]", "<code>Enum&#91;\"a&#96;&lt;&amp;&gt;\", \"z\"&#93;</code>"},
		{"a backtick and dollars", "Enum[\"a`$b$\", \"z\"]", "<code>Enum&#91;\"a&#96;&#36;b&#36;\", \"z\"&#93;</code>"},
		{"inline syntax after a backslash", "Enum[\"a\\\\|*_~!\", \"z\"]", "<code>Enum&#91;\"a&#92;&#92;\\|&#42;&#95;&#126;&#33;\", \"z\"&#93;</code>"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			doc := marshal(t, loadSchema(t, "schema \"s\"\ntype T {\n\tid String primary\n\tp "+tt.constraint+"\n}\n"))
			assertLines(t, doc, "| `p` | "+tt.cell+" |  |  |")
		})
	}
}

// The bullet quotes the message as the schema writes it, and escapes it as text. yammm has no \v escape, which
// strconv.Quote writes.
func TestMarshal_AnInvariantBulletIsItsMessageAsText(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct{ name, message, bullet string }{
		{"emphasis underscores", "x _a_ y", "\"x \\_a\\_ y\""},
		{"a double underscore", "a__b", "\"a\\_\\_b\""},
		{"an underscore inside a word", "a_b 1_2 é_é", "\"a_b 1_2 é_é\""},
		{"a lone underscore", "_", "\"\\_\""},
		{"inline syntax", "*[]<>&~|!#", "\"\\*\\[\\]\\<\\>\\&\\~\\|\\!\\#\""},
		{"code", "a `d`", "\"a \\`d\\`\""},
		{"a backslash", "x\\\\(y", "\"x\\\\\\\\(y\""},
		{"plain punctuation", "a (b) c.d", "\"a (b) c.d\""},
		{"a www host", "www.x xWwW.y ww.x", "\"www<span></span>.x xWwW<span></span>.y ww.x\""},
		{"an email address and a URL", "a:b@c http://x x:/", "\"a:b<span></span>@c http<span></span>://x x:/\""},
		{"HTML and a link", "a*b*c and <b>x</b> [l](#person)", "\"a\\*b\\*c and \\<b\\>x\\</b\\> \\[l\\](\\#person)\""},
		{"a vertical tab", "a\\u000Bb", "\"a\\\\u000Bb\""},
		{"a fence", "x ``` y", "\"x \\`\\`\\` y\""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			doc := marshal(t, loadSchema(t, "schema \"s\"\ntype A {\n  id String primary\n  ! \""+tt.message+"\" true\n}\n"))
			assertLines(t, doc, "-   "+tt.bullet)
		})
	}
}

// A continuation line keeps its indent beyond the declaration's own, and a lone CR or a CR LF is a line end.
func TestMarshal_InvariantFenceShowsTheDeclarationAsWritten(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct{ name, decl, want string }{
		{"a lone CR", "\t! \"bounded\" n > 0\r&& n < 10\n", "    ! \"bounded\" n > 0\n    && n < 10\n"},
		{"a CR LF", "\t! \"bounded\" n > 0\r\n\t\t&& n < 10\r\n", "    ! \"bounded\" n > 0\n    \t&& n < 10\n"},
		{"an empty doc comment", "\t/* */\n\t! \"bounded\" n > 0\n", "    ```yammm\n    ! \"bounded\" n > 0\n"},
		{"a blank doc comment", "\t/*\n\t*/ ! \"bounded\" n > 0\n", "    ```yammm\n    ! \"bounded\" n > 0\n"},
		{"a deeper continuation", "\t! \"bounded\" n > 0\n\t\t\t&& n < 10\n\t\t&& n != 5\n", "    ! \"bounded\" n > 0\n    \t\t&& n < 10\n    \t&& n != 5\n"},
		{"a shallower continuation", "\t\t! \"bounded\" n > 0\n\t&& n < 10\n", "    ! \"bounded\" n > 0\n    && n < 10\n"},
		{"a doc comment and CR LF", "\t/* doc */\r\n\t! \"bounded\" n > 0\r\n", "    ```yammm\n    ! \"bounded\" n > 0\n"},
		{"a doc comment indented otherwise", "\t/* doc */\n  ! \"bounded\" n > 0\n    && n < 10\n", "    ! \"bounded\" n > 0\n      && n < 10\n"},
		{"lone CRs before the declaration", "\r\t! \"bounded\" n > 0\r\t\t&& n < 10\r", "    ! \"bounded\" n > 0\n    \t&& n < 10\n"},
		{"a line comment a lone CR ends", "\t/* doc */ // note\r\t! \"bounded\" n > 0\r", "    ```yammm\n    ! \"bounded\" n > 0\n"},
		{"a line comment after the doc comment", "\t/* doc */ // note\n\t! \"bounded\" n > 0\n", "    ```yammm\n    ! \"bounded\" n > 0\n"},
		{"a declaration after its doc comment's end", "\t/* doc\n*/  ! \"bounded\" n > 0\n    && n < 10\n", "    ! \"bounded\" n > 0\n    && n < 10\n"},
		{"a declaration at the margin", "! \"bounded\" n > 0\n\t&& n < 10\n", "    ! \"bounded\" n > 0\n    \t&& n < 10\n"},
		{"a continuation indented with spaces", "\t! \"bounded\" n > 0\n  && n < 10\n", "    ! \"bounded\" n > 0\n      && n < 10\n"},
		{"a fence in the message", "\t! \"a ``` b\" n > 0\n", "    ````yammm\n    ! \"a ``` b\" n > 0\n    ````\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			doc := marshal(t, loadSchema(t, "schema \"s\"\ntype A {\n\tid String primary\n\tn Integer\n"+tt.decl+"}\n"))
			assert.Contains(t, doc, tt.want)
			assert.NotContains(t, doc, "\r")
			assert.NotContains(t, doc, "/*")
		})
	}
}

// GitHub reads a pair of dollars outside code as math, and a backslash does not stop it. Its documentation
// gives span tags round a dollar as the one escape outside a math expression.
func TestMarshal_WritesNoBareDollarOutsideCode(t *testing.T) {
	t.Parallel()

	doc := marshal(t, loadSchema(t, `schema "a"

type T {
	id String primary
	n Integer
	! "cost $a$ ok" n > 0
	! "blk $$a$$ ok" n > 1
	! "tick $`+"`a`"+`$ ok" n > 2
	! "pay $5" n > 3
	! "and $6 more" n > 4
}
`))
	inFence := false
	for line := range strings.Lines(doc) {
		if strings.HasPrefix(strings.TrimLeft(line, " "), "```") {
			inFence = !inFence
			continue
		}
		if !inFence {
			assert.NotContains(t, strings.ReplaceAll(line, documentedDollar, ""), "$", "a dollar outside code stands bare, which GitHub may read as math")
		}
	}
	assertLines(t, doc, "-   \"cost "+documentedDollar+"a"+documentedDollar+" ok\"")
}

const documentedDollar = "<span>$</span>"

// GitHub autolinks a www host, a URL and an email address even through backslash escapes and entity codes.
func TestMarshal_SchemaTextIsNeverALink(t *testing.T) {
	t.Parallel()

	doc := marshal(t, loadSources(t, map[string]string{
		"entry.yammm": `schema "app"

import "mid.yammm" as m

type Car {
	id String primary
	--> AT (one) m.Hub
	! "mail a@b.com or visit https://x.org/p" id != ""
	! "see www.example.com" id != "x"
}
`,
		"mid.yammm": `schema "mid"

import "far.yammm" as f

type Hub extends f.Base {
	id String primary
	tag Enum["a` + "`" + `b a@b.com WWW.q.org ftp://h", "z"]
	--> OWNER (one) f.Person
}
`,
		"far.yammm": `schema "far"

type Person {
	id String primary
}

abstract type Base {
	note String
}
`,
	}))

	assertLines(t, doc,
		"-   \"mail a<span></span>@b.com or visit https<span></span>://x.org/p\"",
		"-   \"see www<span></span>.example.com\"",
	)
	assert.Contains(t, doc, "<code>Enum&#91;\"a&#96;b a<span></span>@b.com WWW<span></span>.q.org ftp<span></span>://h\", \"z\"&#93;</code>")
}

// A type's own invariants come before the ones it inherits, and each inherited one names the ancestor that
// declares it.
func TestMarshal_AnInvariantNamesTheAncestorThatDeclaresIt(t *testing.T) {
	t.Parallel()

	doc := marshal(t, loadSchema(t, `schema "p"

abstract type A {
	id String primary
	! "from a" id != "x"
}

abstract type B extends A {
}

abstract type D {
	d String
}

type E extends B, D {
	! "own" id != "y"
}
`))
	e := section(t, doc, "E")
	assert.Contains(t, e, "**Invariants**\n\n-   \"own\"\n\n    ```yammm\n    ! \"own\" id != \"y\"\n    ```\n\n-   \"from a\" — from A\n")
	assert.NotContains(t, e, "— from B")
}

// A merged row is a synthesized copy that appears in no type's own property slice, so a lookup by its pointer
// would write "from " with no owner.
func TestMarshal_AMergedPropertyNamesTheAncestorAsDisplayed(t *testing.T) {
	t.Parallel()

	doc := marshal(t, loadSources(t, map[string]string{
		"entry.yammm": `schema "main"

import "base.yammm" as base

abstract type Audited {
	amount String @writeOnce
}

type C extends base.A, Audited {
	name String primary
}
`,
		"base.yammm": `schema "base"

abstract type A {
	amount String
}
`,
	}))
	assert.Contains(t, section(t, doc, "C"), "| `amount` | `String` | from base.A |  |\n")
}

// An inherited member names its imported ancestor by the entry's tag, and so does an inherited relation's
// target, which the ancestor's schema names bare.
func TestMarshal_AnImportedAncestorsMembersNameItsTag(t *testing.T) {
	t.Parallel()

	doc := marshal(t, loadSources(t, map[string]string{
		"entry.yammm": `schema "geo"

import "common.yammm" as common

type City extends common.Located {
	name String primary
}
`,
		"common.yammm": `schema "common"

type Region {
	id String primary
}

abstract type Located {
	code String required
	--> IN_REGION (one) Region
}
`,
	}))

	want := "### City\n" +
		"\n" +
		"Extends: [common.Located](#commonlocated).\n" +
		"\n" +
		"| Property | Type | Modifiers | Description |\n" +
		"| --- | --- | --- | --- |\n" +
		"| `name` | `String` | primary |  |\n" +
		"| `code` | `String` | required, from common.Located |  |\n" +
		"\n" +
		"**Associations**\n" +
		"\n" +
		"-   `--> IN_REGION (one)` [common.Region](#commonregion) — from common.Located\n"
	assert.Equal(t, want, section(t, doc, "City"))
}

func TestMarshal_AnEdgePropertyRowHoldsItsDescription(t *testing.T) {
	t.Parallel()

	doc := marshal(t, loadSchema(t, "schema \"s\"\ntype S {\n\tcode String primary\n}\ntype C {\n\tfips String primary\n\t--> IN (one) S {\n\t\t/* Assignment date. */\n\t\tsince Date required\n\t}\n}\n"))
	assertLines(t, doc, "    | `since` | `Date` | required | Assignment date. |")
}
