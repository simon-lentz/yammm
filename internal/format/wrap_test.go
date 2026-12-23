package format_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/format"
)

// listForms holds each declaration with a list: its text on one line and wrapped, for a list that ends in
// item. after is what follows item on the one line.
var listForms = []struct {
	name    string
	single  func(item, after string) string
	wrapped func(item string) string
}{
	{
		"a property",
		func(item, after string) string {
			return typeHead + "\tc Enum[\"" + item + "\"" + after + "] required\n}\n"
		},
		func(item string) string { return typeHead + "\tc Enum[\n\t\t\"" + item + "\",\n\t] required\n}\n" },
	},
	{
		"an edge property",
		func(item, after string) string {
			return typeHead + "\t--> R (one) T {\n\t\tc Enum[\"" + item + "\"" + after + "]\n\t}\n}\n"
		},
		func(item string) string {
			return typeHead + "\t--> R (one) T {\n\t\tc Enum[\n\t\t\t\"" + item + "\",\n\t\t]\n\t}\n}\n"
		},
	},
	{
		"a data type",
		func(item, after string) string { return fileHead + "type K = Enum[\"" + item + "\"" + after + "]\n" },
		func(item string) string { return fileHead + "type K = Enum[\n\t\"" + item + "\",\n]\n" },
	},
	{
		"an extends clause",
		func(item, after string) string { return fileHead + "type C extends A, B" + item + after + " {\n}\n" },
		func(item string) string { return fileHead + "type C extends\n\tA,\n\tB" + item + ",\n{\n}\n" },
	},
}

// cells is the width of the widest line of src, which holds ASCII alone.
func cells(src string) int {
	width := 0
	for line := range strings.Lines(src) {
		width = max(width, len(strings.TrimSuffix(line, "\n"))+3*strings.Count(line, "\t"))
	}
	return width
}

// A list stands on one line when that line, without a trailing comma, fits 100 cells, and else one item a line.
func TestSource_LaysOutAListByItsJoinedWidth(t *testing.T) {
	t.Parallel()
	for _, form := range listForms {
		// With 50 characters in the item, the list's line is the widest.
		item := strings.Repeat("x", 150-cells(form.single(strings.Repeat("x", 50), "")))
		fits := form.single(item, "")
		require.Equal(t, 100, cells(fits), form.name)
		checkLayouts(t, []layout{
			kept(form.name+" that fits", fits),
			{form.name + " that fits, with a trailing comma", form.single(item, ","), fits},
			{form.name + " that fits, wrapped", form.wrapped(item), fits},
			{form.name + " past the width", form.single(item+"x", ""), form.wrapped(item + "x")},
			{form.name + " past the width, with a trailing comma", form.single(item+"x", ","), form.wrapped(item + "x")},
			kept(form.name+" past the width, wrapped", form.wrapped(item+"x")),
		})
	}
}

// A tab is 4 cells, an East Asian wide or fullwidth rune 2, and an ambiguous one 1.
func TestSource_MeasuresALineInCells(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, value string
		cells       int
	}{
		{"ASCII", "xx", 2},
		{"wide", "日", 2},
		{"fullwidth", "Ａ", 2},
		{"ideographic space", "\u3000", 2},
		{"ambiguous", "é", 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			// 24 cells stand around the value.
			fits := typeHead + "\tstatus Enum[\"a\", \"" + tt.value + strings.Repeat("x", 76-tt.cells) + "\"]\n}\n"
			got, err := format.Source([]byte(fits))
			require.NoError(t, err)
			assert.Equal(t, fits, string(got))
			got, err = format.Source([]byte(strings.Replace(fits, "\"a\"", "\"aa\"", 1)))
			require.NoError(t, err)
			assert.Contains(t, string(got), "Enum[\n")
		})
	}
}

func TestSource_LaysOutAnEnum(t *testing.T) {
	t.Parallel()
	a, b, c, d := strings.Repeat("a", 30), strings.Repeat("b", 30), strings.Repeat("c", 30), strings.Repeat("d", 30)
	long := strings.Repeat("v", 100)
	checkLayouts(t, []layout{
		{
			"an enum with two values a line and two before the bracket",
			typeHead + "\tk Enum[\n\t\t\"" + a + "\", \"" + b + "\",\n\t\t\"" + c + "\", \"" + d + "\"]\n}\n",
			typeHead + "\tk Enum[\n\t\t\"" + a + "\",\n\t\t\"" + b + "\",\n\t\t\"" + c + "\",\n\t\t\"" + d + "\",\n\t]\n}\n",
		},
		{
			"an enum value holding a comma",
			typeHead + "\tk Enum[\n\t\t\"" + a + ",x\", \"" + b + "\",\n\t\t\"" + c + "\",\n\t]\n}\n",
			typeHead + "\tk Enum[\n\t\t\"" + a + ",x\",\n\t\t\"" + b + "\",\n\t\t\"" + c + "\",\n\t]\n}\n",
		},
		{
			"a datatype-alias enum",
			fileHead + "type X = Enum[\n\t\"" + a + "\", \"" + b + "\",\n\t\"" + c + "\",\n]\n",
			fileHead + "type X = Enum[\n\t\"" + a + "\",\n\t\"" + b + "\",\n\t\"" + c + "\",\n]\n",
		},
		kept("an enum with a blank line, short enough to join", typeHead+"\tk Enum[\n\t\t\"a\", \"b\",\n\n\t\t\"c\", \"d\",\n\t]\n}\n"),
		kept("an enum with a comment on an inner line", typeHead+"\tk Enum[\n\t\t\""+a+"\", \""+b+"\", // c\n\t\t\""+c+"\",\n\t]\n}\n"),
		{
			"values that hold an escaped quote",
			typeHead + "\tk Enum[\"" + a + "\\\"\", \"" + b + "\", \"" + c + "\"]\n}\n",
			typeHead + "\tk Enum[\n\t\t\"" + a + "\\\"\",\n\t\t\"" + b + "\",\n\t\t\"" + c + "\",\n\t]\n}\n",
		},
		{
			"a modifier and a comment after the bracket",
			typeHead + "\tk Enum[\"" + a + "\", \"" + b + "\", \"" + c + "\"] required // why\n}\n",
			typeHead + "\tk Enum[\n\t\t\"" + a + "\",\n\t\t\"" + b + "\",\n\t\t\"" + c + "\",\n\t] required // why\n}\n",
		},
		{
			"an annotation after the bracket",
			typeHead + "\tk Enum[\"" + a + "\", \"" + b + "\", \"" + c + "\"] required @index\n}\n",
			typeHead + "\tk Enum[\n\t\t\"" + a + "\",\n\t\t\"" + b + "\",\n\t\t\"" + c + "\",\n\t] required @index\n}\n",
		},
		{
			"a comment on the closing line",
			typeHead + "\tk Enum[\n\t\t\"a\",\n\t] // c\n}\n",
			typeHead + "\tk Enum[\"a\"] // c\n}\n",
		},
		kept("an edge property with a comment on a value line", typeHead+"\t--> R (one) T {\n\t\tk Enum[\n\t\t\t\"a\", // c\n\t\t\t\"b\",\n\t\t]\n\t}\n}\n"),
		kept("an Enum with no values", typeHead+"\tk Enum[]\n}\n"),
		kept("an Enum with no values and a long comment", typeHead+"\tk Enum[] // "+long+"\n}\n"),
		kept("an Enum with no values over two lines", typeHead+"\tk Enum[\n\t]\n}\n"),
		kept("a long comment between an Enum and its bracket", typeHead+"\tk Enum // "+long+"\n\t[\"a\"]\n}\n"),
		kept("a comment on the opening line", typeHead+"\tk Enum[ // c\n\t\t\"a\",\n\t]\n}\n"),
		kept("a comment line that holds a bracket", typeHead+"\tk Enum[\n\t\t\"a\",\n\t\t// b is retired, see [1\n\t\t\"c\",\n\t]\n}\n"),
		kept("a long comment that spells an Enum", typeHead+"\t// state Enum[\""+a+"\", \""+b+"\", \""+c+"\"] was the old form\n\tid String primary\n}\n"),
		kept("the bounds of a String over lines", typeHead+"\tk String[\n\t\t1,\n\t\t100\n\t]\n}\n"),
		kept("the bounds of a String after a comment", typeHead+"\tk String[ // c\n\t\t1,\n\t\t100\n\t]\n}\n"),
		kept("a long Pattern", typeHead+"\tk Pattern[\""+a+","+b+","+c+"\"] required // why\n}\n"),
		{
			"a value that spells Enum[",
			typeHead + "\tid String primary\n\tstatus Enum[\n\t\t\"Enum[z\",\n\t\t\"a\",\n\t] required\n}\n",
			typeHead + "\tid     String primary\n\tstatus Enum[\"Enum[z\", \"a\"] required\n}\n",
		},
		{
			"an edge property with a value that spells Enum[",
			typeHead + "\tid String primary\n\t--> R (one) T {\n\t\tkind Enum[\n\t\t\t\"Enum[\",\n\t\t\t\"b\",\n\t\t]\n\t}\n}\n",
			typeHead + "\tid String primary\n\t--> R (one) T {\n\t\tkind Enum[\"Enum[\", \"b\"]\n\t}\n}\n",
		},
		{
			"a data type with a value that spells Enum[",
			fileHead + "type Kind = Enum[\n\t\"Enum[\",\n\t\"b\",\n]\n",
			fileHead + "type Kind = Enum[\"Enum[\", \"b\"]\n",
		},
		{
			"a long Enum after its property's comment",
			typeHead + "\tid String primary\n\tc // c\n\t\tEnum[\"" + long + "\", \"b\"]\n}\n",
			typeHead + "\tid String primary\n\tc // c\n\tEnum[\n\t\t\"" + long + "\",\n\t\t\"b\",\n\t]\n}\n",
		},
		{
			"a wrapped Enum that fits, after its property's comment",
			typeHead + "\tid String primary\n\tc // c\n\tEnum[\n\t\t\"a\",\n\t\t\"b\",\n\t]\n}\n",
			typeHead + "\tid String primary\n\tc // c\n\tEnum[\"a\", \"b\"]\n}\n",
		},
		{
			"a long Enum after its data type's comment",
			fileHead + "type C = // c\nEnum[\"" + long + "\", \"b\"]\n",
			fileHead + "type C = // c\nEnum[\n\t\"" + long + "\",\n\t\"b\",\n]\n",
		},
		{
			"a wrapped Enum that fits, after its data type's comment",
			fileHead + "type C = // c\nEnum[\n\t\"a\",\n\t\"b\",\n]\n",
			fileHead + "type C = // c\nEnum[\"a\", \"b\"]\n",
		},
		{
			"an Enum's bracket on the next line",
			typeHead + "\tid String primary\n\tc Enum\n\t[\"a\", \"b\"]\n}\n",
			typeHead + "\tid String primary\n\tc  Enum[\"a\", \"b\"]\n}\n",
		},
		{
			"an Enum's bracket after a blank line",
			typeHead + "\tid String primary\n\tc Enum\n\n\t[\n\t\"a\",\n\t\"b\"]\n}\n",
			typeHead + "\tid String primary\n\tc  Enum[\"a\", \"b\"]\n}\n",
		},
		{
			"a comment between an Enum and its bracket",
			typeHead + "\tid String primary\n\tc Enum // c\n\t[\n\t\"a\",\n\t\"b\"\n\t]\n}\n",
			typeHead + "\tid String primary\n\tc  Enum           // c\n\t[\n\t\t\"a\",\n\t\t\"b\"\n\t]\n}\n",
		},
	})
}

func TestSource_LaysOutAnExtendsClause(t *testing.T) {
	t.Parallel()
	a, b, c := strings.Repeat("a", 30), strings.Repeat("b", 30), strings.Repeat("c", 30)
	const parent = fileHead + "abstract type A {\n\tid String primary\n}\n\nabstract type B {\n\tnm String\n}\n\n"
	checkLayouts(t, []layout{
		{
			"an extends clause with two parents a line",
			fileHead + "type C extends\n\tP" + a + ", Q" + b + ",\n\tR" + c + ",\n{\n}\n",
			fileHead + "type C extends\n\tP" + a + ",\n\tQ" + b + ",\n\tR" + c + ",\n{\n}\n",
		},
		{
			"qualified parents",
			fileHead + "type C extends p.A" + a + ", q.B" + b + ", r.C" + c + " {\n}\n",
			fileHead + "type C extends\n\tp.A" + a + ",\n\tq.B" + b + ",\n\tr.C" + c + ",\n{\n}\n",
		},
		{
			"a comment on the closing line",
			parent + "type C extends\n\tA,\n\tB { // the body\n\tname String\n}\n",
			parent + "type C extends A, B { // the body\n\tname String\n}\n",
		},
		{
			"a long clause with a comment after the brace",
			fileHead + "type C extends A" + a + ", B" + b + ", C" + c + " { // the body\n}\n",
			fileHead + "type C extends\n\tA" + a + ",\n\tB" + b + ",\n\tC" + c + ",\n{ // the body\n}\n",
		},
		kept("a comment line before the parents", parent+"type C extends\n\t// c\n\tA,\n\tB,\n{\n\tid String primary\n}\n"),
		kept("a blank line before the parents", parent+"type C extends\n\n\tA, B\n{ // c\n\tid String primary\n}\n"),
		kept("a blank line before the brace", parent+"type C extends A,\n\tB\n\n{ // c\n\tid String primary\n}\n"),
		kept("a comment line between parents", parent+"type C extends\n\tA,\n\t// B carries the name\n\tB\n{\n\tcode String\n}\n"),
		{
			"extends on the line after the name",
			parent + "type C\nextends A, B {\n\tid String primary\n}\n",
			parent + "type C extends A, B {\n\tid String primary\n}\n",
		},
		{
			"extends and each parent on a line of its own",
			parent + "type C\nextends\n\tA,\n\tB {\n\tid String primary\n}\n",
			parent + "type C extends A, B {\n\tid String primary\n}\n",
		},
		{
			"a head written a word a line",
			parent + "type\nC\nextends\nA,\nB {\n\tid String primary\n}\n",
			parent + "type C extends A, B {\n\tid String primary\n}\n",
		},
		{
			"an abstract head over two lines with a long extends",
			parent + "abstract\ntype C\nextends " + strings.Repeat("A, B, ", 20) + "A, B {\n\tid String primary\n}\n",
			parent + "abstract type C extends\n" + strings.Repeat("\tA,\n\tB,\n", 21) + "{\n\tid String primary\n}\n",
		},
		{
			"a head with no extends over two lines",
			parent + "abstract\ntype C {\n\tid String primary\n}\n",
			parent + "abstract type C {\n\tid String primary\n}\n",
		},
		kept("a comment inside a head", parent+"abstract // c\ntype C extends A {\n\tid String primary\n}\n"),
		{
			"a comment inside a head over an extends clause written over lines",
			parent + "abstract // c\ntype C extends\nA,\nB {\n\tid String primary\n}\n",
			parent + "abstract // c\ntype C extends A, B {\n\tid String primary\n}\n",
		},
		{
			"a comment inside a head over a long extends clause",
			parent + "abstract // c\ntype C extends " + strings.Repeat("A, B, ", 20) + "A, B {\n\tid String primary\n}\n",
			parent + "abstract // c\ntype C extends\n" + strings.Repeat("\tA,\n\tB,\n", 21) + "{\n\tid String primary\n}\n",
		},
		{
			"a qualified parent written over two lines at its dot",
			fileHead + "import \"./p\" as p\n\ntype C extends p\n.A, B {\n\tid String primary\n}\n",
			fileHead + "import \"./p\" as p\n\ntype C extends p.A, B {\n\tid String primary\n}\n",
		},
		{
			"a qualified parent written over two lines at its dot after a comment inside a head",
			fileHead + "import \"./p\" as p\n\ntype C // c\nextends p.\nA {\n\tid String primary\n}\n",
			fileHead + "import \"./p\" as p\n\ntype C // c\nextends p.A {\n\tid String primary\n}\n",
		},
		kept("a comment between the name and extends", parent+"type C // c\nextends A {\n\tid String primary\n}\n"),
	})
}

// An operator inside brackets, a literal or a comment is no place to wrap.
func TestSource_WrapsALongInvariantAtItsTopLevelOperators(t *testing.T) {
	t.Parallel()
	a, b, c := strings.Repeat("a", 30), strings.Repeat("b", 30), strings.Repeat("c", 30)
	checkLayouts(t, []layout{
		{
			"at each ||",
			typeHead + "\t! \"m\" (k == \"" + a + "\" && x) || (k == \"" + b + "\" && x) || (k == \"" + c + "\" && x)\n}\n",
			typeHead + "\t! \"m\"\n\t\t(k == \"" + a + "\" && x) ||\n\t\t(k == \"" + b + "\" && x) ||\n\t\t(k == \"" + c + "\" && x)\n}\n",
		},
		{
			"at each &&",
			typeHead + "\t! \"m\" k == \"" + a + "\" && l == \"" + b + "\" && m == \"" + c + "\" && n > 0\n}\n",
			typeHead + "\t! \"m\"\n\t\tk == \"" + a + "\" &&\n\t\tl == \"" + b + "\" &&\n\t\tm == \"" + c + "\" &&\n\t\tn > 0\n}\n",
		},
		{
			"past an operator in square brackets",
			typeHead + "\t! \"m\" k in [x && y, \"" + a + "\" || \"" + b + "\"] || l == \"" + c + "\"\n}\n",
			typeHead + "\t! \"m\"\n\t\tk in [x && y, \"" + a + "\" || \"" + b + "\"] ||\n\t\tl == \"" + c + "\"\n}\n",
		},
		{
			"past an operator in braces",
			typeHead + "\t! \"m\" ks -> All |$k| { $k != \"" + a + "\" && $k != \"" + b + "\" } && l == \"" + c + "\"\n}\n",
			typeHead + "\t! \"m\"\n\t\tks -> All |$k| { $k != \"" + a + "\" && $k != \"" + b + "\" } &&\n\t\tl == \"" + c + "\"\n}\n",
		},
		{
			"past an operator in a regular expression",
			typeHead + "\t! \"m\" k =~ /" + a + "||" + b + "/ && l == \"" + c + "\" && n > 0\n}\n",
			typeHead + "\t! \"m\"\n\t\tk =~ /" + a + "||" + b + "/ &&\n\t\tl == \"" + c + "\" &&\n\t\tn > 0\n}\n",
		},
		{
			"past an operator in a string and in a comment",
			typeHead + "\t! \"m\" k == \"" + a + "&&" + b + "\" && l == \"" + c + "\" // x && y\n}\n",
			typeHead + "\t! \"m\"\n\t\tk == \"" + a + "&&" + b + "\" &&\n\t\tl == \"" + c + "\" // x && y\n}\n",
		},
		{
			"before a blank line and a comment line",
			typeHead + "\t! \"m\" k == \"" + a + b + c + "\" && n > 0\n\n\t// c\n}\n",
			typeHead + "\t! \"m\"\n\t\tk == \"" + a + b + c + "\" &&\n\t\tn > 0\n\n\t// c\n}\n",
		},
		{
			"before one whose message has no value",
			typeHead + "\t! \"m\" k == \"" + a + b + c + "\" && n > 0\n\t! \"\\xff\" l\n}\n",
			typeHead + "\t! \"m\"\n\t\tk == \"" + a + b + c + "\" &&\n\t\tn > 0\n\t! \"\\xff\" l\n}\n",
		},
		kept("one that goes on after a blank line", typeHead+"\t! \"m\" k == \""+a+b+c+"\" && n > 0 ||\n\n\t\tl\n}\n"),
		kept("one with a long comment before its message", typeHead+"\t! // "+a+b+c+a+"\n\t\"m\"\n\tk && l\n}\n"),
		kept("a short one", typeHead+"\t! \"m\" a > 0 && b < 100\n}\n"),
		kept("a long one with no operator at its top level", typeHead+"\t! \"m\" ks -> All |$k| { $k != \""+a+"\" && $k != \""+b+"\" && $k != \""+c+"\" }\n}\n"),
		kept("one its author wrote over lines", typeHead+"\t! \"m\"\n\t\ta > 0 &&\n\t\tb < 100\n}\n"),
	})
}

// In an invariant Enum is a name and the bracket after it an index, and the words of an extends clause are
// names too.
func TestSource_ReadsNoDeclarationInAnInvariant(t *testing.T) {
	t.Parallel()
	long := "\"" + strings.Repeat("x", 90) + "\""
	in := func(invariant string) string { return typeHead + "\tname String\n\t! " + invariant + "\n}\n" }
	checkLayouts(t, []layout{
		kept("a member named Enum", in(long+" $self. Enum[0] == \"n\"")),
		kept("a function named Enum", in(long+" name -> Enum[0] == \"n\"")),
		kept("an index over two lines", in(long+" $self. Enum[\n\t\t0] == \"n\"")),
		kept("on a later line at the indent of the first", in("\"m\" name == \"a\" ||\n\t$self. Enum[0] == "+long)),
		kept("on the line after the message", in("\"m\"\n\t$self. Enum[0] == "+long)),
		kept("on a later line at column zero", in("\"m\" name == \"a\" ||\n$self. Enum[0] == "+long)),
		kept("an index over two later lines", in("\"m\" name == \"a\" ||\n\t$self. Enum[\n\t0] == \"n\"")),
		kept("the words of an extends clause", in("\"m\" name == \"a\" ||\n\ttype -> Default( extends , name, "+long+") -> Map {\n\t$0 }")),
		kept("the words of an open extends clause", in("\"m\" name == \"a\" ||\n\ttype == extends ||\n\tname == \"b\" ||\n\tname -> Map {\n\t$0 }")),
		kept("before a comment", in("\"m\" name == \"a\" ||\n\t$self. Enum[0] == "+long+" // why")),
	})
}
